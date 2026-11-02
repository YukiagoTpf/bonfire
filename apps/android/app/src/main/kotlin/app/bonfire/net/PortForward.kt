package app.bonfire.net

import android.util.Log
import bonfire.v1.DeviceRole
import bonfire.v1.Envelope
import bonfire.v1.TunnelAck
import bonfire.v1.TunnelClose
import bonfire.v1.TunnelData
import bonfire.v1.TunnelOpen
import java.io.IOException
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.async
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.launch
import kotlinx.coroutines.runInterruptible
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import okio.ByteString.Companion.toByteString

/**
 * Port forwarding (docs/protocol.md §9.6): the phone listens on a loopback
 * port and passes each connection to that port on a machine through the
 * hub, so a page the agent serves opens in the app, hot reload and all.
 */
object PortForwards {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val forwards = ConcurrentHashMap<String, PortForward>()
    private val pages = ConcurrentHashMap<String, Page>()
    private val checks = ConcurrentHashMap<String, Deferred<Page>>()
    private val lock = Mutex()
    private const val RECHECK_AFTER = 60_000L
    private val http = OkHttpClient.Builder().callTimeout(8, TimeUnit.SECONDS).build()

    /** What a page's chip says. */
    data class Page(val up: Boolean = false, val title: String = "", val at: Long = System.currentTimeMillis())

    fun key(link: HubLink, machine: String, env: String, port: Int) = "${System.identityHashCode(link)}|$machine/$env:$port"

    /** The local port that reaches the machine's port, listening from now on. */
    suspend fun open(link: HubLink, machine: String, env: String, port: Int): Int = lock.withLock {
        val k = key(link, machine, env, port)
        forwards[k]?.local?.let { return it }
        val f = PortForward(link, machine, env, port, scope) { forwards.remove(k) }
        forwards[k] = f
        f.start()
    }

    /** Why the last connection to the port failed, in words for the page. */
    fun failure(key: String): String? = forwards[key]?.failure

    fun remember(title: String, key: String) {
        pages[key] = Page(up = true, title = title)
    }

    /**
     * Whether the page answers and its title, asked through the tunnel once a minute at most. Not cancelled
     * with the chip that asked: the others asking wait for the same answer.
     */
    suspend fun page(link: HubLink, machine: String, env: String, port: Int): Page {
        val k = key(link, machine, env, port)
        pages[k]?.takeIf { System.currentTimeMillis() - it.at < RECHECK_AFTER }?.let { return it }
        val check = checks.computeIfAbsent(k) {
            // Lazy: it starts once in the map, so it is out of it when done.
            scope.async(start = CoroutineStart.LAZY) {
                val p = fetch(link, machine, env, port)
                pages[k] = p
                checks.remove(k)
                p
            }
        }
        return check.await()
    }

    private suspend fun fetch(link: HubLink, machine: String, env: String, port: Int): Page = runCatching {
        val local = open(link, machine, env, port)
        http.newCall(Request.Builder().url("http://127.0.0.1:$local/").header("Accept", "text/html").build()).execute().use { r ->
            val html = r.body?.source()?.let { s -> s.request(64L shl 10); s.buffer.snapshot().utf8() } ?: ""
            Page(up = true, title = htmlTitle(html) ?: "")
        }
    }.getOrDefault(Page())

    fun htmlTitle(html: String): String? {
        val m = Regex("""<title[^>]*>([^<]*)</title>""", RegexOption.IGNORE_CASE).find(html) ?: return null
        return m.groupValues[1].trim().replace("&amp;", "&").ifEmpty { null }
    }

    fun isOwner(link: HubLink) = (link.status.value as? LinkStatus.Online)?.welcome?.role == DeviceRole.DEVICE_ROLE_OWNER
}

