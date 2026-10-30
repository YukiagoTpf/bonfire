package app.bonfire

import android.app.Application
import android.net.ConnectivityManager
import android.net.Network
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import app.bonfire.data.Hubs
import kotlinx.coroutines.Job
import kotlinx.coroutines.MainScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

class BonfireApp : Application() {
    val scope = MainScope()
    lateinit var hubs: Hubs
        private set

    override fun onCreate() {
        super.onCreate()
        hubs = Hubs(this, scope)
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
        private var idle: Job? = null

        override fun onStart(owner: LifecycleOwner) {
            foreground = true
            idle?.cancel()
            hubs.setForeground(true)
        }

        override fun onStop(owner: LifecycleOwner) {
            foreground = false
            hubs.setForeground(false)
            idle = scope.launch {
                delay(BACKGROUND_LINGER)
                hubs.suspendLinks()
            }
        }
    }

    private companion object {
        const val BACKGROUND_LINGER = 60_000L
    }
}
