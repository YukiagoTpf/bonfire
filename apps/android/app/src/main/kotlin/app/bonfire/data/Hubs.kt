package app.bonfire.data

import android.content.Context
import app.bonfire.BuildConfig
import app.bonfire.net.CertPin
import app.bonfire.net.CloseCode
import app.bonfire.net.HubError
import app.bonfire.net.HubDialer
import app.bonfire.net.HubLink
import app.bonfire.net.KindleLink
import app.bonfire.net.LinkStatus
import app.bonfire.net.Pairing
import app.bonfire.net.RelayClient
import app.bonfire.live.Live
import app.bonfire.live.Summaries
import app.bonfire.push.Notifier
import app.bonfire.push.Push
import bonfire.v1.AnswerPairRequest
import bonfire.v1.ArchiveSession
import bonfire.v1.CreateInvite
import bonfire.v1.GetPairRequest
import bonfire.v1.Invite
import bonfire.v1.InviteKind
import bonfire.v1.MoveCard
import bonfire.v1.AskKeeper
import bonfire.v1.AttentionRules
import bonfire.v1.GetAttentionRules
import bonfire.v1.PairRequest
import bonfire.v1.SessionRole
import bonfire.v1.SetSessionMuted
import bonfire.v1.StopTeam
import bonfire.v1.TakeOver
import bonfire.v1.ClientState
import bonfire.v1.EndSession
import bonfire.v1.MarkSeen
import bonfire.v1.Envelope
import bonfire.v1.FleetUpdate
import bonfire.v1.FireKeeperSwapPhase
import bonfire.v1.FireKeeperSwapStatus
import bonfire.v1.HubUpdate
import bonfire.v1.Interaction
import bonfire.v1.ResolveInteraction
import bonfire.v1.Resolution
import bonfire.v1.SaveDraft
import bonfire.v1.SessionRef
import bonfire.v1.SessionSummary
import bonfire.v1.SetSessionEmoji
import bonfire.v1.SetSessionTitle
import bonfire.v1.Subscribe
import bonfire.v1.UnregisterPush
import bonfire.v1.UpdateMachine
import bonfire.v1.UpdateStarted
import bonfire.v1.Welcome
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.mapNotNull
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeout
import okhttp3.OkHttpClient
import java.io.File
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

/**
 * What the app shows about one hub; heardAt is when it was last in reach (ms, 0 if never); firelinkUpdate a
 * newer firelink the hub told this owner device of (docs/protocol.md §3.6), not kept across launches.
 */
data class HubState(
    val account: HubAccount,
    val status: LinkStatus,
    val fleet: Fleet,
    val heardAt: Long = 0,
    val firelinkUpdate: HubUpdate? = null,
    val transport: SpaceTransport = SpaceTransport.Direct,
    val fireKeeperSwap: FireKeeperSwapStatus? = null,
    val pairRequests: List<PairRequest> = emptyList(),
) {
    /**
     * Out of reach for over 5 s, or turned away: the fleet is the cache, its states may be long gone
     * (docs/protocol.md §3.2, docs/ui-polish.md §4, F16).
     */
    fun stale(now: Long) = when (val st = status) {
        is LinkStatus.Offline -> now - st.since > 5_000
        is LinkStatus.Rejected -> true
        else -> false
    }
}

/**
 * Whether this copy of a machine is the one to show. A hub can chain another
 * (docs/architecture.md §11.2); paired with both, the app gets that hub's
 * machines twice. Straight from their own hub while it is in reach, else
 * through the hub that chains it.
 */
fun List<HubState>.shows(h: HubState, machineId: String?, now: Long): Boolean {
    val m = h.fleet.machines[machineId] ?: return true
    if (m.hub_id.isNotEmpty()) return none { it.account.hubId == m.hub_id && !it.stale(now) }
    val id = h.account.hubId
    return !h.stale(now) || none { o -> o.account.hubId != id && !o.stale(now) && o.fleet.machines["$id:$machineId"] != null }
}

/**
 * The paired hubs: their connections and fleets. In the foreground all hubs
 * are connected at once; one that cannot be reached shows its cached fleet
 * (docs/architecture.md §11).
 */
class Hubs(context: Context, private val scope: CoroutineScope, val push: Push, private val shell: Boolean = false) {
    private val context = context.applicationContext
    private val accounts = AccountStore(context)
    private val cacheDir = File(context.filesDir, "fleet").apply { mkdirs() }

    val http: OkHttpClient = OkHttpClient.Builder()
        .pingInterval(20, TimeUnit.SECONDS)
        .connectTimeout(15, TimeUnit.SECONDS)
        .build()

    private val pinned = mutableMapOf<String, OkHttpClient>()

    /** The client for a hub: for a self-signed one, trusting only its pinned certificate. */
    @Synchronized
    fun httpFor(pin: String): OkHttpClient = if (pin.isEmpty()) http else pinned.getOrPut(pin) { CertPin.client(http, pin) }

