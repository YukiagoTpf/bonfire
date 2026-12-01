package app.bonfire.shell

import android.content.Context
import app.bonfire.BuildConfig
import app.bonfire.data.Fleet
import app.bonfire.data.HubAccount
import app.bonfire.data.Hubs
import app.bonfire.data.RelayRoute
import app.bonfire.net.CloseCode
import app.bonfire.net.HubDialer
import app.bonfire.net.HubError
import app.bonfire.net.HubProtocol
import app.bonfire.net.LocalNetwork
import bonfire.v1.ClientHello
import bonfire.v1.ClientState
import bonfire.v1.DeviceRole
import bonfire.v1.Env
import bonfire.v1.Envelope
import bonfire.v1.Interaction
import bonfire.v1.Subscribe
import bonfire.v1.Welcome
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString
import okio.ByteString.Companion.toByteString
import java.util.Base64
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicLong

/** Owns the one page wire. Access and notifications are serialized on the application main scope. */
internal class ShellWires(
    private val context: Context,
    private val scope: CoroutineScope,
    private val hubs: Hubs,
    private val emit: (String, Any?) -> Unit,
    private val revoked: (String) -> Unit,
) {
    private class PageWire(val id: String, val account: HubAccount) {
        lateinit var job: Job
        var peer: WirePeer? = null
        var welcome: Welcome? = null
        var hello: ByteString? = null
        var helloId = 0L
        var opened = false
        var push: Job? = null
        var ports: ShellPorts? = null
    }

    private val locks = mutableMapOf<String, Mutex>()
    private var active: PageWire? = null
    private var idle: Job? = null
    private var suspended = true
    private var foreground = false
    private val forgetting = mutableSetOf<String>()
    @Volatile private var http: Pair<HubAccount, OkHttpClient>? = null

    val native: NativeHubCalls = object : NativeHubCalls(::welcomed) {
        override suspend fun <T> withShortLink(hub: String, block: suspend (NativeCall) -> T): T {
            // A page that has yet to say hello cannot be used. Release its slot before dialing.
            active?.takeIf { it.account.hubId == hub && it.welcome == null }?.let { finish(it, 1001) }
            return lock(hub).withLock {
                val account = hubs.accounts().firstOrNull { it.hubId == hub } ?: throw NativeReplies.disconnected()
                withTemporary(account, block)
            }
        }
    }

    private fun lock(hub: String) = locks.getOrPut(hub, ::Mutex)

    fun httpFor(account: HubAccount): OkHttpClient =
        http?.takeIf { it.first.hubId == account.hubId && it.first.token == account.token }?.second ?: hubs.httpFor(account.pin)

    fun setForeground(value: Boolean) {
        foreground = value
        idle?.cancel()
        if (value) {
            suspended = false
            refreshPush()
        } else {
            idle = scope.launch {
                delay(60_000)
                suspended = true
                close()
            }
        }
    }

    fun connect(id: String): Boolean {
        if (suspended) return false
        val account = hubs.accounts().firstOrNull { it.hubId == hubs.activeHubId.value } ?: return false
        if (account.hubId in forgetting) return false
        if (active?.id == id) return active?.account?.token == account.token
        close()
        val wire = PageWire(id, account)
        active = wire
        wire.job = scope.launch(start = CoroutineStart.LAZY) {
            var code = 1006
            try {
                lock(account.hubId).withLock {
                    val dialer = hubs.shellDialer(account)
                    if (directAllowed(account)) code = readPage(wire, dialer, null)
                    if (wire.welcome == null && !HubDialer.rejected(code)) {
                        hubs.shellRelay(account.hubId)?.let { code = readPage(wire, dialer, it) }
                    }
                }
            } catch (error: CancellationException) {
                throw error
            } catch (_: Exception) {
                code = 1006
            } finally {
                if (active === wire) {
                    finish(wire, code)
                    if (code == CloseCode.REVOKED) revoked(account.hubId)
                }
            }
        }
        wire.job.start()
        return true
    }

    fun send(id: String, frame: ByteArray) {
        val wire = active?.takeIf { it.id == id } ?: return
        val bytes = frame.toByteString()
        val env = decode(bytes) ?: return
        if (NativeReplies.reserved(env.id) || NativeReplies.reserved(env.reply_to) || env.usesNativeTunnelId()) return
        if (wire.hello == null) {
            val hello = env.client_hello ?: return
            if (hello.device_id != wire.account.deviceId || env.id == 0L ||
                hello.platform != "android" || bytes.size > 16 * 1024) return
            wire.hello = bytes
            wire.helloId = env.id
        } else if (wire.welcome == null || env.client_hello != null) {
            return
        }
        val peer = wire.peer
        if (peer != null && !peer.send(bytes)) finish(wire, 1006)
    }

    fun disconnect(id: String) {
        active?.takeIf { it.id == id }?.let { finish(it, 1000) }
    }

    fun close() {
        active?.let { finish(it, 1001) }
    }

    fun requireOwner(account: HubAccount) {
        val welcome = active?.takeIf { it.account.token == account.token && it.account.hubId == account.hubId }?.welcome
        if (account.hubId in forgetting || !ownerSpace(account.role, welcome?.role)) {
            throw BridgeFailure("forbidden", "只有主人设备能使用这个功能")
        }
    }

    fun ports(space: ShellHttp.Space, target: PortTarget): ShellPorts {
        val account = space.account
        if (space.retired || hubs.activeHubId.value != account.hubId) {
            throw BridgeFailure("no_space", "空间已切换")
        }
        requireOwner(account)
        val ports = active?.takeIf { it.account.token == account.token && it.account.hubId == account.hubId }?.ports
            ?: throw NativeReplies.disconnected()
        val env = hubs.hubs.value.firstOrNull { it.account.hubId == account.hubId }
            ?.fleet?.envs?.get("${target.machine}/${target.env}")
        if (env == null) throw HubError("env_offline", "电脑不在线")
        if (!env.tunnelCapable()) throw HubError("unsupported", "这个环境不支持端口转发")
        return ports
    }

    fun refreshPush() {
        val wire = active?.takeIf { it.welcome != null && it.account.hubId !in forgetting } ?: return
        wire.push?.cancel()
        wire.push = scope.launch {
            val registration = hubs.push.registration(summary = true) ?: return@launch
            if (active !== wire) return@launch
            val success = try {
                native.withLink(wire.account.hubId) { it.call(registration) }
                true
            } catch (error: HubError) {
                if (registration.register_push != null) hubs.push.report("登记失败：${error.message}")
                false
            }
            if (active === wire) {
                if (success) hubs.shellPush(wire.account.hubId, registration.register_push?.prefs?.summary == true)
                if (success && registration.register_push != null) hubs.push.report("已登记，Firelink 会推送到这台手机")
            }
        }
    }

    fun forget(hub: String, value: Boolean) {
        if (value) {
            forgetting += hub
            active?.takeIf { it.account.hubId == hub }?.let {
                it.push?.cancel()
                it.ports?.close()
                it.ports = null
            }
        } else {
            forgetting -= hub
        }
    }

    private fun welcomed(hub: String): NativeCall? =
        active?.takeIf { it.account.hubId == hub && it.welcome != null }?.peer

    private fun directAllowed(account: HubAccount) = !LocalNetwork.missing(context, account.url, account.pin)

    private fun finish(wire: PageWire, code: Int) {
        if (active !== wire) return
        active = null
        http = null
        wire.ports?.close()
        wire.peer?.close()
        wire.push?.cancel()
        wire.job.cancel()
        hubs.shellDisconnected(wire.account.hubId)
        event(wire, "close", "code" to code)
    }

    private suspend fun readPage(wire: PageWire, dialer: HubDialer, via: RelayRoute?): Int {
        val peer = WirePeer(dialer, via) { hubs.interaction(wire.account.hubId, it) }
        wire.peer = peer
        try {
            return peer.read(onOpen = {
                if (!wire.opened) {
                    wire.opened = true
                    event(wire, "open")
                }
                wire.hello?.let { if (!peer.send(it)) peer.close() }
            }, onTunnel = { wire.ports?.receive(it) }) { frame, env ->
                if (wire.welcome == null) {
                    val welcome = env?.welcome
                    if (welcome != null) {
                        if (env.reply_to != wire.helloId || !validWelcome(wire.account, welcome)) {
                            peer.reject(CloseCode.AUTH)
                            return@read
                        }
                        wire.welcome = welcome
                        if (ownerSpace(wire.account.role, welcome.role)) {
                            wire.ports = ShellPorts(scope, peer, peer::event)
                        }
                        http = wire.account to peer.http
                        hubs.shellWelcome(wire.account.hubId, welcome, via)
                        if (!foreground) peer.background()
                        refreshPush()
                    }
                }
                if (wire.welcome != null && env != null) hubs.shellEvent(wire.account.hubId, env)
                val b64 = parseLargeFrame(frame) { Base64.getEncoder().encodeToString(it.toByteArray()) }
                event(wire, "message", "b64" to b64)
            }
        } finally {
            peer.close()
            wire.peer = null
        }
    }

    private suspend fun <T> withTemporary(account: HubAccount, block: suspend (NativeCall) -> T): T {
        val dialer = hubs.shellDialer(account)
        if (directAllowed(account)) {
            val direct = tryShort(account, dialer, null, block)
            if (direct != null) return direct.value
        }
        val relay = hubs.shellRelay(account.hubId) ?: throw NativeReplies.disconnected()
        return tryShort(account, dialer, relay, block)?.value ?: throw NativeReplies.disconnected()
    }

    private data class Completed<T>(val value: T)

    private suspend fun <T> tryShort(
        account: HubAccount,
        dialer: HubDialer,
        via: RelayRoute?,
        block: suspend (NativeCall) -> T,
    ): Completed<T>? = coroutineScope {
        val fleet = MutableStateFlow<Fleet?>(null)
        lateinit var peer: WirePeer
        peer = WirePeer(dialer, via) { id ->
            peer.call(Envelope(subscribe = Subscribe(topic = "fleet")), 3_000)
            fleet.first { it != null }?.interactions?.get(id)
        }
        val opened = CompletableDeferred<Boolean>()
        var welcomed = false
        val closed = launch {
            peer.read(onOpen = { opened.complete(true) }) { _, env ->
                val update = env?.fleet_update
                if (welcomed && update != null) fleet.value = (fleet.value ?: Fleet()).apply(update)
            }
            opened.complete(false)
        }
        try {
            if (withTimeoutOrNull(3_000) { opened.await() } != true) return@coroutineScope null
            val welcome = try {
                peer.call(Envelope(client_hello = ClientHello(
                    protocol_version = HubProtocol.PROTOCOL_VERSION, app_version = BuildConfig.VERSION_NAME,
                    platform = "android", device_id = account.deviceId, capabilities = HubProtocol.CLIENT_CAPABILITIES,
                )), 3_000).welcome
            } catch (_: HubError) {
                if (HubDialer.rejected(peer.code)) throw NativeReplies.disconnected()
                return@coroutineScope null
            } ?: return@coroutineScope null
            if (!validWelcome(account, welcome)) throw NativeReplies.disconnected()
            welcomed = true
            // A transient connection should never suppress the device's pushes.
            peer.background()
            Completed(block(peer))
        } finally {
            peer.close()
            closed.cancelAndJoin()
        }
    }

    private fun event(wire: PageWire, type: String, vararg fields: Pair<String, Any>) {
        emit("wire", mapOf("id" to wire.id, "type" to type, *fields))
    }

    private fun validWelcome(account: HubAccount, welcome: Welcome) =
        welcome.hub_id == account.hubId && welcome.device_id == account.deviceId
}

