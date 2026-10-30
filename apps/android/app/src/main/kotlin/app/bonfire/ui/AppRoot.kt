package app.bonfire.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.data.Hubs
import app.bonfire.net.KindleLink

@Composable
fun AppRoot(hubs: Hubs, kindle: KindleLink?, onKindleHandled: () -> Unit) {
    val states by hubs.hubs.collectAsStateWithLifecycle()
    var adding by rememberSaveable { mutableStateOf(false) }
    if (states.isEmpty() || adding || kindle != null) {
        PairScreen(
            hubs, kindle,
            onDone = { adding = false; onKindleHandled() },
            onCancel = if (states.isEmpty()) null else ({ adding = false; onKindleHandled() }),
        )
        return
    }
    HomeScreen(hubs, states, onOpen = { _, _ -> }, onAddHub = { adding = true })
}