    private class Open(
        val account: StateFlow<HubAccount>,
        val link: HubLink,
        val fleet: MutableStateFlow<Fleet>,
        val pairRequests: MutableStateFlow<List<PairRequest>>,
        val jobs: List<Job>,
    )

    private val open = linkedMapOf<String, Open>()
    private val _hubs = MutableStateFlow<List<HubState>>(emptyList())
    val hubs: StateFlow<List<HubState>> = _hubs
    private val states = linkedMapOf<String, HubState>()
    private val activeSpace = ActiveSpace(PrefsActiveHubStore(context))
    private val _activeHubId = MutableStateFlow(activeSpace.current)
    val activeHubId: StateFlow<String?> = _activeHubId
    /** For the push service, which runs on its own thread. */
    @Volatile private var pairedIds = emptySet<String>()
    @Volatile private var foreground = false
    private val drafts = Drafts(context)
    /** Drafts edited here and waiting to go to the hub, by "hub|session". */
    private val draftSaves = mutableMapOf<String, Job>()
    /**
     * Hubs that send this phone summary pushes (docs/protocol.md §13.4):
     * their summary outside the app stays good while disconnected.
     */
    private val summaryHubs: MutableSet<String> = ConcurrentHashMap.newKeySet()
    private val shellCache = mutableMapOf<String, Job>()
    private val shellPairRequestsKnown = mutableSetOf<String>()
    private val cacheLock = Any()
    internal var refreshShellPush: (() -> Unit)? = null
    internal var shellHttp: ((HubAccount) -> OkHttpClient)? = null

    init {
        // Connected when the app comes to the foreground, not when a push
        // starts the process.
        accounts.load().forEach { if (shell) loadShell(it) else start(it, connect = false) }
        _activeHubId.value = activeSpace.reconcile(_hubs.value)
    }

    fun paired(hubId: String) = hubId in pairedIds

    fun selectHub(hubId: String) {
        activeSpace.select(hubId)
        _activeHubId.value = activeSpace.current
    }

    internal fun connectionHttp(account: HubAccount): OkHttpClient =
        shellHttp?.invoke(account) ?: link(account.hubId)?.http ?: httpFor(account.pin)

    internal fun shellDialer(account: HubAccount): HubDialer {
        val direct = httpFor(account.pin).newBuilder().followRedirects(false).followSslRedirects(false).build()
        return HubDialer(account.url, account.token, direct) { RelayClient.build(direct, http.hostnameVerifier, it) }
    }

    internal fun shellRelay(hubId: String): RelayRoute? =
        Spaces.relayRoute(hubId, _hubs.value, requireOnline = false)

    private fun loadShell(account: HubAccount) {
        states[account.hubId] = HubState(account, LinkStatus.Offline(System.currentTimeMillis(), "stopped"),
            loadCache(account.hubId), File(cacheDir, "${account.hubId}.pb").lastModified())
        pairedIds = states.keys.toSet()
        publish()
    }

    internal fun saveShellAccount(account: HubAccount) {
        accounts.save(accounts().filter { it.hubId != account.hubId } + account)
        loadShell(account)
        selectHub(account.hubId)
    }

    internal fun shellWelcome(hub: String, welcome: Welcome, via: RelayRoute?) {
        val previous = states[hub] ?: return
        val account = previous.account
        val renamed = if (welcome.hub_name.isBlank()) account else account.copy(hubName = welcome.hub_name)
        if (account != renamed) {
            runCatching { accounts.save(accounts().map { if (it.hubId == hub) renamed else it }) }
        }
        // The page starts its fleet subscription at zero. The old fleet is only a cache.
        states[hub] = previous.copy(account = renamed, status = LinkStatus.Online(welcome), fleet = Fleet(),
            transport = via?.let { SpaceTransport.Relay(it.viaHubId, it.viaHubName) } ?: SpaceTransport.Direct)
        publish()
    }

    internal fun shellDisconnected(hub: String) {
        val previous = states[hub] ?: return
        val now = System.currentTimeMillis()
        states[hub] = previous.copy(status = LinkStatus.Offline(now, "stopped"), heardAt = now, pairRequests = emptyList())
        shellPairRequestsKnown -= hub
        if (previous.status is LinkStatus.Online && hub !in summaryHubs && Summaries.flow(context).value[hub]?.pushes != true) {
            Live.forget(context, hub)
        }
        publish()
    }

