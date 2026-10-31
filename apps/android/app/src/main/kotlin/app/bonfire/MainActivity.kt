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
import app.bonfire.net.Pairing
import app.bonfire.ui.AppRoot
import app.bonfire.ui.Posture
import app.bonfire.ui.theme.BonfireTheme
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    /** A pairing link this activity was opened with. */
    private val kindle = mutableStateOf<KindleLink?>(null)
    /** A session to open ("hubId|machine/env/session"), from a notification. */
    private val warp = mutableStateOf<String?>(null)
    private val posture = mutableStateOf(Posture())
    private val askNotifications = registerForActivityResult(ActivityResultContracts.RequestPermission()) {
        (application as BonfireApp).hubs.refreshPush()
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
        // Ask for notifications once there is a hub to hear from.
        lifecycleScope.launch {
            app.hubs.hubs.first { it.isNotEmpty() }
            if (Build.VERSION.SDK_INT >= 33 && app.push.available && !app.push.asked &&
                checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
            ) {
                app.push.asked = true
                askNotifications.launch(Manifest.permission.POST_NOTIFICATIONS)
            }
        }
        setContent {
            BonfireTheme {
                AppRoot(
                    app.hubs, app.updater, kindle.value, posture.value, warp.value,
                    onKindleHandled = { kindle.value = null }, onWarpHandled = { warp.value = null },
                )
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handle(intent)
    }

    private fun handle(intent: Intent?) {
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
    }
}
