package app.bonfire.shell

import app.bonfire.BonfireApp
import app.bonfire.BuildConfig
import app.bonfire.live.LiveNotification
import app.bonfire.live.Summaries
import app.bonfire.net.CertPin
import app.bonfire.net.HubError
import app.bonfire.net.KindleLink
import app.bonfire.net.Pairing
import app.bonfire.net.PairingError
import app.bonfire.push.CardAnswer
import app.bonfire.update.UpdateState
import app.bonfire.update.release
import bonfire.v1.Envelope
import bonfire.v1.ResolveInteraction
import bonfire.v1.TurnDonePush
import bonfire.v1.UnregisterPush
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import java.io.File
import java.io.IOException
import java.security.MessageDigest
import java.util.UUID

internal class ShellController(private val app: BonfireApp) {
    private val hubs = app.hubs
    private val push = app.push
    private val updater = app.updater
    private val changes = Mutex()
    private val summaries = Summaries.flow(app)
    private val wires = ShellWires(app, app.scope, hubs, ::emit) { hub ->
        app.scope.launch { changes.withLock { remove(hub) } }
    }
    val http = ShellHttp(wires::httpFor)
    private val uploads = ShellUploads(app.scope, http)
    private var page: BridgeDispatcher? = null
    private var lastState: Map<String, Any?>? = null
    private val activities = ActivityForeground(::setForeground)
    val foreground get() = activities.foreground

    init {
        hubs.refreshShellPush = wires::refreshPush
        hubs.shellHttp = wires::httpFor
        http.activate(currentAccount())
        app.scope.launch { hubs.hubs.collect { publish() } }
        app.scope.launch { summaries.collect { publish() } }
        app.scope.launch { updater.state.collect { publish() } }
    }

    fun attach(bridge: BridgeDispatcher) {
        page = bridge
        lastState = null
        publish()
    }

    fun detach(bridge: BridgeDispatcher) {
        if (page !== bridge) return
        page = null
        resetTransfers()
    }

    fun setActivityStarted(activity: Any, started: Boolean) = activities.setStarted(activity, started)

    private fun setForeground(value: Boolean) {
        wires.setForeground(value)
        if (value) updater.onForeground()
        publish()
    }

    fun connect(id: String) = wires.connect(id)
    fun send(id: String, bytes: ByteArray) = wires.send(id, bytes)
    fun disconnect(id: String) = wires.disconnect(id)
    fun uploadStart(args: BridgeArgs) = uploads.start(args)
    suspend fun uploadChunk(id: String, bytes: ByteArray) = uploads.chunk(id, bytes)
    suspend fun uploadEnd(id: String) = uploads.end(id)
    fun uploadAbort(id: String) = uploads.abort(id)
    fun ports(space: ShellHttp.Space, target: PortTarget) = wires.ports(space, target)
    fun requireOwner(space: ShellHttp.Space) = wires.requireOwner(space.account)

    suspend fun portTitle(target: PortTarget): String? {
        val space = http.current ?: return null
        return try {
            ports(space, target).title(target)
        } catch (_: HubError) {
            null
        }
    }

    suspend fun persona(args: BridgeArgs): Map<String, Any> {
        val space = http.current ?: throw BridgeFailure("no_space", "还没有连接 Firelink")
        requireOwner(space)
        val family = args.text("family", 40)
        val method = args.text("method", 6)
        val bytes = if (method == "PUT") args.bytes("b64", ShellPolicy.MAX_PERSONA) else ByteArray(0)
        val type = if (method == "PUT") ShellPolicy.personaImageType(args.text("type", 256)) else null
        val result = try {
            withContext(Dispatchers.IO) { http.persona(space, family, method, bytes, type) }
        } catch (_: IOException) {
            if (space.retired) throw BridgeFailure("no_space", "空间已切换")
            throw BridgeFailure("request_failed", "未确认人设图修改结果，请刷新后查看")
        }
        if (space.retired) throw BridgeFailure("no_space", "空间已切换")
        return result
    }

