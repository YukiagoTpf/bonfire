package app.bonfire

import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.runtime.mutableStateOf
import app.bonfire.net.KindleLink
import app.bonfire.net.Pairing
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.repeatOnLifecycle
import androidx.window.layout.FoldingFeature
import androidx.window.layout.WindowInfoTracker
import app.bonfire.ui.AppRoot
import app.bonfire.ui.Posture
import kotlinx.coroutines.launch
import app.bonfire.ui.theme.BonfireTheme

class MainActivity : ComponentActivity() {
    /** A pairing link this activity was opened with. */
    private val kindle = mutableStateOf<KindleLink?>(null)
    private val posture = mutableStateOf(Posture())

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
        setContent {
            BonfireTheme {
                AppRoot(app.hubs, kindle.value, posture.value, onKindleHandled = { kindle.value = null })
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handle(intent)
    }

    private fun handle(intent: Intent?) {
        val data = intent?.data ?: return
        Pairing.parse(data.toString())?.let { kindle.value = it }
    }
}
