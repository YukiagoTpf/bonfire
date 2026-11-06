package app.bonfire.data

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ProcessLifecycleOwner
import app.bonfire.net.HubError
import app.bonfire.net.HubLink
import app.bonfire.net.LinkStatus
import bonfire.v1.Attachment
import bonfire.v1.ChangeList
import bonfire.v1.CommandOption
import bonfire.v1.Compact
import bonfire.v1.Delivery
import bonfire.v1.EndSession
import bonfire.v1.Envelope
import bonfire.v1.Interrupt
import bonfire.v1.Item
import bonfire.v1.ItemsRequest
import bonfire.v1.ListChanges
import bonfire.v1.ListCommands
import bonfire.v1.ListFiles
import bonfire.v1.ListModels
import bonfire.v1.MarkSeen
import bonfire.v1.ModelOption
import bonfire.v1.QueueAction
import bonfire.v1.QueueActionKind
import bonfire.v1.ReturnToComputer
import bonfire.v1.ReturnedToComputer
import bonfire.v1.Rewind
import bonfire.v1.Rewound
import bonfire.v1.SendMessage
import bonfire.v1.SendRefusal
import bonfire.v1.SessionRef
import bonfire.v1.SessionSummary
import bonfire.v1.SetSessionOptions
import bonfire.v1.StartSession
import bonfire.v1.StopBackgroundTask
import bonfire.v1.Subscribe
import bonfire.v1.Turn
import bonfire.v1.TurnsPageRequest
import bonfire.v1.Unsubscribe
import java.util.UUID
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** What the session page shows. */
data class SessionView(
    /** Oldest first. */
    val turns: List<Turn> = emptyList(),
    val hasEarlier: Boolean = true,
    /** Items of the turns that were opened, by seq. */
    val items: Map<Long, Item> = emptyMap(),
    /** What the agent is writing right now (docs/protocol.md §6.4). */
    val liveTail: String = "",
    /** While the agent waits, the next message it suggests (docs/ui-polish.md U7). */
    val suggestion: String = "",
    val loaded: Boolean = false,
    val error: String? = null,
    /**
     * Sent while the agent worked, until a turn shows it (taken in midway,
     * or the next prompt): for agents whose transcript has no queue (Codex,
     * Pi; docs/protocol.md §6.5).
     */
    val pending: List<String> = emptyList(),
)

/** How a message went (docs/protocol.md §8.1). */
sealed interface SendOutcome {
    data object Sent : SendOutcome
    data class Refused(val refusal: SendRefusal, val message: String) : SendOutcome
    data class Failed(val message: String, val maybeSent: Boolean) : SendOutcome
}

/**
 * One open session page: follows `session/<key>` and pages turns and items
 * (docs/protocol.md §6). Call [close] when the page goes away.
 */
class SessionModel(private val link: HubLink, val ref: SessionRef, private val scope: CoroutineScope) {
    private val topic = "session/${ref.machine_id}/${ref.env_id}/${ref.session_id}"
    private val _view = MutableStateFlow(SessionView())
    val view: StateFlow<SessionView> = _view
    private val jobs = mutableListOf<Job>()
    /** The transcript the turns here come from (docs/protocol.md §6.2). */
    @Volatile private var history = ""

    fun open() {
        // Opened already: a starting page's, taken over by the session's page.
        if (jobs.isNotEmpty()) return
        // Debug builds' made-up hub: its turns, no link (data/Demo.kt).
        Demo.turns(ref.key())?.let { _view.value = SessionView(turns = it, hasEarlier = false, loaded = true, suggestion = Demo.suggestion(ref.key())); return }
        jobs += scope.launch(start = CoroutineStart.UNDISPATCHED) {
            link.events.collect { ev -> handle(ev) }
        }
        // (Re)subscribe whenever the link comes (back) online.
        jobs += scope.launch {
            link.status.collect { st -> if (st is LinkStatus.Online) subscribe() }
        }
    }

