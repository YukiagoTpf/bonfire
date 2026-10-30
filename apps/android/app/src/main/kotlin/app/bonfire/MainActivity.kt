package app.bonfire

import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.runtime.mutableStateOf
import app.bonfire.net.KindleLink
import app.bonfire.net.Pairing
import app.bonfire.ui.AppRoot
import app.bonfire.ui.theme.BonfireTheme

class MainActivity : ComponentActivity() {
    /** A pairing link this activity was opened with. */
    private val kindle = mutableStateOf<KindleLink?>(null)

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        handle(intent)
        val app = application as BonfireApp
        setContent {
            BonfireTheme {
                AppRoot(app.hubs, kindle.value, onKindleHandled = { kindle.value = null })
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