    internal fun shellEvent(hub: String, event: Envelope) {
        val previous = states[hub] ?: return
        val update = event.fleet_update
        val pairs = event.pair_requests_update
        if (update == null && pairs == null) return
        val fleet = if (update == null) previous.fleet else previous.fleet.apply(update)
        val requests = if (pairs == null) previous.pairRequests
            else applyPairRequestsUpdate(previous.pairRequests, pairs, previous.account.role == "owner")
        if (pairs != null) shellPairRequestsKnown += hub
        states[hub] = previous.copy(fleet = fleet, pairRequests = requests)
        if (update != null || fleet.rev > 0) Notifier.sync(context, hub, fleet, requests, hub in shellPairRequestsKnown)
        if (update != null) {
            Live.fromFleet(context, hub, fleet, hub in summaryHubs)
            shellCache.remove(hub)?.cancel()
            shellCache[hub] = scope.launch(Dispatchers.IO) {
                delay(2_000)
                synchronized(cacheLock) {
                    if (paired(hub)) runCatching { saveCache(hub, fleet) }
                }
            }
        }
        publish()
    }

    internal fun shellPush(hub: String, enabled: Boolean) {
        val state = states[hub] ?: return
        val capabilities = (state.status as? LinkStatus.Online)?.welcome?.capabilities.orEmpty()
        if (enabled && SUMMARY_PUSH in capabilities) summaryHubs += hub else summaryHubs -= hub
        if (state.fleet.rev > 0) Live.fromFleet(context, hub, state.fleet, hub in summaryHubs)
    }

    private fun publish() {
        _hubs.value = states.values.toList()
    }

    private fun wakeNewRelays(viaHubId: String, targetIds: Set<String>) {
        if (targetIds.isEmpty()) return
        for (targetId in targetIds) {
            if (targetId == viaHubId) continue
            val target = open[targetId] ?: continue
            val st = target.link.status.value
            if (st !is LinkStatus.Online && st !is LinkStatus.Rejected) {
                target.link.kick()
            }
        }
    }

    private fun start(a: HubAccount, connect: Boolean = true) {
        // The name follows the hub's own (rename).
        val account = MutableStateFlow(a)
        val fleet = MutableStateFlow(loadCache(a.hubId))
        // In reach when the cache was last written; then whenever a connection ends.
        val heard = MutableStateFlow(File(cacheDir, "${a.hubId}.pb").lastModified())
        // A newer firelink: from each hello, then from the hub's events (docs/protocol.md §3.6).
        val firelink = MutableStateFlow<HubUpdate?>(null)
        val fireKeeperSwap = MutableStateFlow<FireKeeperSwapStatus?>(null)
        val pairRequests = MutableStateFlow<List<PairRequest>>(emptyList())
        val pairRequestsKnown = AtomicBoolean(false)
        // The cache may hold drafts no update will bring again.
        mergeDrafts(a.hubId, fleet.value.sessions.values, send = false)
        val link = HubLink(
            url = a.url,
            token = a.token,
            deviceId = a.deviceId,
            appVersion = BuildConfig.VERSION_NAME,
            client = httpFor(a.pin),
            scope = scope,
            relayRoute = { Spaces.relayRoute(a.hubId, _hubs.value) },
            relayClient = { route -> RelayClient.build(httpFor(a.pin), http.hostnameVerifier, route) },
        ) { l ->
            // A new connection counts as in the foreground (docs/protocol.md §13.1).
            if (!foreground) l.notify(Envelope(client_state = ClientState(foreground = false)))
            scope.launch { registerPush(l, a.hubId) }
            l.call(Envelope(subscribe = Subscribe(topic = "fleet", since = fleet.value.rev)))
            if (canRequestFireKeeperSwap(a.role, l.status.value)) {
                l.call(Envelope(subscribe = Subscribe(topic = FIRE_KEEPER_SWAP_CAP)))
            } else {
                fireKeeperSwap.value = null
            }
            // What was edited here while away.
            scope.launch { mergeDrafts(a.hubId, drafts.sessions(a.hubId).mapNotNull { fleet.value.sessions[it] }) }
        }
        val jobs = mutableListOf<Job>()
        // Collect before connecting: events are not replayed.
        jobs += scope.launch(start = CoroutineStart.UNDISPATCHED) {
            var save: Job? = null
            link.events.collect { ev ->
                ev.hub_update?.let { firelink.value = it.offered() }
                ev.fire_keeper_swap_status?.let {
                    if (canRequestFireKeeperSwap(account.value.role, link.status.value)) {
                        fireKeeperSwap.value = it.takeUnless { status -> status.phase == FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_UNSPECIFIED }
                    }
                }
                ev.pair_requests_update?.let { u ->
                    val next = applyPairRequestsUpdate(pairRequests.value, u, account.value.role == "owner")
                    pairRequests.value = next
                    pairRequestsKnown.set(true)
                    Notifier.sync(context, a.hubId, fleet.value, next, pairRequestsKnown = true)
                }
                val u = ev.fleet_update ?: return@collect
                val prevRelayTargets = fleet.value.spaces.values.filter { it.relay }.map { it.hub_id }.toSet()
                // First, so a page showing a session sees its new draft.
                mergeDrafts(a.hubId, u.sessions)
                fleet.value = fleet.value.apply(u)
                val nextRelayTargets = fleet.value.spaces.values.filter { it.relay }.map { it.hub_id }.toSet()
                if (link.status.value is LinkStatus.Online) {
                    wakeNewRelays(a.hubId, nextRelayTargets - prevRelayTargets)
                }
                Notifier.sync(context, a.hubId, fleet.value, pairRequests.value, pairRequestsKnown.get())
                Live.fromFleet(context, a.hubId, fleet.value, a.hubId in summaryHubs)
                save?.cancel()
                save = scope.launch(Dispatchers.IO) {
                    delay(2_000)
                    saveCache(a.hubId, fleet.value)
                }
            }
        }
        jobs += scope.launch {
            var was = false
            link.status.collect { st ->
                if (st is LinkStatus.Online) {
                    val becameOnline = !was
                    was = true
                    rename(account, st.welcome.hub_name)
                    firelink.value = st.welcome.update.offered()
                    if (account.value.role != "owner" || PAIR_REQUESTS_CAP !in st.welcome.capabilities) {
                        pairRequests.value = emptyList()
                        pairRequestsKnown.set(false)
                    }
                    if (becameOnline) {
                        val targets = fleet.value.spaces.values.filter { it.relay }.map { it.hub_id }.toSet()
                        wakeNewRelays(a.hubId, targets)
                    }
                } else {
                    pairRequestsKnown.set(false)
                    if (st is LinkStatus.Rejected) pairRequests.value = emptyList()
                    if (was) {
                        heard.value = System.currentTimeMillis()
                        was = false
                        // Nothing will keep its summary up now.
                        if (a.hubId !in summaryHubs) Live.forget(context, a.hubId)
                    }
                }
            }
        }
        jobs += scope.launch {
            combine(
                combine(link.status, link.transport, ::Pair),
                fleet,
                heard,
                account,
                combine(firelink, fireKeeperSwap, pairRequests, ::Triple),
            ) { (st, tr), f, h, acc, (up, swap, prs) ->
                HubState(acc, st, f, h, up, tr, swap, prs)
            }.collect { hs ->
                states[a.hubId] = hs
                publish()
                if ((hs.status as? LinkStatus.Rejected)?.code == CloseCode.REVOKED) {
                    // Revoked on the hub: the credentials are useless now.
                    remove(a.hubId)
                }
            }
        }
        open[a.hubId] = Open(account, link, fleet, pairRequests, jobs)
        pairedIds = open.keys.toSet()
        if (connect) link.start()
    }

