package app.bonfire.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.width
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.VerticalDivider
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.data.Hubs
import app.bonfire.net.KindleLink

/** How much fits side by side (docs/architecture.md §5.5, §5.6). */
private enum class Panes { ONE, TWO, THREE }

@Composable
fun AppRoot(
    hubs: Hubs, kindle: KindleLink?, posture: Posture, warp: String?,
    onKindleHandled: () -> Unit, onWarpHandled: () -> Unit,
) {
    val states by hubs.hubs.collectAsStateWithLifecycle()
    var adding by rememberSaveable { mutableStateOf(false) }
    var creating by rememberSaveable { mutableStateOf(false) }
    // The open session: "hubId|machine/env/session", and whether its
    // terminal is showing.
    var open by rememberSaveable { mutableStateOf<String?>(null) }
    var terminal by rememberSaveable { mutableStateOf(false) }
    LaunchedEffect(warp) {
        if (warp == null) return@LaunchedEffect
        open = warp
        terminal = false
        creating = false
        onWarpHandled()
    }

    if (states.isEmpty() || adding || kindle != null) {
        PairScreen(
            hubs, kindle,
            onDone = { adding = false; onKindleHandled() },
            onCancel = if (states.isEmpty()) null else ({ adding = false; onKindleHandled() }),
        )
        return
    }
    val openSession: OpenSession = { hubId, key -> open = "$hubId|$key"; creating = false; terminal = false }
    val current = open?.split("|", limit = 2)
    val hub = current?.let { c -> states.firstOrNull { it.account.hubId == c[0] } }
    val key = current?.getOrNull(1)
    val canStart = states.any { it.account.role == "owner" }

    BoxWithConstraints(Modifier.fillMaxSize()) {
        // Through LocalDensity, so a display size change (the activity
        // handles it without restarting) lays the panes out again.
        val width = with(LocalDensity.current) { constraints.maxWidth.toDp() }
        val height = with(LocalDensity.current) { constraints.maxHeight.toDp() }
        val panes = when {
            width < 600.dp -> Panes.ONE
            width < 1000.dp -> Panes.TWO
            else -> Panes.THREE
        }
        val landscape = width > height
        val listWidth = maxOf(320.dp, width * 0.42f)
        // Folded shut: the outer screen starts again from the queue; opened
        // up, the inner screen keeps what the outer one showed.
        var last by rememberSaveable { mutableStateOf(panes) }
        LaunchedEffect(panes) {
            if (last != Panes.ONE && panes == Panes.ONE) {
                open = null
                terminal = false
            }
            last = panes
        }

        val home: @Composable (Modifier) -> Unit = { m ->
            Box(m) {
                HomeScreen(hubs, states, onOpen = openSession, onAddHub = { adding = true },
                    onNewSession = if (canStart) ({ creating = true }) else null,
                    selected = if (panes == Panes.ONE) null else open)
            }
        }

        when {
            // Half folded with a session open: the mini terminal.
            posture.tabletop && hub != null && key != null -> {
                val split = with(LocalDensity.current) { posture.hingeTop.toDp() }
                BackHandler { open = null }
                TerminalScreen(hubs, hub, key, onBack = { open = null }, split = split)
            }
            panes == Panes.ONE -> when {
                hub != null && key != null && terminal -> {
                    BackHandler { terminal = false }
                    TerminalScreen(hubs, hub, key, onBack = { terminal = false })
                }
                hub != null && key != null -> {
                    BackHandler { open = null }
                    SessionScreen(hubs, hub, key, onBack = { open = null }, onTerminal = { terminal = true })
                }
                else -> home(Modifier.fillMaxSize())
            }
            // Landscape on the inner screen: the conversation and its terminal.
            panes == Panes.TWO && landscape && hub != null && key != null -> Row(Modifier.fillMaxSize()) {
                BackHandler { open = null }
                Box(Modifier.weight(1f).fillMaxHeight()) { SessionScreen(hubs, hub, key, onBack = { open = null }) }
                VerticalDivider()
                Box(Modifier.weight(1f).fillMaxHeight()) { TerminalScreen(hubs, hub, key, onBack = null) }
            }
            panes == Panes.TWO -> Row(Modifier.fillMaxSize()) {
                home(Modifier.width(listWidth).fillMaxHeight())
                VerticalDivider()
                Box(Modifier.weight(1f).fillMaxHeight()) {
                    when {
                        hub != null && key != null && terminal -> {
                            BackHandler { terminal = false }
                            TerminalScreen(hubs, hub, key, onBack = { terminal = false })
                        }
                        hub != null && key != null -> {
                            BackHandler { open = null }
                            SessionScreen(hubs, hub, key, onBack = null, onTerminal = { terminal = true })
                        }
                        else -> Placeholder()
                    }
                }
            }
            else -> Row(Modifier.fillMaxSize()) {
                home(Modifier.width(360.dp).fillMaxHeight())
                VerticalDivider()
                if (hub != null && key != null) {
                    BackHandler { open = null }
                    Box(Modifier.weight(1f).fillMaxHeight()) { SessionScreen(hubs, hub, key, onBack = null) }
                    VerticalDivider()
                    Box(Modifier.weight(1f).fillMaxHeight()) { TerminalScreen(hubs, hub, key, onBack = null) }
                } else {
                    Box(Modifier.weight(1f).fillMaxHeight()) { Placeholder() }
                }
            }
        }
    }
    if (creating) NewSessionDialog(hubs, states, onDismiss = { creating = false }, onStarted = openSession)
}

@Composable
private fun Placeholder() {
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        Text("选一个会话", color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}
