package app.bonfire.net

import app.bonfire.data.HUB_UPDATE_CAP
import bonfire.v1.ClientHello
import bonfire.v1.Envelope
import bonfire.v1.Error
import bonfire.v1.Welcome
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.withTimeoutOrNull
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString
import okio.ByteString.Companion.toByteString
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicLong
import kotlin.random.Random

/** An error reply from the hub (docs/protocol.md §10). */
class HubError(val code: String, message: String, val detail: Error? = null) : Exception(message)

/** Close codes (docs/protocol.md §3.3). */
object CloseCode {
    const val VERSION = 4400
    const val AUTH = 4401
    const val REPLACED = 4409
    const val REVOKED = 4410
    const val TOO_MANY = 4429
    const val OVERLOADED = 1013
}

sealed interface LinkStatus {
    data object Connecting : LinkStatus
    data class Online(val welcome: Welcome) : LinkStatus
    /** Lost; retrying. since is when it went down. */
    data class Offline(val since: Long, val reason: String) : LinkStatus
    /** The hub turned this device away for good (close code). */
    data class Rejected(val code: Int) : LinkStatus
}

/**
 * One connection to a hub (docs/protocol.md §3): says hello, lets the
 * owner subscribe, and reconnects with backoff until stopped or rejected.
 */