    fun emit(event: String, value: Any?) {
        page?.emit(event, value)
    }

    suspend fun route(target: ShellRoute) {
        changes.withLock {
            target.pairedKindleHub(hubs.accounts())?.let { hub ->
                select(hub)
                return
            }
            if (target.hub != null && !select(target.hub)) return
            emit("route", target.value)
        }
    }

    suspend fun switchSpace(hub: String) {
        changes.withLock {
            if (!select(hub)) throw BridgeFailure("no_space", "这个 Firelink 已经移除了")
        }
    }

    private fun select(hub: String): Boolean {
        if (!hubs.paired(hub)) return false
        if (hubs.activeHubId.value != hub) {
            hubs.selectHub(hub)
            resetTransfers()
            publish()
        }
        return true
    }

    suspend fun pair(args: BridgeArgs, permission: suspend (KindleLink) -> Boolean): Map<String, Any> {
        val target = if (args.has("link")) {
            Pairing.parse(args.text("link", 8192))
        } else {
            Pairing.normalizeUrl(args.text("address"))?.let {
                KindleLink(it, args.text("code", 256).trim(), args.text("pin", 71, empty = true).trim().lowercase())
            }
        }?.takeIf { link ->
            val url = ShellPolicy.uri(link.hubUrl)
            url != null && url.rawUserInfo == null && url.rawQuery == null && url.rawFragment == null &&
                link.hubUrl.toByteArray().size <= 2048 && link.code.length in 1..256 &&
                (link.pin.isEmpty() || CertPin.valid(link.pin))
        } ?: throw BridgeFailure("invalid", "配对链接或地址无效")
        if (!permission(target)) throw BridgeFailure("permission", "请允许 Bonfire 访问本地网络")
        val direct = hubs.httpFor(target.pin).newBuilder().followRedirects(false).followSslRedirects(false).build()
        val account = try {
            Pairing.redeem(direct, target)
        } catch (error: PairingError) {
            throw BridgeFailure("pair_failed", error.message.orEmpty())
        }
        if (account.role !in setOf("owner", "limited") || account.deviceId.isBlank() || account.token.isBlank() ||
            !validHubId.matches(account.hubId) || account.hubId == "." || account.hubId == "..") {
            throw BridgeFailure("pair_failed", "请使用有效的设备配对码")
        }
        return changes.withLock {
            hubs.saveShellAccount(account)
            resetTransfers()
            publish()
            mapOf("space" to account.bridgeSpace())
        }
    }

    suspend fun forget() {
        changes.withLock {
            val hub = currentAccount()?.hubId ?: return
            uploads.abortAll()
            wires.forget(hub, true)
            try {
                withTimeoutOrNull(8_000) {
                    try {
                        wires.native.withLink(hub) { it.call(Envelope(unregister_push = UnregisterPush()), 4_000) }
                    } catch (_: HubError) {
                        // Forgetting also works after the server has gone away.
                    }
                }
                remove(hub)
            } finally {
                wires.forget(hub, false)
            }
        }
    }

    private suspend fun remove(hub: String) {
        val current = hubs.activeHubId.value == hub
        if (current) {
            uploads.abortAll()
            wires.close()
            http.activate(null)
        }
        try {
            hubs.remove(hub)
        } finally {
            if (current) http.activate(currentAccount())
        }
        withContext(Dispatchers.IO) { fileCache(hub).deleteRecursively() }
        publish()
    }

    private fun resetTransfers() {
        uploads.abortAll()
        wires.close()
        http.activate(currentAccount())
    }

    fun fileCache(hub: String): File {
        val dir = MessageDigest.getInstance("SHA-256").digest(hub.toByteArray()).joinToString("") { "%02x".format(it) }
        return File(app.cacheDir, "blobs/web/$dir")
    }

