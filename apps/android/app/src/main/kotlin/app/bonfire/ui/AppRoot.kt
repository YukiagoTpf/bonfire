package app.bonfire.ui

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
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
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.data.Hubs
import app.bonfire.net.KindleLink
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.palette
import app.bonfire.update.Updater
import kotlinx.coroutines.launch

/** How the window is used (docs/architecture.md §5.6): one pane, or the list beside the session. */
private enum class Panes { ONE, TWO, WIDE }

@Composable
fun AppRoot(
    hubs: Hubs, updater: Updater, kindle: KindleLink?, posture: Posture, warp: String?,
    onKindleHandled: () -> Unit, onWarpHandled: () -> Unit,
    home: SessionFilter? = null, onHomeHandled: () -> Unit = {},
) {
    val states by hubs.hubs.collectAsStateWithLifecycle()
    var adding by rememberSaveable { mutableStateOf(false) }
    // The welcome page, when open, and what it starts with picked.
    var creating by rememberSaveable(stateSaver = NewSessionSeed.Saver) { mutableStateOf<NewSessionSeed?>(null) }
    // The open session: "hubId|machine/env/session", and whether its
    // terminal is showing.
    var open by rememberSaveable { mutableStateOf<String?>(null) }
    var terminal by rememberSaveable { mutableStateOf(false) }
    // A session being started, open as "starting|<id>".
    var starting by remember { mutableStateOf<Starting?>(null) }
    val scope = rememberCoroutineScope()
    LaunchedEffect(warp) {
        if (warp == null) return@LaunchedEffect
        open = warp
        terminal = false
        creating = null
        onWarpHandled()
    }
    // From the widget or the tile: the home page, maybe filtered. The list
    // takes the filter, then says it is handled.
    LaunchedEffect(home) {
        if (home == null) return@LaunchedEffect
        open = null
        terminal = false
        creating = null
    }

    if (states.isEmpty() || adding || kindle != null) {
        PairScreen(
            hubs, kindle,
            onDone = { adding = false; onKindleHandled() },
            onCancel = if (states.isEmpty()) null else ({ adding = false; onKindleHandled() }),
        )
        return
    }
    val openSession: OpenSession = { hubId, key -> open = "$hubId|$key"; creating = null; terminal = false }
    // The session's page shows at once; once it runs, its page takes over,
    // unless another was opened meanwhile.
    val begin: (Starting) -> Unit = { st ->
        starting = st
        open = "starting|${st.id}"
        creating = null
        terminal = false
        scope.launch {
            val key = st.run(hubs, scope) ?: return@launch
            if (open == "starting|${st.id}") open = "${st.hubId}|$key"
            if (starting === st) starting = null
        }
    }
    val canStart = states.any { it.account.role == "owner" }

    BoxWithConstraints(Modifier.fillMaxSize()) {
        // Through LocalDensity, so a display size change (the activity
        // handles it without restarting) lays the panes out again.
        val width = with(LocalDensity.current) { constraints.maxWidth.toDp() }
        val panes = when {
            width < 600.dp -> Panes.ONE
            width < 1000.dp -> Panes.TWO
            else -> Panes.WIDE
        }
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
                HomeScreen(hubs, updater, states, onOpen = openSession, onAddHub = { adding = true },
                    onNewSession = if (canStart) ({ creating = it }) else null,
                    selected = if (panes == Panes.ONE) null else open,
                    showFilter = home, onFilterShown = onHomeHandled)
            }
        }

        // A pane shows nothing, a session, or its terminal once asked for.
        // Each frame of a transition draws its own screen, so the page going
        // away keeps its content while the new one comes in.
        val screen = Screen(open, terminal && open != null, creating)
        val detail: @Composable (Screen, (() -> Unit)?) -> Unit = { s, back ->
            val parts = s.open?.split("|", limit = 2)
            val h = parts?.let { c -> states.firstOrNull { it.account.hubId == c[0] } }
            val k = parts?.getOrNull(1)
            when {
                s.creating != null -> {
                    BackHandler { creating = null }
                    NewSessionScreen(hubs, states, s.creating, onBack = { creating = null }, onStart = begin)
                }
                s.open?.startsWith("starting|") == true -> {
                    val st = starting
                    if (st != null && s.open == "starting|${st.id}") {
                        BackHandler { open = null }
                        StartingScreen(st, onBack = back, onClose = { open = null; starting = null })
                    } else {
                        Placeholder()
                    }
                }
                h == null || k == null -> Placeholder()
                s.terminal -> {
                    BackHandler { terminal = false }
                    // Half folded: the terminal above the hinge.
                    val split = if (posture.tabletop) with(LocalDensity.current) { posture.hingeTop.toDp() } else null
                    TerminalScreen(hubs, h, k, onBack = { terminal = false }, split = split)
                }
                else -> {
                    BackHandler { open = null }
                    SessionScreen(
                        hubs, h, k, onBack = back, onTerminal = { terminal = true }, onOpen = { openSession(h.account.hubId, it) },
                        onNewSession = if (h.account.role == "owner") ({ creating = it }) else null,
                    )
                }
            }
        }

        if (panes == Panes.ONE) {
            AnimatedContent(
                targetState = screen,
                transitionSpec = {
                    val forward = targetState.depth > initialState.depth
                    val enter = slideInHorizontally(Motion.smooth()) { if (forward) it / 4 else -it / 10 } + fadeIn(Motion.smooth())
                    val exit = slideOutHorizontally(Motion.smooth()) { if (forward) -it / 10 else it / 4 } + fadeOut(Motion.snappy())
                    (enter togetherWith exit).apply { targetContentZIndex = targetState.depth.toFloat() }
                },
                label = "screen",
            ) { s ->
                if (s.open == null && s.creating == null) home(Modifier.fillMaxSize()) else detail(s) { open = null }
            }
        } else {
            // Unfolded: the sessions on the left, the open one on the right
            // (docs/architecture.md §5.6).
            Row(Modifier.fillMaxSize()) {
                home(Modifier.width(if (panes == Panes.WIDE) 400.dp else listWidth).fillMaxHeight())
                VerticalDivider(color = palette.separator)
                AnimatedContent(
                    targetState = screen,
                    transitionSpec = { fadeIn(Motion.snappy()) togetherWith fadeOut(Motion.snappy()) },
                    modifier = Modifier.weight(1f).fillMaxHeight(),
                    label = "detail",
                ) { s -> detail(s, null) }
            }
        }
    }
}

/**
 * What a pane shows: [open] is "hubId|key", [creating] the welcome page
 * over it; deeper screens have a larger [depth].
 */
private data class Screen(val open: String?, val terminal: Boolean, val creating: NewSessionSeed? = null) {
    val depth get() = (if (open == null) 0 else if (terminal) 2 else 1) + (if (creating != null) 1 else 0)
}

@Composable
private fun Placeholder() {
    Box(Modifier.fillMaxSize().background(palette.page), contentAlignment = Alignment.Center) {
        Text("选一个会话", style = MaterialTheme.typography.bodyMedium, color = palette.textTertiary)
    }
}
