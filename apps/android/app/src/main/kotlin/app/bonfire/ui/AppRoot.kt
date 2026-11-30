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
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.width
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.VerticalDivider
import android.widget.Toast
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.data.ApproveLink
import app.bonfire.data.BlobSource
import app.bonfire.data.Demo
import app.bonfire.data.Hubs
import app.bonfire.data.KeeperFrom
import app.bonfire.data.Personas
import app.bonfire.data.Placed
import app.bonfire.data.Projects
import app.bonfire.data.RepoFaces
import app.bonfire.data.SpaceMatch
import app.bonfire.data.Spaces
import app.bonfire.data.canAskKeeper
import app.bonfire.data.matchSpaceForApprove
import app.bonfire.data.placed
import app.bonfire.net.KindleLink
import app.bonfire.net.Pairing
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.palette
import app.bonfire.update.Updater
import bonfire.v1.PairRequest
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** How the window is used (docs/architecture.md §5.6): one pane, or the list beside the session. */
private enum class Panes { ONE, TWO, WIDE }

/** Asked for from outside the app (the widget, the tile): the 现在 tab, from the top. */
enum class HomeLink { NOW, NEEDS_YOU }

@Composable
fun AppRoot(
    hubs: Hubs, updater: Updater, kindle: KindleLink?, posture: Posture, warp: String?,
    onKindleHandled: () -> Unit, onWarpHandled: () -> Unit,
    home: HomeLink? = null, onHomeHandled: () -> Unit = {},
    project: String? = null, onProjectHandled: () -> Unit = {},
    space: String? = null, onSpaceHandled: () -> Unit = {},
    approveLink: ApproveLink? = null, onApproveLinkHandled: () -> Unit = {},
    pairRequest: Pair<String, String>? = null, onPairRequestHandled: () -> Unit = {},
) {
    val real by hubs.hubs.collectAsStateWithLifecycle()
    // Debug builds: the made-up hub instead, for screenshots (data/Demo.kt).
    val demo = remember(
        Demo.on.value, Demo.old.value, Demo.seen.value, Demo.ended.value, Demo.muted.value, Demo.archived.value, Demo.taken.value,
        Demo.unpaired.value, Demo.noComputer.value, Demo.joined.value, Demo.moves.value, Demo.two.value,
    ) { if (Demo.enabled()) Demo.states(System.currentTimeMillis()) else null }
    val allStates = demo ?: real
    val now = rememberNow()
    val rawActiveHubId by hubs.activeHubId.collectAsStateWithLifecycle()
    val activeId = Spaces.resolveActiveHubId(rawActiveHubId, allStates)
    val states = Spaces.scope(allStates, activeId)
    val switcherItems = Spaces.switcher(allStates, activeId, now)
    var adding by rememberSaveable { mutableStateOf(false) }
    // The welcome page, when open, and what it starts with picked.
    var creating by rememberSaveable(stateSaver = NewSessionSeed.Saver) { mutableStateOf<NewSessionSeed?>(null) }
    // The open session: "hubId|machine/env/session", and whether its
    // terminal is showing.
    var open by rememberSaveable { mutableStateOf<String?>(null) }
    var terminal by rememberSaveable { mutableStateOf(false) }
    // A session being started, open as "starting|<id>".
    var starting by remember { mutableStateOf<Starting?>(null) }
    // The tab and the pages opened from it (docs/layout.md §3).
    var nav by rememberSaveable(stateSaver = ListNav.Saver) { mutableStateOf(ListNav()) }
    // Bumped to bring the 现在 tab back to its top.
    var nowToTop by remember { mutableIntStateOf(0) }
    var notifySettings by remember { mutableStateOf(false) }
    if (notifySettings) NotifySettingsDialog(hubs) { notifySettings = false }
    var homeRules by remember { mutableStateOf(false) }
    if (homeRules) HomeRulesDialog(hubs, states) { homeRules = false }
    var updates by remember { mutableStateOf(false) }
    if (updates) UpdateDialog(updater) { updates = false }
    val pins = rememberPins(activeId, migrateLegacy = activeId != null && activeId == allStates.firstOrNull()?.account?.hubId)
    // "+" as 跟 Keeper 说 (docs/layout.md §11.2): open, and where it was opened from (KeeperFrom.encode; "" nowhere).
    var askKeeper by rememberSaveable { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    // Avatars (docs/layout.md §5): the mode set here, the hubs' persona
    // pictures, and the session whose emoji sheet is open ("hubId|key").
    val avatarPrefs = rememberAvatarPrefs()
    var avatarFor by rememberSaveable { mutableStateOf<String?>(null) }
    // The session being named ("hubId|key", docs/protocol.md §5.5).
    var renameFor by rememberSaveable { mutableStateOf<String?>(null) }
    var pairRequestSheet by remember { mutableStateOf<PairRequestSheetTarget?>(null) }
    val look = AvatarLook(
        mode = avatarPrefs.mode,
        personas = states.associate { it.account.hubId to it.fleet.personas },
        editable = states.filter(::canSetEmoji).map { it.account.hubId }.toSet(),
        nameable = states.filter(::canRename).map { it.account.hubId }.toSet(),
    )
    val avatarActions = remember(hubs) {
        AvatarActions(link = hubs::link, changeEmoji = { h, k -> avatarFor = "$h|$k" }, rename = { h, k -> renameFor = "$h|$k" })
    }
    // Pictures no hub names any more go, once every hub's fleet is known.
    val personaIds = allStates.flatMap { h -> h.fleet.personas.values.map { it.image_id } }.toSet()
    val fleetsKnown = allStates.isNotEmpty() && allStates.all { it.fleet.rev > 0 }
    LaunchedEffect(personaIds, fleetsKnown) {
        if (fleetsKnown) withContext(Dispatchers.IO) { Personas.prune(personaIds) }
    }
    // So do repository pictures no session names (docs/protocol.md §5.4).
    val repoFaceIds = allStates.flatMap { h -> h.fleet.sessions.values.map { it.repo_avatar } }.filter { it.isNotEmpty() }.toSet()
    LaunchedEffect(repoFaceIds, fleetsKnown) {
        if (fleetsKnown) withContext(Dispatchers.IO) { RepoFaces.prune(repoFaceIds) }
    }
    val switchSpace: (String) -> Unit = { target ->
        if (target != activeId) {
            hubs.selectHub(target)
            open = null
            terminal = false
            creating = null
            starting = null
            askKeeper = null
            avatarFor = null
            renameFor = null
            pairRequestSheet = null
            nav = nav.root(nav.tab)
        }
    }
    // Tapping a notification (or launcher shortcut) switches space first, then opens its destination.
    LaunchedEffect(warp, space, project, home, approveLink, pairRequest) {
        if (warp == null && space == null && project == null && home == null && approveLink == null && pairRequest == null) return@LaunchedEffect
        val matchedApproveHub = approveLink?.let { (matchSpaceForApprove(it, allStates) as? SpaceMatch.Matched)?.hub?.account?.hubId }
        val targetHub = matchedApproveHub ?: pairRequest?.first ?: space ?: warp?.substringBefore('|')?.takeIf { it.isNotEmpty() && it != warp }
        val knownTarget = targetHub == null || allStates.isEmpty() || allStates.any { it.account.hubId == targetHub }
        if (targetHub != null) {
            if (knownTarget && targetHub != activeId) {
                hubs.selectHub(targetHub)
                nav = nav.root(nav.tab)
                starting = null
                askKeeper = null
                avatarFor = null
                renameFor = null
                pairRequestSheet = null
            }
            onSpaceHandled()
        }
        when {
            approveLink != null -> {
                if (allStates.isNotEmpty()) {
                    adding = false
                    open = null
                    terminal = false
                    creating = null
                    nav = nav.root(Tab.NOW)
                    pairRequestSheet = resolveApproveTarget(approveLink, allStates)
                    onApproveLinkHandled()
                }
                // When unpaired (allStates.isEmpty()), PairScreen below consumes incomingApprove and reports "这台手机没有连这个 Firelink".
            }
            pairRequest != null -> {
                adding = false
                open = null
                terminal = false
                creating = null
                nav = nav.root(Tab.NOW)
                pairRequestSheet = resolvePushPairRequestTarget(pairRequest.first, pairRequest.second, allStates)
                onPairRequestHandled()
            }
            !knownTarget -> {
                onWarpHandled()
                onProjectHandled()
                onHomeHandled()
            }
            warp != null -> {
                open = warp
                terminal = false
                creating = null
                onWarpHandled()
            }
            project != null -> {
                open = null
                terminal = false
                creating = null
                nav = nav.root(Tab.PROJECTS).push(PROJECT + project)
                onProjectHandled()
            }
            home != null -> {
                open = null
                terminal = false
                creating = null
                nav = nav.root(Tab.NOW)
                nowToTop++
                onHomeHandled()
            }
            space != null -> {
                open = null
                terminal = false
                creating = null
                nav = nav.root(Tab.NOW)
            }
        }
    }

    if (allStates.isEmpty() || adding || kindle != null) {
        PairScreen(
            hubs,
            pairedStates = allStates,
            incoming = kindle,
            incomingApprove = approveLink,
            onDone = { adding = false; onKindleHandled(); onApproveLinkHandled() },
            onCancel = if (allStates.isEmpty()) null else ({ adding = false; onKindleHandled() }),
            onApproveHandled = onApproveLinkHandled,
        )
        return
    }
    val openSession: OpenSession = { hubId, key -> open = "$hubId|$key"; creating = null; terminal = false }
    // The session's page shows at once; once it has something to show, its
    // page takes over, unless another was opened meanwhile.
    val begin: (Starting) -> Unit = { st ->
        starting = st
        open = "starting|${st.id}"
        creating = null
        terminal = false
        scope.launch {
            val key = st.run(hubs, scope) ?: return@launch
            if (open == "starting|${st.id}") open = "${st.hubId}|$key"
            // Once faded out: until then the going page draws it, else a blank.
            delay(1_000)
            if (starting === st) starting = null
        }
    }
    val canStart = states.any { it.account.role == "owner" }
    val startNew: ((NewSessionSeed) -> Unit)? = if (canStart) ({ creating = it }) else null
    val anyKeeper = states.any(::canAskKeeper)
    // "+": 跟 Keeper 说 where a hub has keepers, else the welcome page as before.
    val plus: (() -> Unit)? = when {
        anyKeeper -> ({ askKeeper = "" })
        startNew != null -> ({ startNew(NewSessionSeed()) })
        else -> null
    }
    askKeeper?.let { pr ->
        CompositionLocalProvider(LocalAvatarLook provides look) {
            AskKeeperSheet(
                hubs, states, pr.takeIf { it.isNotEmpty() }?.let(KeeperFrom::decode), onDismiss = { askKeeper = null },
                onAsked = { h, k -> askKeeper = null; openSession(h, k) },
                onNewSession = startNew?.let { s -> { askKeeper = null; s(NewSessionSeed()) } },
            )
        }
    }
    pairRequestSheet?.let { targetSheet ->
        PairRequestApprovalSheet(
            target = targetSheet,
            hubs = hubs,
            onDismiss = { pairRequestSheet = null },
            onAnswered = { pairRequestSheet = null },
        )
    }

    val openPairRequestCard: (String, PairRequest, Boolean) -> Unit = { hubId, req, initialLimited ->
        val name = allStates.firstOrNull { it.account.hubId == hubId }?.let(Spaces::spaceName).orEmpty()
        pairRequestSheet = PairRequestSheetTarget.Direct(hubId, name, req, initialLimited)
    }

    // Adding a computer or a device to a hub (docs/protocol.md §9.7).
    val onAddMachine: (String) -> Unit = { nav = nav.push(ADD_MACHINE + it) }
    val onAddDevice: (String) -> Unit = { nav = nav.push(ADD_DEVICE + it) }
    val onScanApprove: () -> Unit = {
        scanQrCode(
            context,
            onScanned = { raw ->
                val approve = Pairing.parseApprove(raw)
                val kindleLink = if (approve == null) Pairing.parse(raw) else null
                pairRequestSheet = when {
                    approve != null -> resolveApproveTarget(approve, allStates).also { target ->
                        if (target is PairRequestSheetTarget.Lookup && target.hubId != activeId) {
                            switchSpace(target.hubId)
                        }
                    }
                    kindleLink != null -> PairRequestSheetTarget.Failed("这是添加 Firelink 的二维码，请在「添加 Firelink」里扫描")
                    else -> PairRequestSheetTarget.Failed("这不是登录请求二维码")
                }
            },
            onFailure = { err -> pairRequestSheet = PairRequestSheetTarget.Failed(err) },
        )
    }
    val actions = ListActions(
        startNew, onNotifySettings = { notifySettings = true }, onUpdates = { updates = true }, onAddHub = { adding = true },
        onAvatars = { nav = nav.push(AVATARS) }, onHomeRules = { homeRules = true },
    )

    // A session's emoji sheet: the pick shows at once and goes back if the hub says no.
    avatarFor?.let { id ->
        val (hubId, key) = id.split("|", limit = 2).let { it[0] to it.getOrElse(1) { "" } }
        val h = states.firstOrNull { it.account.hubId == hubId }
        val s = h?.fleet?.session(key)
        if (h == null || s == null) {
            avatarFor = null
        } else {
            CompositionLocalProvider(LocalAvatarLook provides look, LocalAvatarActions provides avatarActions) {
                EmojiSheet(
                    Placed(hubId, s, h.fleet.machines[s.ref?.machine_id]?.name.orEmpty()),
                    onPick = { e ->
                        avatarFor = null
                        scope.launch {
                            hubs.setEmoji(hubId, key, e)?.let { Toast.makeText(context, "没换成：$it", Toast.LENGTH_LONG).show() }
                        }
                    },
                    onDismiss = { avatarFor = null },
                )
            }
        }
    }

    renameFor?.let { id ->
        val (hubId, key) = id.split("|", limit = 2).let { it[0] to it.getOrElse(1) { "" } }
        val s = states.firstOrNull { it.account.hubId == hubId }?.fleet?.session(key)
        if (s == null) {
            renameFor = null
        } else {
            RenameDialog(
                s,
                onSave = { t ->
                    renameFor = null
                    scope.launch {
                        hubs.setTitle(hubId, key, t)?.let { Toast.makeText(context, "没改成：$it", Toast.LENGTH_LONG).show() }
                    }
                },
                onDismiss = { renameFor = null },
            )
        }
    }

    // Back: out of a page to its tab, then from another tab to 现在. A session open over them goes first (below).
    BackHandler(enabled = nav.top == null && nav.tab != Tab.NOW) { nav = nav.go(Tab.NOW) }
    BackHandler(enabled = nav.top != null) { nav = nav.pop() }

    // A keeper row's 跟 Keeper 说: on its hub and machine (docs/layout.md §11.2).
    val sessionMenu = rememberSessionMenu(hubs, states, onAskKeeper = if (anyKeeper) ({ p -> askKeeper = KeeperFrom.of(p).encode() }) else null)
    CompositionLocalProvider(LocalAvatarLook provides look, LocalAvatarActions provides avatarActions, LocalSessionMenu provides sessionMenu) {
    BoxWithConstraints(Modifier.fillMaxSize()) {
        // Through LocalDensity, so a display size change (the activity
        // handles it without restarting) lays the panes out again.
        val width = with(LocalDensity.current) { constraints.maxWidth.toDp() }
        val panes = when {
            width < 600.dp -> Panes.ONE
            width < 1000.dp -> Panes.TWO
            else -> Panes.WIDE
        }
        // Folded shut: the outer screen starts again from the queue; opened
        // up, the inner screen keeps what the outer one showed.
        var last by rememberSaveable { mutableStateOf(panes) }
        LaunchedEffect(panes) {
            if (last != Panes.ONE && panes == Panes.ONE) {
                open = null
                terminal = false
                nav = nav.root(Tab.NOW)
            }
            last = panes
        }
        val selected = if (panes == Panes.ONE) null else open

        // The list side: a tab, or a page opened from it. Each keeps its
        // scroll and search while another shows.
        val saved = rememberSaveableStateHolder()
        val spaceKey = activeId ?: ""
        val list: @Composable (Modifier) -> Unit = { m ->
            AnimatedContent(
                targetState = spaceKey to nav.screen,
                transitionSpec = {
                    if (initialState.first != targetState.first || targetState.second.tab != initialState.second.tab) {
                        fadeIn(Motion.snappy()) togetherWith fadeOut(Motion.snappy())
                    } else {
                        val forward = targetState.second.depth > initialState.second.depth
                        val enter = slideInHorizontally(Motion.smooth()) { if (forward) it / 4 else -it / 10 } + fadeIn(Motion.smooth())
                        val exit = slideOutHorizontally(Motion.smooth()) { if (forward) -it / 10 else it / 4 } + fadeOut(Motion.snappy())
                        (enter togetherWith exit).apply { targetContentZIndex = targetState.second.depth.toFloat() }
                    }
                },
                modifier = m,
                label = "list",
            ) { (tabSpace, s) ->
                saved.SaveableStateProvider("$tabSpace/${s.tab}/${s.page}") {
                    val page = s.page
                    when {
                        page != null && page.startsWith(BOARD) -> BoardPage(
                            hubs, states, page.removePrefix(BOARD), wide = false, onBack = { nav = nav.pop() }, onOpen = openSession, selected = selected,
                        )
                        page != null && page.startsWith(ADD_MACHINE) -> {
                            val hubId = page.removePrefix(ADD_MACHINE)
                            AddMachinePage(
                                hubs, states, hubId, first = states.firstOrNull { it.account.hubId == hubId }?.fleet?.machines?.isEmpty() == true,
                                onBack = { nav = nav.pop() }, onAskKeeper = if (anyKeeper) ({ askKeeper = "" }) else null,
                                onNewSession = startNew?.let { s -> { m: String -> s(NewSessionSeed(hubId = hubId, machineId = m, envId = "native")) } },
                            )
                        }
                        page != null && page.startsWith(ADD_DEVICE) -> AddDevicePage(hubs, states, page.removePrefix(ADD_DEVICE), onBack = { nav = nav.pop() })
                        page != null && page.startsWith(SETUP) -> {
                            val (hubId, machineId) = page.removePrefix(SETUP).split("|", limit = 2).let { it[0] to it.getOrElse(1) { "" } }
                            SetupPage(states, hubId, machineId, onBack = { nav = nav.pop() })
                        }
                        page == SOLO -> SoloPage(hubs, states, onBack = { nav = nav.pop() }, onOpen = openSession, selected = selected)
                        page == AVATARS -> AvatarsPage(hubs, states, avatarPrefs, onBack = { nav = nav.pop() })
                        page != null && page.startsWith(PROJECT) -> ProjectPage(
                            hubs, states, page.removePrefix(PROJECT), pins, onBack = { nav = nav.pop() }, onOpen = openSession,
                            onNewSession = startNew, selected = selected, onAskKeeper = if (anyKeeper) ({ askKeeper = it.encode() }) else null,
                        )
                        // A project from a machine's page: 跟 Keeper 说 starts on that machine.
                        page != null && page.startsWith(PROJECT_AT) -> {
                            val (hubId, machineId, name) = page.removePrefix(PROJECT_AT).split("|", limit = 3).let { Triple(it[0], it.getOrElse(1) { "" }, it.getOrElse(2) { "" }) }
                            ProjectPage(
                                hubs, states, name, pins, onBack = { nav = nav.pop() }, onOpen = openSession,
                                onNewSession = startNew, selected = selected, onAskKeeper = if (anyKeeper) ({ askKeeper = it.encode() }) else null,
                                from = KeeperFrom(name, hubId, machineId),
                            )
                        }
                        page != null && page.startsWith(MACHINE) -> {
                            val (hubId, machineId) = page.removePrefix(MACHINE).split("|", limit = 2).let { it[0] to it.getOrElse(1) { "" } }
                            MachinePage(
                                hubs, states, hubId, machineId, pins, onBack = { nav = nav.pop() },
                                onProject = { nav = nav.push("$PROJECT_AT$hubId|$machineId|$it") }, onNewSession = startNew,
                                onBoard = { nav = nav.push(BOARD + it) }, onSetup = { nav = nav.push("$SETUP$hubId|$machineId") },
                            )
                        }
                        s.tab == Tab.PROJECTS -> ProjectsScreen(
                            states, pins, onOpen = openSession, onProject = { nav = nav.push(PROJECT + it) }, actions = actions, selected = selected,
                            onReconnect = hubs::reconnect,
                        )
                        s.tab == Tab.MACHINES -> MachinesScreen(
                            hubs, updater, states, onMachine = { h, mId -> nav = nav.push("$MACHINE$h|$mId") }, actions = actions,
                            onBoard = { nav = nav.push(BOARD + it) }, onAddMachine = onAddMachine, onAddDevice = onAddDevice,
                            onScanApprove = onScanApprove,
                        )
                        // Unfolded: the projects as a tree, the session beside it (docs/layout.md §11.5).
                        panes != Panes.ONE -> ProjectTreeScreen(
                            hubs, updater, states, onOpen = openSession, selected = selected, onPlus = plus,
                            onSolo = { nav = nav.push(SOLO) }, onUpdates = { updates = true },
                            onBoard = { nav = nav.push(BOARD + it) }, onAddMachine = onAddMachine,
                            onReconnect = hubs::reconnect, onOpenPairRequest = openPairRequestCard,
                        )
                        else -> NowScreen(
                            hubs, updater, states, onOpen = openSession, selected = selected,
                            onPlus = plus, onAskKeeper = if (anyKeeper) ({ askKeeper = "" }) else null,
                            onSolo = { nav = nav.push(SOLO) },
                            onProjects = { nav = nav.go(Tab.PROJECTS) }, onMachines = { nav = nav.go(Tab.MACHINES) },
                            onUpdates = { updates = true }, toTop = nowToTop,
                            onBoard = { nav = nav.push(BOARD + it) }, onAddMachine = onAddMachine,
                            onOpenPairRequest = openPairRequestCard,
                        )
                    }
                }
            }
        }

        val needsYou = needsYouCount(states, now)
        // A pinned project in the side bar: its page on the 项目 tab.
        val pinned = if (panes == Panes.ONE) emptyList() else {
            val byName = Projects.group(placed(states, now)).associateBy { it.name }
            pins.names.map { name -> PinnedItem(name, byName[name]) }
        }
        val onTab: (Tab) -> Unit = { t ->
            // The tab again: back to its top.
            if (t == nav.tab && nav.top == null && t == Tab.NOW) nowToTop++
            nav = nav.go(t)
        }
        val onPinned: (String) -> Unit = { name -> nav = nav.root(Tab.PROJECTS).push(PROJECT + name) }
        val pinnedOpen = (nav.top?.takeIf { nav.tab == Tab.PROJECTS && it.startsWith(PROJECT) })?.removePrefix(PROJECT)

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
                        StartingScreen(st, onBack = back, onRetry = { begin(st) }, blobs = hubs.link(st.hubId)?.let { BlobSource(it, "") })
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
                    if (initialState.starts(targetState)) {
                        // The same place, not a step back.
                        fadeIn(Motion.smooth()) togetherWith fadeOut(Motion.snappy())
                    } else {
                        val forward = targetState.depth > initialState.depth
                        val enter = slideInHorizontally(Motion.smooth()) { if (forward) it / 4 else -it / 10 } + fadeIn(Motion.smooth())
                        val exit = slideOutHorizontally(Motion.smooth()) { if (forward) -it / 10 else it / 4 } + fadeOut(Motion.snappy())
                        (enter togetherWith exit).apply { targetContentZIndex = targetState.depth.toFloat() }
                    }
                },
                label = "screen",
            ) { s ->
                if (s.open == null && s.creating == null) {
                    // Phones and the outer screen: the tabs at the bottom (docs/layout.md §4).
                    Column(Modifier.fillMaxSize().background(palette.page)) {
                        val showSwitcher = switcherItems.size > 1 && nav.top == null
                        if (showSwitcher) SpaceSwitcher(switcherItems, onSelect = switchSpace)
                        val listModifier = Modifier.weight(1f).consumeWindowInsets(WindowInsets.navigationBars).let {
                            if (showSwitcher) it.consumeWindowInsets(WindowInsets.statusBars) else it
                        }
                        list(listModifier)
                        TabBar(nav.tab, needsYou, onTab)
                    }
                } else {
                    detail(s) { open = null }
                }
            }
        } else {
            // Unfolded: the tabs and pinned projects on the side, the list,
            // and the open session on the right (docs/architecture.md §5.6, docs/layout.md §4).
            Row(Modifier.fillMaxSize().background(palette.page)) {
                if (panes == Panes.WIDE) {
                    SideDrawer(nav.tab, pinnedOpen, needsYou, pinned, onTab, onPinned)
                } else {
                    SideRail(nav.tab, pinnedOpen, needsYou, pinned, onTab, onPinned)
                }
                val board = nav.top?.takeIf { it.startsWith(BOARD) }
                if (board != null) {
                    // A board takes the list's place and the session's: its columns side by side, the open card on the right (docs/layout.md §6).
                    BoardPage(
                        hubs, states, board.removePrefix(BOARD), wide = true, onBack = { nav = nav.pop() }, onOpen = openSession, selected = selected,
                        modifier = Modifier.weight(1f).fillMaxHeight(),
                        detail = if (screen.open != null || screen.creating != null) ({ m -> Box(m) { detail(screen) { open = null } } }) else null,
                    )
                } else {
                val listWidth = if (panes == Panes.WIDE) 400.dp else maxOf(320.dp, (width - RailWidth) * 0.42f)
                Column(Modifier.width(listWidth).fillMaxHeight()) {
                    val showSwitcher = switcherItems.size > 1 && nav.top == null
                    if (showSwitcher) SpaceSwitcher(switcherItems, onSelect = switchSpace)
                    val listModifier = Modifier.weight(1f).fillMaxWidth().let {
                        if (showSwitcher) it.consumeWindowInsets(WindowInsets.statusBars) else it
                    }
                    list(listModifier)
                }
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
    }
}

/** A page on the list side: a project ("p:<name>"), a machine ("m:<hubId>|<machineId>"), the avatar settings. */
private const val PROJECT = "p:"
/** A project seen from a machine's page: "pm:<hubId>|<machineId>|<name>". */
private const val PROJECT_AT = "pm:"
private const val MACHINE = "m:"
private const val AVATARS = "avatars"
private const val SOLO = "solo"
/** A plugin's board: "b:<hubId>|<machine>/<env>". */
private const val BOARD = "b:"
/** Adding a computer or a device to a hub: "am:<hubId>", "ad:<hubId>". */
private const val ADD_MACHINE = "am:"
private const val ADD_DEVICE = "ad:"
/** A computer's checklist: "s:<hubId>|<machineId>". */
private const val SETUP = "s:"

/** What the list side shows; deeper pages have a larger [depth]. */
data class ListScreen(val tab: Tab, val depth: Int, val page: String?)

/**
 * Where the list side is: a tab, and the pages opened from each tab, which
 * stay while another tab shows.
 */
data class ListNav(val tab: Tab = Tab.NOW, val stacks: Map<Tab, List<String>> = emptyMap()) {
    val stack: List<String> get() = stacks[tab].orEmpty()
    val top: String? get() = stack.lastOrNull()
    val screen get() = ListScreen(tab, stack.size, top)

    fun push(page: String) = if (top == page) this else copy(stacks = stacks + (tab to stack + page))
    fun pop() = copy(stacks = stacks + (tab to stack.dropLast(1)))
    /** To a tab as it was left; the tab already showing goes back to its top. */
    fun go(t: Tab) = if (t == tab) copy(stacks = stacks - t) else copy(tab = t)
    /** To a tab's top. */
    fun root(t: Tab) = copy(tab = t, stacks = stacks - t)

    companion object {
        val Saver = androidx.compose.runtime.saveable.listSaver<ListNav, String>(
            save = { n -> listOf(n.tab.name) + n.stacks.flatMap { (t, s) -> s.map { "${t.name}\n$it" } } },
            restore = { l ->
                val tab = Tab.entries.firstOrNull { it.name == l.firstOrNull() } ?: Tab.NOW
                val stacks = l.drop(1).mapNotNull { e ->
                    val (t, page) = e.split("\n", limit = 2).takeIf { it.size == 2 } ?: return@mapNotNull null
                    Tab.entries.firstOrNull { it.name == t }?.let { it to page }
                }.groupBy({ it.first }, { it.second })
                ListNav(tab, stacks)
            },
        )
    }
}

/**
 * What a pane shows: [open] is "hubId|key", [creating] the welcome page
 * over it; deeper screens have a larger [depth].
 */
private data class Screen(val open: String?, val terminal: Boolean, val creating: NewSessionSeed? = null) {
    val depth get() = (if (open == null) 0 else if (terminal) 2 else 1) + (if (creating != null) 1 else 0)

    private val isStarting get() = creating == null && open?.startsWith("starting|") == true

    /** From the welcome page to the page of the session it started, or from that page to the session's own. */
    fun starts(next: Screen) = next.creating == null && !next.terminal && next.open != null &&
        (creating != null && next.isStarting || isStarting && !next.isStarting)
}

@Composable
private fun Placeholder() {
    Box(Modifier.fillMaxSize().background(palette.page), contentAlignment = Alignment.Center) {
        Text("选一个会话", style = MaterialTheme.typography.bodyMedium, color = palette.textTertiary)
    }
}
