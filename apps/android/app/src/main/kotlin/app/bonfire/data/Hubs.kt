package app.bonfire.data

import android.content.Context
import app.bonfire.BuildConfig
import app.bonfire.net.CloseCode
import app.bonfire.net.HubLink
import app.bonfire.net.KindleLink
import app.bonfire.net.LinkStatus
import app.bonfire.net.Pairing
import app.bonfire.push.Notifier
import app.bonfire.push.Push
import bonfire.v1.ClientState
import bonfire.v1.Envelope
import bonfire.v1.FleetUpdate
import bonfire.v1.Interaction
import bonfire.v1.ResolveInteraction
import bonfire.v1.Resolution
import bonfire.v1.Subscribe
import bonfire.v1.UnregisterPush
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
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeout
import okhttp3.OkHttpClient
import java.io.File
import java.util.UUID
import java.util.concurrent.TimeUnit

/** What the app shows about one hub. */
data class HubState(val account: HubAccount, val status: LinkStatus, val fleet: Fleet)

/**
 * The paired hubs: their connections and fleets. In the foreground all hubs
 * are connected at once; one that cannot be reached shows its cached fleet
 * (docs/architecture.md §11).
 */
class Hubs(context: Context, private val scope: CoroutineScope, val push: Push) {
    private val context = context.applicationContext
    private val accounts = AccountStore(context)
    private val cacheDir = File(context.filesDir, "fleet").apply { mkdirs() }

    val http: OkHttpClient = OkHttpClient.Builder()
        .pingInterval(20, TimeUnit.SECONDS)
        .connectTimeout(15, TimeUnit.SECONDS)
        .build()

    private class Open(val account: HubAccount, val link: HubLink, val fleet: MutableStateFlow<Fleet>, val jobs: List<Job>)

    private val open = linkedMapOf<String, Open>()
    private val _hubs = MutableStateFlow<List<HubState>>(emptyList())
    val hubs: StateFlow<List<HubState>> = _hubs
    private val states = linkedMapOf<String, HubState>()
    /** For the push service, which runs on its own thread. */
    @Volatile private var pairedIds = emptySet<String>()
    @Volatile private var foreground = false

    init {
        // Connected when the app comes to the foreground, not when a push
        // starts the process.
        accounts.load().forEach { start(it, connect = false) }
    }

    fun paired(hubId: String) = hubId in pairedIds

    private fun publish() {
        _hubs.value = states.values.toList()
    }

    private fun start(a: HubAccount, connect: Boolean = true) {
        val fleet = MutableStateFlow(loadCache(a.hubId))
        val link = HubLink(a.url, a.token, a.deviceId, BuildConfig.VERSION_NAME, http, scope) { l ->
            // A new connection counts as in the foreground (docs/protocol.md §13.1).
            if (!foreground) l.notify(Envelope(client_state = ClientState(foreground = false)))
            scope.launch { registerPush(l) }
            l.call(Envelope(subscribe = Subscribe(topic = "fleet", since = fleet.value.rev)))
        }
        val jobs = mutableListOf<Job>()
        // Collect before connecting: events are not replayed.
        jobs += scope.launch(start = CoroutineStart.UNDISPATCHED) {
            var save: Job? = null
            link.events.collect { ev ->
                val u = ev.fleet_update ?: return@collect
                fleet.value = fleet.value.apply(u)
                Notifier.sync(context, a.hubId, fleet.value)
                save?.cancel()
                save = scope.launch(Dispatchers.IO) {
                    delay(2_000)
                    saveCache(a.hubId, fleet.value)
                }
            }
        }
        jobs += scope.launch {
            combine(link.status, fleet) { st, f -> HubState(a, st, f) }.collect { hs ->
                states[a.hubId] = hs
                publish()
                if ((hs.status as? LinkStatus.Rejected)?.code == CloseCode.REVOKED) {
                    // Revoked on the hub: the credentials are useless now.
                    remove(a.hubId)
                }
            }
        }
        open[a.hubId] = Open(a, link, fleet, jobs)
        pairedIds = open.keys.toSet()
        if (connect) link.start()
    }

    /** Pairs with a hub; pairing again with the same hub replaces the old login. */
    suspend fun pair(k: KindleLink): HubAccount {
        val a = Pairing.redeem(http, k)
        stopHub(a.hubId)
        val all = accounts.load().filter { it.hubId != a.hubId } + a
        accounts.save(all)
        start(a)
        return a
    }

    fun remove(hubId: String) {
        // This phone no longer answers for the hub's cards.
        stopHub(hubId, farewell = Envelope(unregister_push = UnregisterPush()))
        accounts.save(accounts.load().filter { it.hubId != hubId })
        Drafts(context).forget(hubId)
        File(cacheDir, "$hubId.pb").delete()
        states.remove(hubId)
        publish()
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

    fun link(hubId: String): HubLink? = open[hubId]?.link

    fun accounts(): List<HubAccount> = open.values.map { it.account }

    /** A hub's link, connecting it if need be (a notification's answer). */
    fun connect(hubId: String): HubLink? = link(hubId)?.also { it.start() }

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
        for (o in open.values) {
            if (o.link.status.value is LinkStatus.Online) scope.launch { registerPush(o.link) }
        }
    }

    private suspend fun registerPush(l: HubLink) {
        val env = push.registration() ?: return
        val r = runCatching { l.call(env) }
        if (env.register_push != null) {
            push.report(r.fold({ "已登记，hub 会推送到这台手机" }, { "登记失败：${it.message}" }))
        }
    }

    /** Disconnects everything (long in the background; pushes take over). */
    fun suspendLinks() {
        for (o in open.values) o.link.stop()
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
        return runCatching { Fleet().apply(FleetUpdate.ADAPTER.decode(f.readBytes())) }.getOrDefault(Fleet())
    }

    private fun saveCache(hubId: String, fleet: Fleet) {
        val tmp = File(cacheDir, "$hubId.pb.tmp")
        tmp.writeBytes(FleetUpdate.ADAPTER.encode(fleet.toUpdate()))
        tmp.renameTo(File(cacheDir, "$hubId.pb"))
    }
}