private fun decode(bytes: ByteString) = runCatching { Envelope.ADAPTER.decode(bytes) }.getOrNull()

private suspend fun <T> parseLargeFrame(frame: ByteString, parse: (ByteString) -> T): T =
    if (frame.size < 64 * 1024) parse(frame) else withContext(Dispatchers.Default) { parse(frame) }

private class WirePeer(
    dialer: HubDialer,
    via: RelayRoute?,
    private val card: suspend (String) -> Interaction?,
) : WebSocketListener(), NativeCall {
    private sealed interface Packet {
        data object Open : Packet
        data class Binary(val bytes: ByteString) : Packet
    }

    private val packets = Channel<Packet>(64)
    private val queued = AtomicLong()
    private val closeCode = AtomicInteger(1006)
    val code: Int get() = closeCode.get()
    private var rejected = false
    private val replies = NativeReplies()
    val http = dialer.client(via)
    private val socket = dialer.open(http, this)

    override fun onOpen(webSocket: WebSocket, response: Response) {
        if (packets.trySend(Packet.Open).isFailure) webSocket.cancel()
    }

    override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
        if (bytes.size > ShellPolicy.MAX_FRAME || queued.addAndGet(bytes.size.toLong()) > 2L * ShellPolicy.MAX_FRAME ||
            packets.trySend(Packet.Binary(bytes)).isFailure) webSocket.cancel()
    }

    override fun onMessage(webSocket: WebSocket, text: String) {
        webSocket.cancel()
    }

    override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
        closeCode.set(code)
        webSocket.close(1000, null)
        packets.close()
    }

    override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
        packets.close()
    }

    fun send(bytes: ByteString): Boolean = socket.send(bytes)

    fun event(frame: Envelope): Boolean =
        send(Envelope.ADAPTER.encode(frame.copy(v = HubProtocol.PROTOCOL_VERSION)).toByteString()).also { if (!it) socket.cancel() }

    override suspend fun call(body: Envelope, timeout: Long): Envelope =
        replies.call(body, timeout) { send(Envelope.ADAPTER.encode(it).toByteString()) }

    override suspend fun interaction(id: String): Interaction? = card(id)

    fun background() {
        send(Envelope.ADAPTER.encode(Envelope(v = HubProtocol.PROTOCOL_VERSION,
            client_state = ClientState(foreground = false))).toByteString())
    }

    suspend fun read(onOpen: () -> Unit, onTunnel: (Envelope) -> Unit = {}, onFrame: suspend (ByteString, Envelope?) -> Unit): Int {
        try {
            for (packet in packets) {
                when (packet) {
                    Packet.Open -> onOpen()
                    is Packet.Binary -> {
                        queued.addAndGet(-packet.bytes.size.toLong())
                        val env = parseLargeFrame(packet.bytes, ::decode)
                        if (env == null || !replies.receive(env, onTunnel)) onFrame(packet.bytes, env)
                        if (rejected) break
                    }
                }
            }
            return closeCode.get()
        } finally {
            replies.close()
        }
    }

    fun reject(code: Int) {
        closeCode.set(code)
        rejected = true
    }

    fun close() {
        socket.cancel()
        packets.cancel()
        replies.close()
    }
}

internal fun ownerSpace(accountRole: String, wireRole: DeviceRole?) =
    accountRole == "owner" && (wireRole == null || wireRole == DeviceRole.DEVICE_ROLE_OWNER)

internal fun Env.tunnelCapable() = host_kind.isEmpty() || host_kind == "herdr" || "tunnel" in caps
