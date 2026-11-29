package app.bonfire

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.mutableStateOf
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.repeatOnLifecycle
import androidx.window.layout.FoldingFeature
import androidx.window.layout.WindowInfoTracker
import app.bonfire.net.KindleLink
import app.bonfire.net.LocalNetwork
import app.bonfire.net.Pairing
import app.bonfire.ui.AppRoot
import app.bonfire.ui.Posture
import app.bonfire.ui.HomeLink
import app.bonfire.ui.theme.BonfireTheme
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    /** A pairing link this activity was opened with. */
    private val kindle = mutableStateOf<KindleLink?>(null)
    /** A session to open ("hubId|machine/env/session"), from a notification. */
    private val warp = mutableStateOf<String?>(null)
    private val project = mutableStateOf<String?>(null)
    /** The 现在 tab, from the widget or the tile. */
    private val home = mutableStateOf<HomeLink?>(null)
    private val posture = mutableStateOf(Posture())
    private val askPermissions = registerForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { got ->
        val hubs = (application as BonfireApp).hubs
        if (got[Manifest.permission.POST_NOTIFICATIONS] == true) hubs.refreshPush()
        // A hub in the local network can be reached now.
        if (got[LocalNetwork.PERMISSION] == true) hubs.setForeground(true)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        handle(intent)
        val app = application as BonfireApp
        // The hinge: half folded flat-side-down means the mini terminal.
        lifecycleScope.launch {
            repeatOnLifecycle(Lifecycle.State.STARTED) {
                WindowInfoTracker.getOrCreate(this@MainActivity).windowLayoutInfo(this@MainActivity).collect { info ->
                    val fold = info.displayFeatures.filterIsInstance<FoldingFeature>().firstOrNull()
                    posture.value = Posture(
                        tabletop = fold?.state == FoldingFeature.State.HALF_OPENED && fold.orientation == FoldingFeature.Orientation.HORIZONTAL,
                        hingeTop = fold?.bounds?.top ?: 0,
                    )
                }
            }
        }
        // Once there is a hub: ask for notifications, and to reach a hub in
        // the local network.
        lifecycleScope.launch {
            app.hubs.hubs.first { it.isNotEmpty() }
            val ask = mutableListOf<String>()
            if (Build.VERSION.SDK_INT >= 33 && app.push.available && !app.push.asked &&
                checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
            ) {
                app.push.asked = true
                ask += Manifest.permission.POST_NOTIFICATIONS
            }
            if (app.hubs.accounts().any { LocalNetwork.missing(this@MainActivity, it.url, it.pin) }) ask += LocalNetwork.PERMISSION
            if (ask.isNotEmpty()) askPermissions.launch(ask.toTypedArray())
        }
        setContent {
            BonfireTheme {
                AppRoot(
                    app.hubs, app.updater, kindle.value, posture.value, warp.value,
                    onKindleHandled = { kindle.value = null }, onWarpHandled = { warp.value = null },
                    home = home.value, onHomeHandled = { home.value = null },
                    project = project.value, onProjectHandled = { project.value = null },
                )
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handle(intent)
    }

    private fun handle(intent: Intent?) {
        if (BuildConfig.DEBUG && intent?.hasExtra("demo") == true) app.bonfire.data.Demo.on.value = intent.getBooleanExtra("demo", false)
        if (BuildConfig.DEBUG && intent?.hasExtra("demo_old") == true) app.bonfire.data.Demo.old.value = intent.getBooleanExtra("demo_old", false)
        if (BuildConfig.DEBUG && intent?.hasExtra("demo_two") == true) app.bonfire.data.Demo.two.value = intent.getBooleanExtra("demo_two", false)
        if (BuildConfig.DEBUG && intent?.hasExtra("demo_unpaired") == true) app.bonfire.data.Demo.unpaired.value = intent.getBooleanExtra("demo_unpaired", false)
        if (BuildConfig.DEBUG && intent?.hasExtra("demo_nocomputer") == true) {
            app.bonfire.data.Demo.noComputer.value = intent.getBooleanExtra("demo_nocomputer", false)
            app.bonfire.data.Demo.joined.value = false
        }
        val data = intent?.data ?: return
        Pairing.parse(data.toString())?.let {
            kindle.value = it
            return
        }
        // bonfire://warp/<hub>/<machine>/<env>/<session>
        val seg = data.pathSegments
        if (data.scheme == "bonfire" && data.host == "warp" && seg.size == 4) {
            warp.value = seg[0] + "|" + seg.drop(1).joinToString("/")
        }
        if (data.scheme == "bonfire" && data.host == "project" && seg.size == 1) {
            project.value = seg[0]
        }
        // bonfire://home, bonfire://home/needs_you
        if (data.scheme == "bonfire" && data.host == "home") {
            home.value = if (seg.firstOrNull() == "needs_you") HomeLink.NEEDS_YOU else HomeLink.NOW
        }
    }
}