    /**
     * The hub says its name on every connection (Welcome.hub_name): one
     * renamed there shows so here without pairing again, and is kept.
     */
    private fun rename(account: MutableStateFlow<HubAccount>, name: String) {
        if (name.isBlank() || name == account.value.hubName) return
        account.value = account.value.copy(hubName = name)
        accounts.save(accounts.load().map { if (it.hubId == account.value.hubId) it.copy(hubName = name) else it })
    }

    /** Pairs with a hub; pairing again with the same hub replaces the old login. */
    suspend fun pair(k: KindleLink): HubAccount {
        val a = Pairing.redeem(httpFor(k.pin), k)
        stopHub(a.hubId)
        val all = accounts.load().filter { it.hubId != a.hubId } + a
        accounts.save(all)
        start(a)
        selectHub(a.hubId)
        return a
    }

    fun remove(hubId: String) {
        val order = states.keys.toList()
        // This phone no longer answers for the hub's cards.
        stopHub(hubId, farewell = Envelope(unregister_push = UnregisterPush()))
        accounts.save(accounts.load().filter { it.hubId != hubId })
        drafts.forget(hubId)
        Live.forget(context, hubId)
        states.remove(hubId)
        if (shell) pairedIds = states.keys.toSet()
        summaryHubs -= hubId
        shellPairRequestsKnown -= hubId
        shellCache.remove(hubId)?.cancel()
        synchronized(cacheLock) {
            for (suffix in listOf("pb", "build", "pb.tmp", "build.tmp")) File(cacheDir, "$hubId.$suffix").delete()
        }
        publish()
        _activeHubId.value = activeSpace.onRemove(hubId, order)
    }

    private fun stopHub(hubId: String, farewell: Envelope? = null) {
        open.remove(hubId)?.let { o ->
            pairedIds = open.keys.toSet()
            o.jobs.forEach { it.cancel() }
            scope.launch {
                if (farewell != null) runCatching { withTimeout(5_000) { o.link.call(farewell) } }
                o.link.stop()
            }
        }
    }

    fun link(hubId: String): HubLink? = open[hubId]?.link ?: if (hubId == Demo.HUB && Demo.enabled()) Demo.link(http, scope) else null

    fun draft(hubId: String, key: String): String = drafts.text(hubId, key)

