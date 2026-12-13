package app.bonfire.data

import android.content.Context
import androidx.core.content.edit
import app.bonfire.BuildConfig
import app.bonfire.live.Live
import app.bonfire.live.Summaries
import app.bonfire.net.CertPin
import app.bonfire.net.HubDialer
import app.bonfire.net.RelayClient
import app.bonfire.push.Notifier
import app.bonfire.push.Push
import bonfire.v1.Envelope
import bonfire.v1.FleetUpdate
import bonfire.v1.Interaction
import bonfire.v1.PairRequest
import bonfire.v1.Welcome
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.mapNotNull
import kotlinx.coroutines.launch
import okhttp3.OkHttpClient
import java.io.File
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.TimeUnit

data class HubState(
    val account: HubAccount,
    val fleet: Fleet,
    val welcome: Welcome? = null,
    val relayed: Boolean = false,
    val pairRequests: List<PairRequest> = emptyList(),
)

/** Maintains paired spaces and observes the current page wire for system surfaces. */
class Hubs(context: Context, private val scope: CoroutineScope, val push: Push) {
    private val context = context.applicationContext
    private val accounts = AccountStore(context)
    private val cacheDir = File(context.filesDir, "fleet").apply { mkdirs() }

    private val http: OkHttpClient = OkHttpClient.Builder()
        .pingInterval(20, TimeUnit.SECONDS)
        .connectTimeout(15, TimeUnit.SECONDS)
        .build()

    private val pinned = mutableMapOf<String, OkHttpClient>()

    /** The client for a hub: for a self-signed one, trusting only its pinned certificate. */
    @Synchronized
    fun httpFor(pin: String): OkHttpClient = if (pin.isEmpty()) http else pinned.getOrPut(pin) { CertPin.client(http, pin) }

    private val _hubs = MutableStateFlow<List<HubState>>(emptyList())
    val hubs: StateFlow<List<HubState>> = _hubs
    private val states = linkedMapOf<String, HubState>()
    private val activeSpace = ActiveSpace(PrefsActiveHubStore(context))
    private val _activeHubId = MutableStateFlow(activeSpace.current)
    val activeHubId: StateFlow<String?> = _activeHubId
    /** For the push service, which runs on its own thread. */
    @Volatile private var pairedIds = emptySet<String>()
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
        accounts.load().forEach(::loadShell)
        _activeHubId.value = activeSpace.reconcile(_hubs.value)
    }

    fun paired(hubId: String) = hubId in pairedIds

    fun selectHub(hubId: String) {
        activeSpace.select(hubId)
        _activeHubId.value = activeSpace.current
    }

    internal fun connectionHttp(account: HubAccount): OkHttpClient =
        shellHttp?.invoke(account) ?: httpFor(account.pin)

    internal fun shellDialer(account: HubAccount): HubDialer {
        val direct = httpFor(account.pin).newBuilder().followRedirects(false).followSslRedirects(false).build()
        return HubDialer(account.url, account.token, direct) { RelayClient.build(direct, http.hostnameVerifier, it) }
    }

    internal fun shellRelay(hubId: String): RelayRoute? =
        Spaces.relayRoute(hubId, _hubs.value)

    private fun loadShell(account: HubAccount) {
        states[account.hubId] = HubState(account, loadCache(account.hubId))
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
        // The WebView may resume its in-memory fleet on the same wire.
        val fleet = if ("fleet_resume" in welcome.capabilities) previous.fleet else Fleet()
        states[hub] = previous.copy(account = renamed, welcome = welcome, fleet = fleet, relayed = via != null)
        publish()
    }

    internal fun shellDisconnected(hub: String) {
        val previous = states[hub] ?: return
        states[hub] = previous.copy(welcome = null, pairRequests = emptyList())
        shellPairRequestsKnown -= hub
        if (previous.welcome != null && hub !in summaryHubs && Summaries.flow(context).value[hub]?.pushes != true) {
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
            else applyPairRequestsUpdate(pairs, previous.account.role == "owner")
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
        val capabilities = state.welcome?.capabilities.orEmpty()
        if (enabled && SUMMARY_PUSH in capabilities) summaryHubs += hub else summaryHubs -= hub
        if (state.fleet.rev > 0) Live.fromFleet(context, hub, state.fleet, hub in summaryHubs)
    }

    private fun publish() {
        _hubs.value = states.values.toList()
    }

    fun remove(hubId: String) {
        val order = states.keys.toList()
        accounts.save(accounts.load().filter { it.hubId != hubId })
        forgetLegacyDrafts(hubId)
        Live.forget(context, hubId)
        states.remove(hubId)
        pairedIds = states.keys.toSet()
        summaryHubs -= hubId
        shellPairRequestsKnown -= hubId
        shellCache.remove(hubId)?.cancel()
        synchronized(cacheLock) {
            for (suffix in listOf("pb", "build", "pb.tmp", "build.tmp")) File(cacheDir, "$hubId.$suffix").delete()
        }
        publish()
        _activeHubId.value = activeSpace.onRemove(hubId, order)
    }

    /** Remove drafts left by older app versions when their space is forgotten. */
    private fun forgetLegacyDrafts(hub: String) {
        for (name in listOf("drafts", "draft-times")) {
            val prefs = context.getSharedPreferences(name, Context.MODE_PRIVATE)
            prefs.edit { prefs.all.keys.filter { it.startsWith("$hub|") }.forEach(::remove) }
        }
    }

    fun accounts(): List<HubAccount> = _hubs.value.map { it.account }

    /** A card, once the hub's fleet has it. */
    suspend fun interaction(hubId: String, id: String): Interaction =
        _hubs.mapNotNull { all -> all.firstOrNull { it.account.hubId == hubId }?.fleet?.interactions?.get(id) }.first()

    fun refreshPush() {
        refreshShellPush?.invoke()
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
