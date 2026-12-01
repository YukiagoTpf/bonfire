package app.bonfire.shell

import app.bonfire.net.HubError
import app.bonfire.net.HubProtocol
import bonfire.v1.Envelope
import bonfire.v1.TunnelAck
import bonfire.v1.TunnelClose
import bonfire.v1.TunnelData
import bonfire.v1.TunnelOpen
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.cancel
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import okio.ByteString
import okio.ByteString.Companion.toByteString
import java.io.IOException
import java.net.BindException
import java.net.InetAddress
import java.net.Proxy
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.TimeUnit

internal data class PortTarget(val machine: String, val env: String, val port: Int) {
    constructor(args: BridgeArgs) : this(args.text("machine", 200), args.text("env", 200), args.integer("port", 1, 65535).toInt())
}

internal class LocalPort(val port: Int, val failure: StateFlow<String?>, private var release: (() -> Unit)?) {
    fun close() {
        release?.invoke()
        release = null
    }
}

internal const val NATIVE_TUNNEL_PREFIX = "android-native:"

internal fun Envelope.tunnelEventId(): String? = tunnel_data?.tunnel_id ?: tunnel_close?.tunnel_id

internal fun Envelope.usesNativeTunnelId(): Boolean =
    (tunnel_open?.tunnel_id ?: tunnel_opened?.tunnel_id ?: tunnel_ack?.tunnel_id ?: tunnelEventId())
        ?.startsWith(NATIVE_TUNNEL_PREFIX) == true