    fun close() {
        jobs.forEach { it.cancel() }
        jobs.clear()
        link.send(Envelope(unsubscribe = Unsubscribe(topic = topic)))
    }

    /**
     * The subscription: back after a drop, from where the page is, so the hub sends what changed rather than the
     * latest turns again (docs/protocol.md §6.2, F14).
     */
    private fun resume(): Subscribe {
        val v = _view.value
        val last = v.turns.maxOfOrNull { it.seq_to } ?: 0L
        return if (v.loaded && history.isNotEmpty() && last > 0) {
            Subscribe(topic = topic, lazy_images = true, since = last, history = history)
        } else {
            Subscribe(topic = topic, lazy_images = true)
        }
    }

    private suspend fun subscribe() {
        // A session that was just started may not have reached the hub yet.
        repeat(SUBSCRIBE_TRIES) { attempt ->
            try {
                link.call(Envelope(subscribe = resume()))
                markSeen()
                return
            } catch (e: HubError) {
                if (e.code != "not_found" || attempt == SUBSCRIBE_TRIES - 1) {
                    _view.update { it.copy(error = e.message, loaded = true) }
                    return
                }
                delay(1_000)
            }
        }
    }

    companion object {
        private const val SUBSCRIBE_TRIES = 20

        /** Opened by a starting page for the session's page to go on with, so that it opens on the first message, not a spinner. */
        private val handed = mutableMapOf<String, Handed>()

        /** Leaves an open model for the session's page, and whether its box takes the keyboard; closed if no page takes it soon. */
        fun hand(hubId: String, key: String, model: SessionModel, scope: CoroutineScope, focus: Boolean) {
            val k = "$hubId|$key"
            val h = Handed(model, focus)
            handed[k] = h
            scope.launch {
                delay(10_000)
                if (handed[k] === h) {
                    handed.remove(k)
                    model.close()
                }
            }
        }

        /** What was left for a session's page, if anything; the page closes the model. */
        fun take(hubId: String, key: String): Handed? = handed.remove("$hubId|$key")
    }

    /** A starting page's model, and whether its box had the keyboard. */
    class Handed(val model: SessionModel, val focus: Boolean)

    private fun mine(r: SessionRef?) = r?.machine_id == ref.machine_id && r.env_id == ref.env_id && r.session_id == ref.session_id

    private fun handle(ev: Envelope) {
        ev.session_snapshot?.takeIf { mine(it.session) }?.let { s ->
            history = s.history
            _view.update { v ->
                val base = if (s.rewritten || !v.loaded) emptyList() else v.turns
                // The hub sends what is being written after the snapshot.
                v.copy(turns = merge(base, s.turns), loaded = true, error = null, items = if (s.rewritten) emptyMap() else v.items, liveTail = "", suggestion = "")
                    .prunePending()
            }
        }
        ev.session_items?.takeIf { mine(it.session) }?.let { s ->
            _view.update { v -> v.copy(items = v.items + s.items.associateBy { it.seq }) }
        }
        ev.turn_update?.takeIf { mine(it.session) }?.let { u ->
            _view.update { v -> v.copy(turns = merge(v.turns, u.turns)).prunePending() }
        }
        ev.live_tail?.takeIf { mine(it.session) }?.let { t ->
            _view.update { v -> v.copy(liveTail = t.text, suggestion = t.suggestion) }
        }
    }

    /** Shows a message as queued until a turn has it. */
    fun notePending(text: String) {
        val t = text.trim()
        if (t.isNotEmpty()) _view.update { it.copy(pending = it.pending + t) }
    }

    /** Forgets what is still queued: the agent stopped without taking it. */
    fun dropPending() = _view.update { it.copy(pending = emptyList()) }

    /** Forgets one queued message: taken back out of the agent's queue. */
    fun forgetPending(text: String) = _view.update { v ->
        val i = v.pending.indexOf(text)
        if (i < 0) v else v.copy(pending = v.pending.filterIndexed { j, _ -> j != i })
    }