    /**
     * Typed in a session's box: kept here, and sent to the hub a second
     * after the last key so other devices go on with it; at once when it
     * was sent or emptied (docs/architecture.md §8.6).
     */
    fun editDraft(hubId: String, key: String, text: String) {
        if (text == drafts.text(hubId, key)) return
        drafts.save(text, System.currentTimeMillis(), hubId, key)
        val k = "$hubId|$key"
        draftSaves.remove(k)?.cancel()
        draftSaves[k] = scope.launch {
            if (text.isNotEmpty()) delay(1_000)
            draftSaves.remove(k)
            saveDraft(hubId, key)
        }
    }

    private fun saveDraft(hubId: String, key: String) {
        val link = link(hubId) ?: return
        val p = key.split("/", limit = 3)
        val ref = SessionRef(machine_id = p[0], env_id = p.getOrElse(1) { "" }, session_id = p.getOrElse(2) { "" })
        val env = Envelope(save_draft = SaveDraft(session = ref, text = drafts.text(hubId, key), edited_at_ms = drafts.editedAt(hubId, key)))
        scope.launch { runCatching { link.call(env) } }
    }

    /** Takes the drafts edited later on other devices, and with send, sends those edited later here (while offline). */
    private fun mergeDrafts(hubId: String, sessions: Collection<SessionSummary>, send: Boolean = true) {
        for (s in sessions) {
            val key = s.ref.key()
            val at = drafts.editedAt(hubId, key)
            val remoteAt = s.draft?.edited_at_ms ?: 0
            val remote = s.draft?.text.orEmpty()
            if (remoteAt > at) {
                drafts.save(remote, remoteAt, hubId, key)
            } else if (send && at > remoteAt && drafts.text(hubId, key) != remote && "$hubId|$key" !in draftSaves) {
                saveDraft(hubId, key)
            }
        }
    }

    fun accounts(): List<HubAccount> = if (shell) _hubs.value.map { it.account } else open.values.map { it.account.value }

    /** A hub's link, connecting it if need be (a notification's answer). */
    fun connect(hubId: String): HubLink? = link(hubId)?.also { it.start() }

    /** Tries a hub out of reach again now. */
    fun reconnect(hubId: String) {
        link(hubId)?.apply { start(); kick() }
    }

    /** A card, once the hub's fleet has it. */
    suspend fun interaction(hubId: String, id: String): Interaction =
        _hubs.mapNotNull { all -> all.firstOrNull { it.account.hubId == hubId }?.fleet?.interactions?.get(id) }.first()

    /** App to the foreground: reconnect now and say so; to the background: say so. */
    fun setForeground(fg: Boolean) {
        foreground = fg
        for (o in open.values) {
            if (fg) {
                o.link.start()
                o.link.kick()
            }
            o.link.notify(Envelope(client_state = ClientState(foreground = fg)))
        }
        // Notifications may have been turned on or off meanwhile.
        if (fg) refreshPush()
    }

    /** Tells every connected hub about this phone's pushes again. */
    fun refreshPush() {
        if (shell) {
            refreshShellPush?.invoke()
            return
        }
        for (o in open.values) {
            if (o.link.status.value is LinkStatus.Online) scope.launch { registerPush(o.link, o.account.value.hubId) }
        }
    }

    private suspend fun registerPush(l: HubLink, hubId: String) {
        val env = push.registration() ?: return
        val r = runCatching { l.call(env) }
        val caps = (l.status.value as? LinkStatus.Online)?.welcome?.capabilities.orEmpty()
        if (r.isSuccess && env.register_push?.prefs?.summary == true && SUMMARY_PUSH in caps) summaryHubs += hubId else summaryHubs -= hubId
        // The fleet may have come first.
        open[hubId]?.let { Live.fromFleet(context, hubId, it.fleet.value, hubId in summaryHubs) }
        if (env.register_push != null) {
            push.report(r.fold({ "已登记，Firelink 会推送到这台手机" }, { "登记失败：${it.message}" }))
        }
    }

    /** Disconnects everything (long in the background; pushes take over). */
    fun suspendLinks() {
        for (o in open.values) o.link.stop()
    }

    /** Has a machine update bonfire to the hub's newest build now, and says how it went (docs/architecture.md §14.2). */
    /** Asks a machine to update itself; null once it started (its row shows the new build when back), else why not. */
    suspend fun updateMachine(hubId: String, machineId: String): String? {
        val link = link(hubId) ?: return "没更新：没连上 Firelink，连上后再试"
        return try {
            val r = link.call(Envelope(update_machine = UpdateMachine(machine_id = machineId))).update_started ?: UpdateStarted()
            if (r.build > 0) null else "已经是最新的了"
        } catch (e: HubError) {
            when (e.code) {
                "env_offline" -> "没更新：那台电脑离线了，等它上线再试"
                "unsupported" -> "这台电脑不会自己更新，要在电脑上运行 bonfire update"
                else -> "没更新：" + (e.message ?: e.code)
            }
        }
    }