    suspend fun answer(action: CardAnswer): String {
        if (!hubs.paired(action.hub)) return "这个 Firelink 已经移除了"
        return try {
            wires.native.withLink(action.hub) { link ->
                val card = if (action.kind == "question") {
                    withTimeoutOrNull(2_000) { link.interaction(action.ix) } ?: return@withLink "这个提问已经不在了"
                } else null
                val resolution = action.resolution(card) ?: return@withLink "请在 App 里回答"
                link.call(Envelope(resolve_interaction = ResolveInteraction(
                    interaction_id = action.ix, resolution = resolution, request_id = UUID.randomUUID().toString(),
                )), 2_000)
                ""
            }
        } catch (error: HubError) {
            when (error.code) {
                "already_resolved" -> "这张卡片已有人回答"
                "expired" -> "这个提问已经过期了"
                "prompt_changed" -> "电脑上的提问变了，看新的那个再答"
                else -> if (error.inFlight) "未确认回答结果，请打开 App 查看" else "没交上去：${error.message}"
            }
        } catch (error: CancellationException) {
            throw error
        } catch (_: Exception) {
            "无法连接 Firelink"
        }
    }

    fun settings() = mapOf(
        "turnDone" to push.turnDone.name, "muteNeedsYou" to push.muteNeedsYou,
        "pushAtComputer" to push.atComputer, "liveNotification" to LiveNotification.enabled(app),
        "pushStatus" to push.status.value, "notificationsAllowed" to push.allowed, "pushAvailable" to push.available,
        "version" to mapOf("name" to BuildConfig.VERSION_NAME, "build" to BuildConfig.VERSION_CODE, "commit" to BuildConfig.COMMIT),
    )

    fun setSetting(args: BridgeArgs): Map<String, Any> {
        when (args.text("key", 32)) {
            "turnDone" -> push.turnDone = TurnDonePush.valueOf(args.text("value", 40))
            "muteNeedsYou" -> push.muteNeedsYou = args.flag("value")
            "pushAtComputer" -> push.atComputer = args.flag("value")
            "liveNotification" -> LiveNotification.setEnabled(app, args.flag("value"))
        }
        wires.refreshPush()
        return settings()
    }

    suspend fun checkUpdate(): Map<String, Any?> {
        updater.check(force = true)
        updater.checking.first { !it }
        return update()
    }

    fun update(): Map<String, Any?> {
        val state = updater.state.value
        val kind = when (state) {
            UpdateState.Current -> "none"
            is UpdateState.Available -> "available"
            is UpdateState.Downloading -> "downloading"
            is UpdateState.NeedsPermission, is UpdateState.Installing -> "ready"
            is UpdateState.Failed -> "failed"
        }
        return buildMap {
            put("state", kind)
            state.release?.let { put("build", it.build) }
            when (state) {
                is UpdateState.Downloading -> put("progress", (state.done.toDouble() / state.release.size.coerceAtLeast(1)).coerceIn(0.0, 1.0))
                is UpdateState.NeedsPermission -> put("message", "请允许 Bonfire 安装更新")
                is UpdateState.Installing -> put("message", "请在系统界面确认安装")
                is UpdateState.Failed -> put("message", state.message)
                UpdateState.Current -> updater.note.value.takeIf { it.isNotEmpty() }?.let { put("message", it) }
                else -> Unit
            }
        }
    }

    fun state(): Map<String, Any?> {
        val accounts = hubs.accounts()
        return mapOf(
            "spaces" to accounts.map { it.bridgeSpace() },
            "current" to accounts.firstOrNull { it.hubId == hubs.activeHubId.value }?.bridgeSpace(),
            "attention" to accounts.filter { (summaries.value[it.hubId]?.needsYou ?: 0) > 0 }.map { it.hubId },
            "foreground" to foreground, "update" to update(), "bridgeVersion" to 1,
            "features" to features,
        )
    }

    private fun publish() {
        val state = state()
        if (state == lastState) return
        lastState = state
        emit("state", state)
    }

    private fun currentAccount() = hubs.accounts().firstOrNull { it.hubId == hubs.activeHubId.value }

    private companion object {
        val validHubId = Regex("[A-Za-z0-9_.:-]{1,200}")
        val features = listOf("ports", "htmlPage", "persona")
    }
}