    private fun SessionView.prunePending(): SessionView {
        if (pending.isEmpty()) return this
        val seen = turns.takeLast(3).flatMap { listOf(it.prompt) + it.interjections }.map { it.trim() }.toSet()
        return copy(pending = pending.filterNot { it in seen })
    }

    /** Upserts turns by id and keeps them in order. */
    private fun merge(old: List<Turn>, new: List<Turn>): List<Turn> {
        if (new.isEmpty()) return old
        val byId = LinkedHashMap<String, Turn>()
        old.forEach { byId[it.turn_id] = it }
        new.forEach { byId[it.turn_id] = it }
        return byId.values.sortedBy { it.seq_from }
    }

    /** Loads the page of turns before the oldest one shown. */
    suspend fun loadEarlier() {
        val first = _view.value.turns.firstOrNull() ?: return
        val page = runCatching {
            link.call(Envelope(turns_page_request = TurnsPageRequest(session = ref, before_turn_id = first.turn_id, limit = 20))).turns_page
        }.getOrNull() ?: return
        _view.update { v -> v.copy(turns = merge(v.turns, page.turns), hasEarlier = page.has_more) }
    }

    /** Loads the items in a range (when a turn's work is opened). */
    suspend fun loadItems(seqFrom: Long, seqTo: Long) {
        val have = _view.value.items
        if ((seqFrom..seqTo).all { have.containsKey(it) }) return
        var from = seqFrom
        while (from <= seqTo) {
            val page = runCatching {
                link.call(Envelope(items_request = ItemsRequest(session = ref, seq_from = from, seq_to = seqTo, lazy_images = true))).items_page
            }.getOrNull() ?: return
            if (page.items.isEmpty()) return
            _view.update { v -> v.copy(items = v.items + page.items.associateBy { it.seq }) }
            from = page.items.last().seq + 1
            if (!page.more_after) return
        }
    }

    /** Where this session's files come from. */
    val blobSource get() = BlobSource(link, "${ref.machine_id}/${ref.env_id}/${ref.session_id}")

    /** Sends a file to the session's machine, ahead of the message it goes with. */
    suspend fun upload(f: OutgoingFile): Attachment = Files.upload(link, blobSource.session, f) { f.progress = it }

    suspend fun send(
        text: String, attachments: List<Attachment> = emptyList(), clientMsgId: String = UUID.randomUUID().toString(), clearDraft: String = "",
    ): SendOutcome = if (Demo.turns(ref.key()) != null) demoReply(text) else try {
        val r = link.call(
            Envelope(send_message = SendMessage(session = ref, text = text, attachments = attachments, client_msg_id = clientMsgId, clear_draft = clearDraft)),
        )
        when (r.send_result?.delivery) {
            Delivery.DELIVERY_UNKNOWN -> SendOutcome.Failed("不确定有没有发出去，看看电脑上的终端", maybeSent = true)
            else -> SendOutcome.Sent
        }
    } catch (e: HubError) {
        val refusal = e.detail?.refusal
        when {
            refusal != null && refusal.delivery == Delivery.DELIVERY_UNKNOWN ->
                SendOutcome.Failed("不确定有没有发出去，看看电脑上的终端", maybeSent = true)
            refusal != null -> SendOutcome.Refused(refusal, refusalText(refusal))
            else -> SendOutcome.Failed(e.message ?: e.code, maybeSent = e.detail?.in_flight == true)
        }
    }

    /** The made-up hub's answer to a message: a turn that runs a few seconds, then ends (data/Demo.kt). */
    private fun demoReply(text: String): SendOutcome {
        val (running, done) = Demo.reply(text, _view.value.turns.size)
        _view.value = _view.value.copy(turns = _view.value.turns + running, suggestion = "")
        scope.launch {
            delay(4_000)
            _view.value = _view.value.copy(turns = _view.value.turns.map { if (it.turn_id == done.turn_id) done else it })
        }
        return SendOutcome.Sent
    }