    /**
     * Makes [emoji] a session's task emoji, the user's own; "" gives it back
     * to the agents (docs/protocol.md §5.2). Shows at once, and goes back if
     * the hub says no. null when it took, else why not.
     */
    suspend fun setEmoji(hubId: String, key: String, emoji: String): String? {
        val o = open[hubId] ?: return "这个 Firelink 已经移除了"
        val before = o.fleet.value.session(key) ?: return "会话不在了"
        o.fleet.update { it.withEmoji(key, emoji) }
        val tried = o.fleet.value.session(key) ?: before
        return try {
            o.link.call(Envelope(set_session_emoji = SetSessionEmoji(session = before.ref, emoji = emoji)))
            null
        } catch (e: Exception) {
            o.fleet.update { it.undoEmoji(key, before, tried) }
            when ((e as? HubError)?.code) {
                "invalid" -> "不是一个 emoji，换一个试试"
                "not_found" -> "会话不在了"
                "env_offline" -> "会话所在的 Firelink 没连上，等它连上再换"
                "unsupported" -> "会话所在的 Firelink 太旧，升级以后才能换"
                "forbidden" -> "这台设备不能换头像"
                else -> "头像没换成，再试一次" + (e.message?.let { "（$it）" } ?: "")
            }
        }
    }

    /**
     * Names a session as the user typed; "" gives it back to the agent's
     * title (docs/protocol.md §5.5). Shows at once, and goes back if the hub
     * says no. null when it took, else why not.
     */
    suspend fun setTitle(hubId: String, key: String, title: String): String? {
        val o = open[hubId] ?: return "这个 Firelink 已经移除了"
        val before = o.fleet.value.session(key) ?: return "会话不在了"
        o.fleet.update { it.withTitle(key, title) }
        val tried = o.fleet.value.session(key) ?: before
        return try {
            o.link.call(Envelope(set_session_title = SetSessionTitle(session = before.ref, title = title)))
            null
        } catch (e: Exception) {
            o.fleet.update { it.undoTitle(key, before, tried) }
            when ((e as? HubError)?.code) {
                "invalid" -> "名字最多 100 个字"
                "not_found" -> "会话不在了"
                "env_offline" -> "会话所在的 Firelink 没连上，等它连上再改"
                "unsupported" -> "会话所在的 Firelink 太旧，升级以后才能改名字"
                "forbidden" -> "这台设备不能改名字"
                else -> "名字没改成，再试一次" + (e.message?.let { "（$it）" } ?: "")
            }
        }
    }

    /** Marks a session seen from a list (docs/layout.md §10.2 "标为看过"); null when it went through, else why not. */
    suspend fun markSeen(hubId: String, key: String): String? {
        if (hubId == Demo.HUB && Demo.enabled()) { Demo.seen.value += key; return null }
        val o = open[hubId] ?: return "这个 Firelink 已经移除了"
        val s = o.fleet.value.session(key) ?: return "会话不在了"
        return try {
            o.link.call(Envelope(mark_seen = MarkSeen(session = s.ref)))
            null
        } catch (e: HubError) {
            if (e.code == "disconnected") "没连上 Firelink，连上后再试" else e.message ?: e.code
        }
    }

    /** Ends a session from a list: its agent exits on its own, with closePane its pane closes too; null when asked, else why not. */
    suspend fun endSession(hubId: String, key: String, closePane: Boolean): String? {
        if (hubId == Demo.HUB && Demo.enabled()) { Demo.ended.value += key; return null }
        val o = open[hubId] ?: return "这个 Firelink 已经移除了"
        val s = o.fleet.value.session(key) ?: return "会话不在了"
        return try {
            o.link.call(Envelope(end_session = EndSession(session = s.ref, close_pane = closePane)))
            null
        } catch (e: HubError) {
            e.detail?.refusal?.let(::refusalText) ?: when (e.code) {
                "disconnected" -> "没连上 Firelink，连上后再试"
                "env_offline" -> "那台电脑离线了"
                "unsupported" -> "这个 agent 还不能在手机上结束"
                else -> e.message ?: e.code
            }
        }
    }

    /** A request about one session (docs/protocol.md §5.7); null when it went through, else why not in a line. */
    private suspend fun sessionCall(hubId: String, key: String, what: String, body: (SessionRef) -> Envelope): String? {
        val o = open[hubId] ?: return "这个 Firelink 已经移除了"
        val ref = o.fleet.value.session(key)?.ref ?: return "会话不在了"
        return try {
            o.link.call(body(ref))
            null
        } catch (e: HubError) {
            hubErrorText(e, what)
        }
    }

    /** Only shows when it waits on you (SetSessionMuted). */
    suspend fun setMuted(hubId: String, key: String, muted: Boolean): String? {
        if (hubId == Demo.HUB && Demo.enabled()) { Demo.muted.value = if (muted) Demo.muted.value + key else Demo.muted.value - key; return null }
        return sessionCall(hubId, key, if (muted) "静音" else "取消静音") { Envelope(set_session_muted = SetSessionMuted(session = it, muted = muted)) }
    }