class HubLink(
    private val url: String,
    private val token: String,
    private val deviceId: String,
    private val appVersion: String,
    private val client: OkHttpClient,
    private val scope: CoroutineScope,
    /** Runs after every hello, e.g. to subscribe. */
    private val onOnline: suspend (HubLink) -> Unit,
) {
    private val _status = MutableStateFlow<LinkStatus>(LinkStatus.Connecting)
    val status: StateFlow<LinkStatus> = _status

    private val _events = MutableSharedFlow<Envelope>(extraBufferCapacity = 4096)
    /** The hub's events, in order. */
    val events: SharedFlow<Envelope> = _events

    private val ids = AtomicLong(0)
    private val pending = ConcurrentHashMap<Long, CompletableDeferred<Envelope>>()
    @Volatile private var ws: WebSocket? = null
    private var job: Job? = null
    private val kicks = Channel<Unit>(Channel.CONFLATED)

    /** The HTTP client the connection uses, for files. */
    val http: OkHttpClient get() = client

    /** An HTTP request to the hub with this device's token (docs/protocol.md §3.4), for files. */
    fun httpRequest(path: String, query: Map<String, String> = emptyMap()): Request.Builder {
        val u = (url + path).toHttpUrl().newBuilder().apply { query.forEach { (k, v) -> addQueryParameter(k, v) } }.build()
        return Request.Builder().url(u).header("Authorization", "Bonfire $token")
    }

    fun start() {
        if (job != null) return
        // Lost from now, not from when it was stopped: the first seconds
        // show no "can't reach" (docs/protocol.md §3.2).
        if (_status.value is LinkStatus.Offline) _status.value = LinkStatus.Offline(System.currentTimeMillis(), "connecting")
        job = scope.launch { run() }
    }

    fun stop() {
        job?.cancel()
        job = null
        ws?.close(1000, "bye")
        ws = null
        if (_status.value !is LinkStatus.Rejected) _status.value = LinkStatus.Offline(System.currentTimeMillis(), "stopped")
    }

    /** Reconnects now instead of waiting out the backoff (network is back). */
    fun kick() {
        kicks.trySend(Unit)
    }

    private suspend fun run() {
        var backoff = BACKOFF_MIN
        while (scope.isActive) {
            val opened = System.currentTimeMillis()
            val code = session()
            when (code) {
                CloseCode.VERSION, CloseCode.AUTH, CloseCode.REPLACED, CloseCode.REVOKED -> {
                    _status.value = LinkStatus.Rejected(code)
                    return
                }
            }
            if (_status.value !is LinkStatus.Offline) {
                _status.value = LinkStatus.Offline(System.currentTimeMillis(), "closed $code")
            }
            if (System.currentTimeMillis() - opened > STABLE_AFTER) backoff = BACKOFF_MIN
            var wait = (backoff * (0.7 + 0.3 * Random.nextDouble())).toLong()
            if (code == CloseCode.OVERLOADED) wait = maxOf(wait, 5_000)
            val kicked = withTimeoutOrNull(wait) { kicks.receive() }
            backoff = if (kicked != null) BACKOFF_MIN else minOf(backoff * 2, BACKOFF_MAX)
        }
    }

    /** One connection, from dial to close. Returns the close code (0 if none). */
    private suspend fun session(): Int {
        val closed = CompletableDeferred<Int>()
        // TODO(spaces-relay): docs/spaces.md §2.3
        val req = Request.Builder().url(wsUrl()).header("Authorization", "Bonfire $token").build()
        val socket = client.newWebSocket(req, object : WebSocketListener() {
            override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
                val env = runCatching { Envelope.ADAPTER.decode(bytes) }.getOrNull() ?: return
                if (env.reply_to != 0L) {
                    pending.remove(env.reply_to)?.complete(env)
                } else {
                    _events.tryEmit(env)
                }
            }

            override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                webSocket.close(1000, null)
                closed.complete(code)
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                closed.complete(code)
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                closed.complete(0)
            }
        })
        ws = socket
        val hello = scope.launch {
            try {
                val reply = request(
                    Envelope(client_hello = ClientHello(
                        protocol_version = PROTOCOL_VERSION, app_version = appVersion, platform = "android",
                        device_id = deviceId, capabilities = listOf("terminal", HUB_UPDATE_CAP),
                    ))
                )
                val welcome = reply.welcome ?: throw HubError("internal", "no welcome")
                _status.value = LinkStatus.Online(welcome)
                onOnline(this@HubLink)
            } catch (e: Exception) {
                socket.cancel()
            }
        }
        val code = closed.await()
        hello.cancel()
        ws = null
        for ((_, d) in pending) d.completeExceptionally(HubError("disconnected", DISCONNECTED))
        pending.clear()
        return code
    }

    private fun wsUrl(): String {
        val base = when {
            url.startsWith("https://") -> "wss://" + url.removePrefix("https://")
            url.startsWith("http://") -> "ws://" + url.removePrefix("http://")
            else -> url
        }
        return "$base/v1/client"
    }

    /**
     * Sends a request and waits for the reply; error replies throw HubError.
     * While the hub is being reconnected it waits for it a little first, and
     * a request the connection could not even take goes again on the next.
     */
    suspend fun call(body: Envelope, timeoutMs: Long = CALL_TIMEOUT): Envelope {
        repeat(2) {
            if (!waitOnline(minOf(timeoutMs, WAIT_FOR_HUB))) throw HubError("disconnected", DISCONNECTED)
            try {
                return request(body, timeoutMs)
            } catch (_: NotSent) {
            }
        }
        throw HubError("disconnected", DISCONNECTED)
    }

    /** Never left the phone: safe to send again. */
    private class NotSent : Exception()

    /** Waits for the hub, waking the loop if it waits out a backoff; false if stopped, turned away or too slow. */
    private suspend fun waitOnline(timeoutMs: Long): Boolean {
        if (_status.value is LinkStatus.Online && ws != null) return true
        if (job == null) return false
        kick()
        val st = withTimeoutOrNull(timeoutMs) { _status.first { it is LinkStatus.Online || it is LinkStatus.Rejected } }
        return st is LinkStatus.Online && ws != null
    }

    /** One request on the connection there is now. */
    private suspend fun request(body: Envelope, timeoutMs: Long = CALL_TIMEOUT): Envelope {
        val socket = ws ?: throw NotSent()
        val id = ids.incrementAndGet()
        val d = CompletableDeferred<Envelope>()
        pending[id] = d
        val env = body.copy(v = PROTOCOL_VERSION, id = id)
        if (!socket.send(Envelope.ADAPTER.encode(env).toByteString())) {
            pending.remove(id)
            throw NotSent()
        }
        val reply = try {
            withTimeout(timeoutMs) { d.await() }
        } finally {
            pending.remove(id)
        }
        reply.error?.let { throw HubError(it.code, it.message, it) }
        return reply
    }

    /**
     * Sends a request without waiting, from the connection's own scope: for
     * the last word of a page that is going away (its scope is cancelled).
     */
    fun send(body: Envelope) {
        scope.launch { runCatching { call(body) } }
    }

    /** Sends an event; false if not connected. */
    fun notify(body: Envelope): Boolean {
        val socket = ws ?: return false
        return socket.send(Envelope.ADAPTER.encode(body.copy(v = PROTOCOL_VERSION, id = 0)).toByteString())
    }

    companion object {
        const val PROTOCOL_VERSION = 1
        const val CALL_TIMEOUT = 40_000L
        const val BACKOFF_MIN = 1_000L
        const val BACKOFF_MAX = 30_000L
        const val STABLE_AFTER = 10_000L
        /** How long a request waits for the hub to come back before it fails. */
        const val WAIT_FOR_HUB = 10_000L
        const val DISCONNECTED = "没连上 Firelink"
    }
}