    suspend fun interrupt(): String? = try {
        link.call(Envelope(interrupt = Interrupt(session = ref)))
        null
    } catch (e: HubError) {
        e.message
    }

    /** Changes the thinking effort or the model for this session only; null on success, else why not. */
    suspend fun setOptions(effort: String = "", model: String = "", permissionMode: String = ""): String? =
        act(Envelope(set_session_options = SetSessionOptions(session = ref, effort = effort, model = model, permission_mode = permissionMode)))

    /** Asks the agent to compact its context. */
    suspend fun compact(): String? = act(Envelope(compact = Compact(session = ref)))

    /** Ends the session: the agent exits on its own, and with closePane its pane closes once it is gone. */
    suspend fun endSession(closePane: Boolean): String? =
        act(Envelope(end_session = EndSession(session = ref, close_pane = closePane)))

    /**
     * Back to the computer (docs/architecture.md §8.6): lets go of its
     * terminal, hands the cards back to it, and herdr there shows the pane.
     * What was done, or why not.
     */
    /**
     * Hands the queued messages to the agent now, or takes one back out of
     * the queue; a taken one comes back in full (docs/protocol.md §6.5).
     */
    suspend fun queueAction(kind: QueueActionKind, index: Int, text: String): Result<String> = try {
        val r = link.call(Envelope(queue_action = QueueAction(session = ref, action = kind, index = index, text = text)))
        Result.success(r.queue_action_result?.text.orEmpty())
    } catch (e: HubError) {
        Result.failure(Exception(when {
            e.code == "not_found" -> "那条已经不在排队了"
            // Pi: another queued message was typed on the computer; queuing it again would lose it.
            e.code == "invalid" && kind == QueueActionKind.QUEUE_ACTION_KIND_WITHDRAW -> "排队里还有电脑上打的消息，没法只撤这一条"
            else -> reason(e)
        }))
    }

    /**
     * Stops what the agent runs in the background: one task, or all of them
     * where the agent can only do that (docs/protocol.md §6.7). Null when done.
     */
    suspend fun stopBackground(toolUseId: String, all: Boolean): String? = try {
        link.call(Envelope(stop_background_task = StopBackgroundTask(session = ref, tool_use_id = toolUseId, all = all)))
        null
    } catch (e: HubError) {
        if (e.code == "not_found") "已经不在跑了" else reason(e)
    }

    /** Goes back to before one of the user's messages (docs/protocol.md §6.6). */
    suspend fun rewind(t: Turn, skip: Int, restoreCode: Boolean): Result<Rewound> = try {
        val r = link.call(
            Envelope(rewind = Rewind(session = ref, prompt = t.prompt, skip = skip, restore_code = restoreCode, turn_id = t.turn_id)),
            timeoutMs = 100_000,
        )
        Result.success(r.rewound ?: Rewound())
    } catch (e: HubError) {
        Result.failure(Exception(if (e.code == "not_found") "agent 的列表里找不到这句话" else reason(e)))
    }

    suspend fun returnToComputer(): Result<ReturnedToComputer> = try {
        Result.success(link.call(Envelope(return_to_computer = ReturnToComputer(session = ref, focus = true))).returned_to_computer ?: ReturnedToComputer())
    } catch (e: HubError) {
        Result.failure(Exception(reason(e)))
    }

    /** Resumes an ended session: runs the agent again with --resume, same conversation, in a fresh pane. */
    suspend fun resume(cwd: String, launcher: String, workspace: String, model: String = "", permissionMode: String = ""): String? =
        act(Envelope(start_session = StartSession(
            machine_id = ref.machine_id, env_id = ref.env_id, cwd = cwd,
            launcher = launcher, workspace = workspace, resume_agent_session_id = ref.session_id,
            model = model, permission_mode = permissionMode,
        )))