    /** Off the home page, not ended (ArchiveSession); [archived] false brings it back. */
    suspend fun archive(hubId: String, key: String, archived: Boolean): String? {
        if (hubId == Demo.HUB && Demo.enabled()) { Demo.archived.value = if (archived) Demo.archived.value + key else Demo.archived.value - key; return null }
        return sessionCall(hubId, key, if (archived) "归档" else "取消归档") { Envelope(archive_session = ArchiveSession(session = it, archived = archived)) }
    }

    /** 解散队伍: ends the leader and its workers (StopTeam). */
    suspend fun stopTeam(hubId: String, key: String): String? {
        if (hubId == Demo.HUB && Demo.enabled()) { Demo.stopTeam(key); return null }
        return sessionCall(hubId, key, "解散队伍") { Envelope(stop_team = StopTeam(leader = it)) }
    }

    /** The user takes a worker over from its leader (TakeOver). */
    suspend fun takeOver(hubId: String, key: String): String? {
        if (hubId == Demo.HUB && Demo.enabled()) { Demo.taken.value += key; return null }
        return sessionCall(hubId, key, "接管") { Envelope(take_over = TakeOver(session = it)) }
    }

    /**
     * 跟 Keeper 说 (AskKeeper): the keeper's key when it went through (the
     * hub starts one if the project had none), else why not.
     */
    suspend fun askKeeper(hubId: String, ask: AskKeeper): Result<String> {
        if ((hubId == Demo.HUB || hubId == Demo.WORK_HUB) && Demo.enabled()) {
            Demo.told.value += ask.project to ask.text
            // As a hub does: the keeper on the machine and env asked of, none elsewhere (docs/protocol.md §5.7).
            val now = System.currentTimeMillis()
            val k = (if (hubId == Demo.HUB) Demo.sessions(now) else Demo.workSessions(now))
                .firstOrNull { it.workspace_name == ask.project && it.role == SessionRole.SESSION_ROLE_KEEPER && it.ref?.machine_id == ask.machine_id && it.ref?.env_id == ask.env_id }
            return k?.let { Result.success(it.ref.key()) } ?: Result.failure(IllegalStateException("这个项目没有 Keeper，假 Firelink 不会开新的"))
        }
        val o = open[hubId] ?: return Result.failure(IllegalStateException("这个 Firelink 已经移除了"))
        return try {
            val keeper = o.link.call(Envelope(ask_keeper = ask)).keeper_reply?.keeper
                ?: return Result.failure(IllegalStateException("Firelink 没说是哪个 Keeper"))
            o.fleet.update { f -> f.copy(sessions = f.sessions + (keeper.ref.key() to keeper)) }
            Result.success(keeper.ref.key())
        } catch (e: HubError) {
            Result.failure(IllegalStateException(hubErrorText(e, "跟 Keeper 说")))
        }
    }

    /**
     * Moves a session's card on its plugin's board (MoveCard,
     * docs/protocol.md §11.11). The card changes column when the plugin
     * reports it again, not here. null when the plugin took it, else why not.
     */
    suspend fun moveCard(hubId: String, key: String, column: String): String? {
        if (hubId == Demo.HUB && Demo.enabled()) return Demo.move(key, column)
        return try {
            val o = open[hubId] ?: return "这个 Firelink 已经移除了"
            val ref = o.fleet.value.session(key)?.ref ?: return "会话不在了"
            o.link.call(Envelope(move_card = MoveCard(session = ref, column = column)))
            null
        } catch (e: HubError) {
            when (e.code) {
                "invalid" -> "这一列不能放"
                "unsupported" -> "这个环境不能挪卡片"
                "refused", "forbidden" -> "那台电脑不让挪"
                "internal" -> "插件没应答，等一会儿再试" + (e.message?.let { "（$it）" } ?: "")
                else -> hubErrorText(e, "挪过去")
            }
        }
    }

    /**
     * A code for a new computer or device (CreateInvite, docs/protocol.md
     * §9.7): the link and the install commands. Owners only, on a hub that
     * says `invites`.
     */
    suspend fun createInvite(hubId: String, kind: InviteKind, name: String, limited: Boolean = false): Result<Invite> {
        if (hubId == Demo.HUB && Demo.enabled()) return Result.success(Demo.invite(kind, name, scope))
        val o = open[hubId] ?: return Result.failure(IllegalStateException("这个 Firelink 已经移除了"))
        return try {
            val r = o.link.call(Envelope(create_invite = CreateInvite(kind = kind, name = name, limited = limited))).invite
                ?: return Result.failure(IllegalStateException("Firelink 没给配对码"))
            Result.success(r)
        } catch (e: HubError) {
            Result.failure(IllegalStateException(when (e.code) {
                "invalid" -> "名字不能空着，最长 64 个字节"
                "rate_limited" -> "10 分钟里建的太多了，过一会儿再试"
                "unsupported" -> "Firelink 的配置里没写 url，在 Firelink 上运行 firelink kindle"
                else -> hubErrorText(e, "生成配对码")
            }))
        }
    }

