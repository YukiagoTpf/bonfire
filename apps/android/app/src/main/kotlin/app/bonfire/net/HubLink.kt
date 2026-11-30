package app.bonfire.net

import app.bonfire.data.HUB_UPDATE_CAP
import app.bonfire.data.PAIR_REQUESTS_CAP
import app.bonfire.data.RelayRoute
import app.bonfire.data.SPACES_CAP
import app.bonfire.data.SpaceTransport
import bonfire.v1.ClientHello
import bonfire.v1.Envelope
import bonfire.v1.Error
import bonfire.v1.Welcome
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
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
class HubError(val code: String, message: String, val detail: Error? = null, val sent: Boolean = false) : Exception(message) {
    val inFlight: Boolean get() = sent || detail?.in_flight == true
}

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
    /** Supplies an HTTPS CONNECT relay route when direct connection fails before Welcome. */
    private val relayRoute: () -> RelayRoute? = { null },
    private val relayClient: (RelayRoute) -> OkHttpClient = { route ->
        RelayClient.build(client, client.hostnameVerifier, route)
    },
    /** Runs after every hello, e.g. to subscribe. */
    private val onOnline: suspend (HubLink) -> Unit,
) {
    private val _status = MutableStateFlow<LinkStatus>(LinkStatus.Connecting)
    val status: StateFlow<LinkStatus> = _status
    private val _transport = MutableStateFlow<SpaceTransport>(SpaceTransport.Direct)
    val transport: StateFlow<SpaceTransport> = _transport

    private val _events = MutableSharedFlow<Envelope>(extraBufferCapacity = 4096)
    /** The hub's events, in order. */
    val events: SharedFlow<Envelope> = _events

    private val ids = AtomicLong(0)
    private val pending = ConcurrentHashMap<Long, CompletableDeferred<Envelope>>()
    @Volatile private var ws: WebSocket? = null
    @Volatile private var activeHttp: OkHttpClient = client
    private var cachedRelay: Pair<RelayRoute, OkHttpClient>? = null
    private var job: Job? = null
    private val kicks = Channel<Unit>(Channel.CONFLATED)

    /** The HTTP client matching the active transport (direct or relay proxy), for files. */
    val http: OkHttpClient get() = activeHttp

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
        activeHttp = client
        _transport.value = SpaceTransport.Direct
        if (_status.value !is LinkStatus.Rejected) _status.value = LinkStatus.Offline(System.currentTimeMillis(), "stopped")
    }

    /** Reconnects now instead of waiting out the backoff (network is back). */
    fun kick() {
        kicks.trySend(Unit)
    }

    private fun isRejected(code: Int) = when (code) {
        CloseCode.VERSION, CloseCode.AUTH, CloseCode.REPLACED, CloseCode.REVOKED -> true
        else -> false
    }

    private fun clientFor(route: RelayRoute?): OkHttpClient {
        if (route == null) return client
        val prev = cachedRelay
        if (prev != null && prev.first == route) return prev.second
        prev?.second?.connectionPool?.evictAll()
        val built = relayClient(route)
        cachedRelay = route to built
        return built
    }

    private suspend fun run() {
        var backoff = BACKOFF_MIN
        while (scope.isActive) {
            val opened = System.currentTimeMillis()
            // Direct first; if it fails before Welcome and a relay route exists, try relay (docs/spaces.md §2.3).
            val direct = session(via = null)
            if (isRejected(direct.code)) {
                _transport.value = SpaceTransport.Direct
                activeHttp = client
                _status.value = LinkStatus.Rejected(direct.code)
                return
            }
            var code = direct.code
            if (!direct.welcomed && scope.isActive) {
                val route = relayRoute()
                if (route != null) {
                    val relayed = session(via = route)
                    code = relayed.code
                    if (isRejected(code)) {
                        _transport.value = SpaceTransport.Direct
                        activeHttp = client
                        _status.value = LinkStatus.Rejected(code)
                        return
                    }
                }
            }
            _transport.value = SpaceTransport.Direct
            activeHttp = client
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

    private data class AttemptResult(val code: Int, val welcomed: Boolean)

    /** One connection, from dial to close. Returns `(closeCode, welcomed)`. */
    private suspend fun session(via: RelayRoute?): AttemptResult {
        val closed = CompletableDeferred<Int>()
        val attemptClient = clientFor(via)
        val req = Request.Builder().url(wsUrl()).header("Authorization", "Bonfire $token").build()
        val socket = attemptClient.newWebSocket(req, object : WebSocketListener() {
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
        var welcomed = false
        val hello = scope.launch {
            try {
                // Bind explicitly to this attempt's socket so a slow-starting coroutine can never touch a subsequent attempt's WebSocket.
                val reply = requestOn(
                    socket,
                    Envelope(client_hello = ClientHello(
                        protocol_version = PROTOCOL_VERSION, app_version = appVersion, platform = "android",
                        device_id = deviceId, capabilities = CLIENT_CAPABILITIES,
                    )),
                )
                val welcome = reply.welcome ?: throw HubError("internal", "no welcome")
                welcomed = true
                activeHttp = attemptClient
                _transport.value = via?.let { SpaceTransport.Relay(it.viaHubId, it.viaHubName) } ?: SpaceTransport.Direct
                _status.value = LinkStatus.Online(welcome)
                onOnline(this@HubLink)
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (e: Exception) {
                socket.cancel()
            }
        }
        val code = try {
            closed.await()
        } finally {
            hello.cancelAndJoin()
            if (ws === socket) ws = null
            activeHttp = client
            _transport.value = SpaceTransport.Direct
            for ((_, d) in pending) d.completeExceptionally(HubError("disconnected", DISCONNECTED, sent = true))
            pending.clear()
        }
        return AttemptResult(code, welcomed)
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
        return requestOn(socket, body, timeoutMs)
    }

    private suspend fun requestOn(socket: WebSocket, body: Envelope, timeoutMs: Long = CALL_TIMEOUT): Envelope {
        currentCoroutineContext().ensureActive()
        val id = ids.incrementAndGet()
        val d = CompletableDeferred<Envelope>()
        pending[id] = d
        val env = body.copy(v = PROTOCOL_VERSION, id = id)
        if (!socket.send(Envelope.ADAPTER.encode(env).toByteString())) {
            pending.remove(id)
            throw NotSent()
        }
        val reply = try {
            withTimeoutOrNull(timeoutMs) { d.await() } ?: throw HubError("timeout", "Firelink 没有回应", sent = true)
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
        val CLIENT_CAPABILITIES = listOf("terminal", HUB_UPDATE_CAP, SPACES_CAP, "fire_keeper_swap", PAIR_REQUESTS_CAP)
        const val CALL_TIMEOUT = 40_000L
        const val BACKOFF_MIN = 1_000L
        const val BACKOFF_MAX = 30_000L
        const val STABLE_AFTER = 10_000L
        /** How long a request waits for the hub to come back before it fails. */
        const val WAIT_FOR_HUB = 10_000L
        const val DISCONNECTED = "没连上 Firelink"
    }
}