/** Holds the loopback listeners, title cache and TCP streams of one welcomed page wire. */
internal class ShellPorts(
    parent: CoroutineScope,
    private val call: NativeCall,
    private val send: (Envelope) -> Boolean,
    private val clock: () -> Long = { System.nanoTime() / 1_000_000 },
) {
    private class Forward(val target: PortTarget, val listeners: List<ServerSocket>) {
        val failure = MutableStateFlow<String?>(null)
        val jobs = mutableListOf<Job>()
        var users = 0
    }

    private class Connection(val id: String, val socket: Socket, val forward: Forward) {
        val incoming = Channel<ByteString>(256)
        lateinit var job: Job
        var queuedBytes = 0
        var remoteClosed = false
    }

    private data class Page(val title: String?, val at: Long)

    // State belongs to the page wire dispatcher. Only blocking socket/HTTP I/O leaves it.
    private val scope = CoroutineScope(parent.coroutineContext + SupervisorJob(parent.coroutineContext[Job]))
    private val bindLock = Mutex()
    private val forwards = mutableMapOf<PortTarget, Forward>()
    private val connections = mutableMapOf<String, Connection>()
    private val pages = LinkedHashMap<PortTarget, Page>(16, 0.75f, true)
    private val checks = mutableMapOf<PortTarget, Deferred<String?>>()
    private var nextId = 0L
    private var closed = false

    suspend fun open(target: PortTarget): LocalPort = bindLock.withLock {
        if (closed) throw NativeReplies.disconnected()
        val forward = forwards[target] ?: start(target)
        forward.users++
        LocalPort(forward.listeners.first().localPort, forward.failure.asStateFlow()) {
            if (--forward.users == 0) stop(forward)
        }
    }

    private suspend fun start(target: PortTarget): Forward {
        var listeners = emptyList<ServerSocket>()
        var registered = false
        try {
            withContext(Dispatchers.IO) {
                listeners = try {
                    bindLoopback(target.port)
                } catch (_: IOException) {
                    bindLoopback(0)
                }
            }
            if (closed) throw NativeReplies.disconnected()
            val forward = Forward(target, listeners)
            forwards[target] = forward
            registered = true
            for (listener in listeners) forward.jobs += scope.launch { accept(forward, listener) }
            return forward
        } finally {
            if (!registered) listeners.forEach { runCatching { it.close() } }
        }
    }

    suspend fun title(target: PortTarget): String? {
        if (closed) return null
        pages[target]?.takeIf { clock() - it.at < RECHECK_MS }?.let { return it.title }
        val check = checks.getOrPut(target) {
            scope.async(start = CoroutineStart.LAZY) {
                try {
                    val title = probe(target)
                    cache(target, title)
                    title
                } finally {
                    checks.remove(target)
                }
            }
        }
        return try {
            check.await()
        } catch (error: CancellationException) {
            currentCoroutineContext().ensureActive()
            if (!closed) throw error
            null
        }
    }

    fun remember(target: PortTarget, title: String) {
        if (!closed && title.isNotBlank()) cache(target, title)
    }

    private fun cache(target: PortTarget, title: String?) {
        pages[target] = Page(title, clock())
        if (pages.size > 64) pages.remove(pages.keys.first())
    }

    private suspend fun probe(target: PortTarget): String? = try {
        val local = open(target)
        try {
            withContext(Dispatchers.IO) {
                val request = Request.Builder().url("http://127.0.0.1:${local.port}/")
                    .header("Accept", "text/html")
                    .header("Connection", "close")
                    .build()
                probeClient.newCall(request).execute().use { response ->
                    val input = response.body.source()
                    input.request(PROBE_BYTES)
                    portHtmlTitle(input.buffer.readUtf8(minOf(input.buffer.size, PROBE_BYTES))).orEmpty()
                }
            }
        } finally {
            local.close()
        }
    } catch (_: IOException) {
        null
    } catch (_: HubError) {
        null
    }

    private suspend fun accept(forward: Forward, listener: ServerSocket) {
        while (true) {
            var accepted: Socket? = null
            var handedOff = false
            try {
                withContext(Dispatchers.IO) { accepted = listener.accept() }
                if (forwards[forward.target] !== forward || connections.size >= MAX_CONNECTIONS) continue
                val id = NATIVE_TUNNEL_PREFIX + ++nextId
                val connection = Connection(id, checkNotNull(accepted), forward)
                connection.job = scope.launch(start = CoroutineStart.LAZY) { serve(connection) }
                connections[id] = connection
                handedOff = true
                connection.job.start()
            } catch (_: IOException) {
                return
            } finally {
                if (!handedOff) runCatching { accepted?.close() }
            }
        }
    }

    fun receive(frame: Envelope) {
        val connection = connections[frame.tunnelEventId()] ?: return
        if (connection.remoteClosed) return
        frame.tunnel_data?.let { data ->
            val bytes = data.data_
            if (bytes.size !in 1..CHUNK || connection.queuedBytes + bytes.size > MAX_PENDING ||
                connection.incoming.trySend(bytes).isFailure) {
                end(connection, tell = true)
                return
            }
            connection.queuedBytes += bytes.size
        }
        frame.tunnel_close?.let { close ->
            if (close.reason == "machine gone") connection.forward.failure.value = "电脑不在线"
            connection.remoteClosed = true
            // A close can follow the last data frame before the local writer catches up.
            connection.incoming.close()
        }
    }

    private suspend fun serve(connection: Connection) {
        val id = connection.id
        if (connections[id] !== connection) return
        val forward = connection.forward
        val target = forward.target
        var tell = true
        try {
            val reply = call.call(Envelope(tunnel_open = TunnelOpen(
                machine_id = target.machine, env_id = target.env, port = target.port, tunnel_id = id,
            )), 15_000)
            if (connections[id] !== connection) return
            if (reply.tunnel_opened?.tunnel_id != id) throw IOException("unexpected tunnel reply")
            if (!connection.remoteClosed) forward.failure.value = null
            pipe(connection)
        } catch (error: HubError) {
            forward.failure.value = portFailure(error)
            tell = error.sent
        } catch (_: IOException) {
            // A local or remote socket ended.
        } finally {
            end(connection, tell)
        }
    }

    private suspend fun pipe(connection: Connection) = coroutineScope {
        val socket = connection.socket
        val id = connection.id
        val writer = launch {
            var received = 0L
            try {
                for (bytes in connection.incoming) {
                    withContext(Dispatchers.IO) { socket.getOutputStream().write(bytes.toByteArray()) }
                    connection.queuedBytes -= bytes.size
                    received += bytes.size
                    if (!send(Envelope(tunnel_ack = TunnelAck(tunnel_id = id, received = received)))) break
                }
            } finally {
                end(connection, tell = true)
            }
        }
        try {
            val buffer = ByteArray(CHUNK)
            while (true) {
                val count = withContext(Dispatchers.IO) { socket.getInputStream().read(buffer) }
                if (count < 0) break
                if (count > 0 && !send(Envelope(tunnel_data = TunnelData(tunnel_id = id, data_ = buffer.toByteString(0, count))))) break
            }
        } finally {
            end(connection, tell = true)
            writer.cancel()
        }
    }

    private fun end(connection: Connection, tell: Boolean) {
        if (connections.remove(connection.id) == null) return
        connection.incoming.cancel()
        runCatching { connection.socket.close() }
        if (tell && !connection.remoteClosed) send(Envelope(tunnel_close = TunnelClose(tunnel_id = connection.id)))
        connection.job.cancel()
    }

    private fun stop(forward: Forward) {
        if (forwards[forward.target] !== forward) return
        forwards.remove(forward.target)
        forward.listeners.forEach { runCatching { it.close() } }
        forward.jobs.forEach(Job::cancel)
        connections.values.filter { it.forward === forward }.forEach { end(it, tell = !closed) }
    }

    fun close() {
        closed = true
        forwards.values.toList().forEach {
            it.failure.value = HubProtocol.DISCONNECTED
            stop(it)
        }
        pages.clear()
        scope.cancel()
    }

    private companion object {
        const val CHUNK = 32 * 1024
        const val MAX_PENDING = 256 * 1024 + CHUNK
        const val MAX_CONNECTIONS = 64
        const val PROBE_BYTES = 64L * 1024
        const val RECHECK_MS = 60_000L
        val probeClient = OkHttpClient.Builder().proxy(Proxy.NO_PROXY)
            .followRedirects(false).retryOnConnectionFailure(false).callTimeout(8, TimeUnit.SECONDS).build()
    }
}

private fun bindLoopback(port: Int): List<ServerSocket> {
    val first = ServerSocket(port, 50, InetAddress.getByName("127.0.0.1"))
    val second = try {
        ServerSocket(first.localPort, 50, InetAddress.getByName("::1"))
    } catch (error: IOException) {
        if (port != 0 && error is BindException) {
            first.close()
            throw error
        }
        null
    }
    return listOfNotNull(first, second)
}

private val titleTag = Regex("""<title[^>]*>([^<]*)</title>""", RegexOption.IGNORE_CASE)

internal fun portHtmlTitle(html: String) =
    titleTag.find(html)?.groupValues?.get(1)?.trim()?.replace("&amp;", "&")?.ifEmpty { null }

internal fun portFailure(error: HubError): String = when (error.code) {
    "unsupported" -> "这台电脑上的 bonfire 太旧，更新以后再试"
    "forbidden" -> if ("off" in error.message.orEmpty()) "这台电脑关掉了端口转发（disable_port_forward）"
        else "只有主人设备能打开电脑上的网页"
    "not_found" -> "没在运行"
    "env_offline" -> "电脑不在线"
    "disconnected" -> HubProtocol.DISCONNECTED
    "timeout" -> "Firelink 没有回应"
    else -> "连不上电脑上的网页"
}
