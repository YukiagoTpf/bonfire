package app.bonfire

import android.app.Application
import android.net.ConnectivityManager
import android.net.Network
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import app.bonfire.data.Files
import app.bonfire.data.Hubs
import app.bonfire.data.Personas
import app.bonfire.data.RepoFaces
import app.bonfire.net.LinkStatus
import app.bonfire.push.CardAnswer
import app.bonfire.push.Notifier
import app.bonfire.push.Push
import app.bonfire.ui.answerCard
import app.bonfire.update.Updater
import kotlinx.coroutines.Job
import kotlinx.coroutines.MainScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull

class BonfireApp : Application() {
    val scope = MainScope()
    lateinit var hubs: Hubs
        private set
    lateinit var push: Push
        private set
    lateinit var updater: Updater
        private set
    private var idle: Job? = null

    override fun onCreate() {
        super.onCreate()
        Notifier.channels(this)
        Files.init(this)
        Personas.init(this)
        RepoFaces.init(this)
        push = Push(this)
        hubs = Hubs(this, scope, push)
        updater = Updater(this, scope, hubs)
        ProcessLifecycleOwner.get().lifecycle.addObserver(Foreground())
        // Back on the network: reconnect now rather than after the backoff.
        getSystemService(ConnectivityManager::class.java)?.registerDefaultNetworkCallback(object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                scope.launch { hubs.setForeground(foreground) }
            }
        })
    }

    @Volatile var foreground = false
        private set

    /**
     * In the foreground the app keeps its connections; in the background it
     * tells the hubs (pushes take over) and disconnects after a while
     * (docs/protocol.md §13.1).
     */
    private inner class Foreground : DefaultLifecycleObserver {
        override fun onStart(owner: LifecycleOwner) {
            foreground = true
            idle?.cancel()
            hubs.setForeground(true)
            updater.onForeground()
        }

        override fun onStop(owner: LifecycleOwner) {
            foreground = false
            hubs.setForeground(false)
            disconnectLater()
        }
    }

    private fun disconnectLater() {
        idle?.cancel()
        idle = scope.launch {
            delay(BACKGROUND_LINGER)
            hubs.suspendLinks()
        }
    }

    /** Answers a card from a notification button: "" when it counts, else why not. */
    suspend fun answer(a: CardAnswer): String {
        val link = hubs.connect(a.hub) ?: return "这个 Firelink 已经移除了"
        if (!foreground) disconnectLater()
        if (link.status.first { it is LinkStatus.Online || it is LinkStatus.Rejected } is LinkStatus.Rejected) {
            return "Firelink 不让连了"
        }
        val card = if (a.kind == "question") {
            withTimeoutOrNull(CARD_WAIT) { hubs.interaction(a.hub, a.ix) } ?: return "这个提问已经不在了"
        } else {
            null
        }
        val r = a.resolution(card) ?: return "请在 App 里回答"
        return answerCard(hubs, a.hub, a.ix, r) ?: ""
    }

    private companion object {
        const val BACKGROUND_LINGER = 60_000L
        /** Once online, how long the fleet may take to bring the card. */
        const val CARD_WAIT = 3_000L
    }
}