    /** Fetches one pending sign-in request after scanning a QR link or tapping a push (docs/protocol.md §9.8). */
    suspend fun getPairRequest(hubId: String, requestId: String): Result<PairRequest> {
        val o = open[hubId] ?: return Result.failure(IllegalStateException("这个 Firelink 已经移除了"))
        if (o.account.value.role != "owner") return Result.failure(IllegalStateException("只有 owner 设备能批准登录"))
        o.link.start()
        return try {
            val r = o.link.call(Envelope(get_pair_request = GetPairRequest(request_id = requestId))).pair_request
                ?: return Result.failure(IllegalStateException("Firelink 没返回请求详情"))
            Result.success(r)
        } catch (e: HubError) {
            Result.failure(IllegalStateException(pairRequestErrorText(e, "读取登录请求")))
        }
    }

    /** Approves or denies a sign-in request; null when accepted, else error message (docs/protocol.md §9.8). */
    suspend fun answerPairRequest(hubId: String, requestId: String, approve: Boolean, limited: Boolean): String? {
        val o = open[hubId] ?: return "这个 Firelink 已经移除了"
        if (o.account.value.role != "owner") return "只有 owner 设备能批准登录"
        return try {
            o.link.call(Envelope(answer_pair_request = AnswerPairRequest(request_id = requestId, approve = approve, limited = limited)))
            o.pairRequests.update { removePairRequest(it, requestId) }
            Notifier.cancelPairRequest(context, requestId)
            null
        } catch (e: HubError) {
            pairRequestErrorText(e, if (approve) "允许登录" else "拒绝登录")
        }
    }

    /** The hub's home page rules (GetAttentionRules). */
    suspend fun attentionRules(hubId: String): Result<AttentionRules> {
        if (hubId == Demo.HUB && Demo.enabled()) return Result.success(demoRules)
        val o = open[hubId] ?: return Result.failure(IllegalStateException("这个 Firelink 已经移除了"))
        return try {
            Result.success(o.link.call(Envelope(get_attention_rules = GetAttentionRules())).attention_rules ?: AttentionRules())
        } catch (e: HubError) {
            Result.failure(IllegalStateException(hubErrorText(e, "读首页规则")))
        }
    }

    suspend fun setAttentionRules(hubId: String, rules: AttentionRules): String? {
        if (hubId == Demo.HUB && Demo.enabled()) { demoRules = rules; return null }
        val o = open[hubId] ?: return "这个 Firelink 已经移除了"
        return try {
            o.link.call(Envelope(attention_rules = rules))
            null
        } catch (e: HubError) {
            hubErrorText(e, "改首页规则")
        }
    }

    @Volatile private var demoRules = AttentionRules(archive_idle_hours = 24, archive_tests = true, escalate_after_minutes = 10)

    private fun hubErrorText(e: HubError, what: String): String = when (e.code) {
        "disconnected" -> "没连上 Firelink，连上后再试"
        "not_found" -> "会话不在了"
        "env_offline" -> "那台电脑离线了"
        "forbidden" -> "这台设备不能$what"
        "unsupported" -> "这个 Firelink 太旧，升级以后才能$what"
        else -> "没能$what" + (e.message?.let { "（$it）" } ?: "")
    }

    suspend fun resolve(hubId: String, interactionId: String, r: Resolution) {
        val link = link(hubId) ?: throw IllegalStateException("no hub $hubId")
        link.call(Envelope(resolve_interaction = ResolveInteraction(
            interaction_id = interactionId, resolution = r, request_id = UUID.randomUUID().toString(),
        )))
    }

    private fun loadCache(hubId: String): Fleet {
        val f = File(cacheDir, "$hubId.pb")
        if (!f.exists()) return Fleet()
        val build = runCatching { File(cacheDir, "$hubId.build").readText() }.getOrNull()
        return runCatching { Fleet.cached(FleetUpdate.ADAPTER.decode(f.readBytes()), build, BuildConfig.VERSION_CODE) }
            .getOrDefault(Fleet())
    }

    private fun saveCache(hubId: String, fleet: Fleet) {
        val tmp = File(cacheDir, "$hubId.pb.tmp")
        tmp.writeBytes(FleetUpdate.ADAPTER.encode(fleet.toUpdate()))
        tmp.renameTo(File(cacheDir, "$hubId.pb"))
        // After the fleet: a crash in between only costs a whole fleet once more.
        val build = File(cacheDir, "$hubId.build.tmp")
        build.writeText(BuildConfig.VERSION_CODE.toString())
        build.renameTo(File(cacheDir, "$hubId.build"))
    }

    private companion object {
        /** The hub's capability for summary pushes (docs/protocol.md §13.4). */
        const val SUMMARY_PUSH = "summary_push"
    }
}
