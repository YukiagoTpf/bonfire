package app.bonfire.data

import app.bonfire.net.HubError
import app.bonfire.net.HubLink
import app.bonfire.net.LinkStatus
import app.bonfire.term.Grid
import bonfire.v1.Envelope
import bonfire.v1.SessionRef
import bonfire.v1.Subscribe
import bonfire.v1.TerminalControl
import bonfire.v1.TerminalFrame
import bonfire.v1.TerminalInput
import bonfire.v1.TerminalMode
import bonfire.v1.TerminalRelease
import bonfire.v1.TerminalResize
import bonfire.v1.TerminalScroll
import bonfire.v1.TerminalSize
import bonfire.v1.TerminalState
import bonfire.v1.TerminalSubscribe
import bonfire.v1.Unsubscribe
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import okio.ByteString.Companion.toByteString

/** What the terminal page shows besides the grid. */
data class TerminalView(
    val mode: TerminalMode = TerminalMode.TERMINAL_MODE_UNSPECIFIED,
    val driver: String = "",
    val reason: String = "",
    /** Bumps on every applied frame; the grid itself is mutable. */
    val version: Long = 0,
    val error: String? = null,
)

/**
 * One open terminal (docs/protocol.md §9): follows terminal/<key>, applies
 * frames in order and resubscribes from a full frame on any gap.
 */
class TerminalModel(private val link: HubLink, val ref: SessionRef, private val scope: CoroutineScope) {
    private val topic = "terminal/${ref.machine_id}/${ref.env_id}/${ref.session_id}"
    val grid = Grid(80, 24)
    private var epoch = ""
    private var seq = 0L
    private val _view = MutableStateFlow(TerminalView())
    val view: StateFlow<TerminalView> = _view
    private val jobs = mutableListOf<Job>()
    /** The size we drive at, or null to watch. */
    private var control: TerminalSize? = null
    private var force = false

    val driving get() = _view.value.mode == TerminalMode.TERMINAL_MODE_CONTROL

    fun open() {
        jobs += scope.launch(start = CoroutineStart.UNDISPATCHED) {
            link.events.collect { ev ->
                ev.terminal_frame?.takeIf { mine(it.session) }?.let { frame(it) }
                ev.terminal_state?.takeIf { mine(it.session) }?.let { state(it) }
            }
        }
        jobs += scope.launch {
            link.status.collect { st -> if (st is LinkStatus.Online) subscribe() }
        }
    }

    fun close() {
        jobs.forEach { it.cancel() }
        if (driving) link.notify(Envelope(terminal_release = TerminalRelease(session = ref)))
        link.send(Envelope(unsubscribe = Unsubscribe(topic = topic)))
    }

    private fun mine(r: SessionRef?) = r?.machine_id == ref.machine_id && r.env_id == ref.env_id && r.session_id == ref.session_id

    private suspend fun subscribe(fresh: Boolean = false) {
        if (fresh) {
            epoch = ""
            seq = 0
        }
        try {
            link.call(Envelope(subscribe = Subscribe(
                topic = topic, since = seq,
                terminal = TerminalSubscribe(epoch = epoch, control = control, force = force),
            )))
            force = false
        } catch (e: HubError) {
            _view.value = _view.value.copy(error = e.message)
        }
    }

    private fun frame(f: TerminalFrame) {
        val next = f.epoch == epoch && f.seq == seq + 1
        if (!next && !f.full) {
            if (f.epoch == epoch && f.seq <= seq) return // already have it
            // A gap: start again from a full frame (docs/protocol.md §9.1).
            scope.launch { subscribe(fresh = true) }
            return
        }
        if (f.full) grid.resize(f.cols, f.rows)
        grid.feed(f.data_.utf8())
        epoch = f.epoch
        seq = f.seq
        _view.value = _view.value.copy(version = _view.value.version + 1, error = null)
    }

    private fun state(st: TerminalState) {
        _view.value = _view.value.copy(mode = st.mode, driver = st.driver_name, reason = st.reason)
        if (st.mode != TerminalMode.TERMINAL_MODE_CONTROL) control = null
    }

    /** Takes control at this size; force takes it from a program on the computer. */
    suspend fun takeControl(cols: Int, rows: Int, force: Boolean = false): String? {
        val size = TerminalSize(cols = cols, rows = rows)
        return try {
            val st = link.call(Envelope(terminal_control = TerminalControl(session = ref, size = size, force = force))).terminal_state
            control = size
            st?.let { state(it) }
            null
        } catch (e: HubError) {
            if (e.code == "attach_busy") {
                _view.value = _view.value.copy(mode = TerminalMode.TERMINAL_MODE_BUSY)
            }
            e.message
        }
    }

    /** Stops driving, now or after a delay (the app went to the background). */
    fun release(afterSeconds: Int = 0) {
        if (!driving) return
        link.notify(Envelope(terminal_release = TerminalRelease(session = ref, after_seconds = afterSeconds)))
        if (afterSeconds == 0) control = null
    }

    fun input(bytes: ByteArray) {
        if (driving) link.notify(Envelope(terminal_input = TerminalInput(session = ref, data_ = bytes.toByteString())))
    }

    fun resize(cols: Int, rows: Int) {
        if (!driving) return
        val size = TerminalSize(cols = cols, rows = rows)
        if (size == control) return
        control = size
        link.notify(Envelope(terminal_resize = TerminalResize(session = ref, size = size)))
    }

    fun scroll(lines: Int) {
        if (driving && lines != 0) link.notify(Envelope(terminal_scroll = TerminalScroll(session = ref, lines = lines)))
    }

    /** Ended streams are picked up again by subscribing anew. */
    suspend fun reopen() = subscribe(fresh = true)
}