/** One machine's port: loopback listeners whose connections each become a tunnel. */
private class PortForward(
    val link: HubLink,
    val machine: String,
    val env: String,
    val port: Int,
    val scope: CoroutineScope,
    val onGone: () -> Unit,
) {
    @Volatile var local: Int? = null
    @Volatile var failure: String? = null
    private val sockets = mutableListOf<ServerSocket>()
    private val conns = ConcurrentHashMap<String, Tunnel>()
    private val jobs = mutableListOf<Job>()
    private val ids = AtomicLong(0)

    private class Tunnel(val socket: Socket) {
        /** The machine's bytes, in order, for the page. */
        val out = Channel<ByteArray>(Channel.UNLIMITED)
        var received = 0L
    }

    /** Listens on the same port when it is free (pages that name their own address keep working), else on any. */
    suspend fun start(): Int = withContext(Dispatchers.IO) {
        val v4 = InetAddress.getByName("127.0.0.1")
        val first = runCatching { ServerSocket(port, 50, v4) }.getOrElse { ServerSocket(0, 50, v4) }
        sockets += first
        // localhost may be ::1 to the page; the same port there too, if it can.
        runCatching { ServerSocket(first.localPort, 50, InetAddress.getByName("::1")) }.onSuccess { sockets += it }
        for (s in sockets) jobs += scope.launch { accept(s) }
        jobs += scope.launch {
            link.events.collect { ev ->
                ev.tunnel_data?.let { d -> conns[d.tunnel_id]?.out?.trySend(d.data_.toByteArray()) }
                ev.tunnel_close?.let { c -> conns[c.tunnel_id]?.out?.close() }
            }
        }
        jobs += scope.launch {
            link.status.collect { if (it !is LinkStatus.Online) closeAll() }
        }
        first.localPort.also { local = it }
    }

    private suspend fun accept(server: ServerSocket) {
        while (true) {
            val s = try {
                runInterruptible { server.accept() }
            } catch (e: IOException) {
                // Closed: the forward is done.
                stop()
                return
            }
            val id = "p${ids.incrementAndGet()}-${(0..Int.MAX_VALUE).random()}"
            val t = Tunnel(s)
            conns[id] = t
            scope.launch { serve(id, t) }
        }
    }

    private suspend fun serve(id: String, t: Tunnel) {
        try {
            link.call(Envelope(tunnel_open = TunnelOpen(machine_id = machine, env_id = env, port = port, tunnel_id = id)), 15_000)
            failure = null
        } catch (e: Exception) {
            Log.i("Bonfire", "tunnel to :$port failed: ${e.message}")
            failure = describe(e, port)
            end(id, tell = false)
            return
        }
        // The machine's bytes to the page, acknowledged as written.
        scope.launch {
            val out = t.socket.getOutputStream()
            try {
                for (b in t.out) {
                    runInterruptible { out.write(b); out.flush() }
                    t.received += b.size
                    link.notify(Envelope(tunnel_ack = TunnelAck(tunnel_id = id, received = t.received)))
                }
                // The machine closed its end: the page gets the end too.
                runCatching { t.socket.shutdownOutput() }
            } catch (_: IOException) {
                end(id, tell = true)
            }
        }
        // The page's bytes to the machine, as they come.
        val buf = ByteArray(32 shl 10)
        val input = t.socket.getInputStream()
        while (true) {
            val n = try { runInterruptible { input.read(buf) } } catch (_: IOException) { -1 }
            if (n < 0) break
            if (n > 0 && !link.notify(Envelope(tunnel_data = TunnelData(tunnel_id = id, data_ = buf.copyOf(n).toByteString())))) {
                return end(id, tell = false)
            }
        }
        end(id, tell = true)
    }

    private fun end(id: String, tell: Boolean) {
        val t = conns.remove(id) ?: return
        t.out.close()
        runCatching { t.socket.close() }
        if (tell) link.notify(Envelope(tunnel_close = TunnelClose(tunnel_id = id)))
    }

    private fun closeAll() {
        for (id in conns.keys.toList()) end(id, tell = false)
    }

    private fun stop() {
        if (local == null) return
        local = null
        closeAll()
        for (s in sockets) runCatching { s.close() }
        for (j in jobs) j.cancel()
        onGone()
    }

    companion object {
        fun describe(e: Exception, port: Int): String = when ((e as? HubError)?.code) {
            "unsupported" -> "这台电脑上的 bonfire 太旧，更新以后再试"
            "forbidden" -> if ("off" in (e.message ?: "")) "这台电脑关掉了端口转发（disable_port_forward）" else "只有主人设备能打开电脑上的网页"
            "not_found" -> "电脑上的 :$port 没有程序在听"
            "env_offline" -> "电脑不在线"
            else -> e.message ?: "连不上"
        }
    }
}

private val namedPort = Regex("""(?:https?://)?(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1]):(\d{2,5})(/[^\s)\]>'"`*，。）]*)?""", RegexOption.IGNORE_CASE)

/** Ports an answer names on the machine ("localhost:5173", "http://127.0.0.1:8000/docs"), with the path to open; at most 3. */
fun namedPorts(text: String): List<Pair<Int, String>> {
    if (':' !in text) return emptyList()
    val out = mutableListOf<Pair<Int, String>>()
    for (m in namedPort.findAll(text)) {
        val port = m.groupValues[1].toIntOrNull()?.takeIf { it in 1..65535 } ?: continue
        val path = m.groupValues[2].trimEnd('.', ',', ';', ':').ifEmpty { "/" }
        if (out.none { it.first == port }) out += port to path
        if (out.size == 3) break
    }
    return out
}