    /** Ends the session and resumes it with a model the agent was started without (ModelOption.relaunch), in the same permission mode. */
    suspend fun relaunch(s: SessionSummary, model: String): String? =
        endSession(closePane = true) ?: resume(s.cwd, s.launcher, s.workspace_name, model, s.permission_mode)

    /** The models the agent offers, or why not. */
    suspend fun listModels(): Pair<List<ModelOption>, String?> = try {
        link.call(Envelope(list_models = ListModels(session = ref))).model_list?.models.orEmpty() to null
    } catch (e: HubError) {
        emptyList<ModelOption>() to reason(e)
    }

    /** What the session's directory changed, as git sees it (docs/features.md §3.6), or why not. */
    suspend fun listChanges(): Pair<ChangeList?, String?> = try {
        link.call(Envelope(list_changes = ListChanges(session = ref)), timeoutMs = 30_000).change_list to null
    } catch (e: HubError) {
        null to reason(e)
    }

    /** Files of the session's directory whose path has query, for "@" (docs/ui-polish.md U7). */
    suspend fun listFiles(query: String): List<String> = try {
        link.call(Envelope(list_files = ListFiles(session = ref, query = query))).file_list?.paths.orEmpty()
    } catch (_: HubError) {
        emptyList()
    }

    /** The slash commands to offer, asked for once (docs/features.md §3.7); null until they come. */
    var commands by mutableStateOf<List<CommandOption>?>(null)
        private set
    private var askingCommands = false

    suspend fun loadCommands() {
        if (commands != null || askingCommands) return
        askingCommands = true
        try {
            commands = link.call(Envelope(list_commands = ListCommands(session = ref))).command_list?.commands.orEmpty()
        } catch (_: HubError) {
        } finally {
            askingCommands = false
        }
    }

    private suspend fun act(req: Envelope): String? = try {
        link.call(req)
        null
    } catch (e: HubError) {
        reason(e)
    }

    private fun reason(e: HubError): String = e.detail?.refusal?.let(::refusalText)
        ?: when (e.code) {
            "unsupported" -> "这个 agent 还不能在手机上改"
            "invalid" -> "这个会话没有这个选项"
            "env_offline" -> "那台电脑离线了"
            else -> e.message ?: e.code
        }

    /**
     * Only with the app in front: a page left open in the background did not
     * see a turn end there, nor its notification (docs/ui-polish.md F11).
     */
    suspend fun markSeen() {
        val front = withContext(Dispatchers.Main) {
            ProcessLifecycleOwner.get().lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)
        }
        if (!front) return
        runCatching { link.call(Envelope(mark_seen = MarkSeen(session = ref))) }
    }
}

fun refusalText(r: SendRefusal): String = when (r.refusal) {
    bonfire.v1.Refusal.REFUSAL_DIALOG_OPEN -> "终端里有对话框挡着，先处理它"
    bonfire.v1.Refusal.REFUSAL_INPUT_DRAFT -> "电脑上的输入框里有没发出去的字"
    bonfire.v1.Refusal.REFUSAL_PANE_CHANGED -> "那个窗格里已经换成别的程序或会话了"
    bonfire.v1.Refusal.REFUSAL_SESSION_OFFLINE -> "agent 没在运行"
    bonfire.v1.Refusal.REFUSAL_ENV_OFFLINE -> "那台电脑离线了"
    bonfire.v1.Refusal.REFUSAL_BUSY -> "Agent 正在工作，等这一轮做完"
    bonfire.v1.Refusal.REFUSAL_NOT_CONFIRMED -> "没改成，去终端看看"
    bonfire.v1.Refusal.REFUSAL_PINNED -> "电脑上用环境变量 CLAUDE_CODE_EFFORT_LEVEL 定了强度，在这里改不了"
    bonfire.v1.Refusal.REFUSAL_OPEN_ELSEWHERE -> "这个会话已经在电脑上的窗格里开着"
    else -> "没发出去"
}
