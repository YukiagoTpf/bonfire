package app.bonfire.ui

import androidx.compose.material.icons.rounded.DriveFileRenameOutline
import androidx.compose.material.icons.rounded.Face
import android.os.Build
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.gestures.scrollBy
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.automirrored.rounded.Undo
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.Groups
import androidx.compose.material.icons.rounded.ArrowUpward
import androidx.compose.material.icons.rounded.AutoAwesome
import androidx.compose.material.icons.rounded.Computer
import androidx.compose.material.icons.rounded.ContentCopy
import androidx.compose.material.icons.rounded.MoreHoriz
import androidx.compose.material.icons.rounded.PlayArrow
import androidx.compose.material.icons.rounded.Stop
import androidx.compose.material.icons.rounded.StopCircle
import androidx.compose.material.icons.rounded.Terminal
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.VerticalDivider
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SuggestionChip
import androidx.compose.material3.SuggestionChipDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.data.EnvCaps
import app.bonfire.data.Files
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.OutgoingFile
import app.bonfire.data.SendOutcome
import app.bonfire.data.SessionModel
import app.bonfire.data.blocksSwap
import app.bonfire.data.canRequestFireKeeperSwap
import app.bonfire.data.fireKeeperSwapEnvs
import app.bonfire.data.isFireKeeper
import app.bonfire.data.isImage
import app.bonfire.data.key
import app.bonfire.data.leftAfterSend
import app.bonfire.data.namedFiles
import app.bonfire.data.sameWords
import app.bonfire.data.projectName
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Motion
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import app.bonfire.ui.theme.tint
import bonfire.v1.AgentUsage
import bonfire.v1.Attachment
import bonfire.v1.HostStatus
import bonfire.v1.FireKeeperSwapStatus
import bonfire.v1.Interaction
import bonfire.v1.Item
import bonfire.v1.QueueActionKind
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import bonfire.v1.StepKind
import bonfire.v1.Turn
import bonfire.v1.TurnState
import app.bonfire.data.Placed
import app.bonfire.data.isKeeper
import app.bonfire.data.isLeader
import app.bonfire.data.isWorker
import app.bonfire.data.parentOf
import app.bonfire.data.teamOf
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.material.icons.rounded.Archive
import androidx.compose.material.icons.rounded.Difference
import androidx.compose.material.icons.rounded.GroupOff
import androidx.compose.material.icons.rounded.Notifications
import androidx.compose.material.icons.rounded.NotificationsOff
import androidx.compose.material.icons.rounded.Unarchive
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import java.util.UUID
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** One row of the session page's conversation, top to bottom (docs/layout.md §11.3). */
private sealed interface PageRow {
    val key: String
    val inset: Boolean get() = false

    /** A conversation before a /clear, folded to a line. */
    data class Earlier(val c: Conversation, val open: Boolean) : PageRow {
        override val key get() = "c-" + c.id
    }

    /** Over this conversation, when a /clear began it. */
    data class Title(val c: Conversation) : PageRow {
        override val key get() = "title"
    }

    data class Rule(val before: String, override val inset: Boolean) : PageRow {
        override val key get() = "r-$before"
    }

    data class Head(val th: Thing, val open: Boolean, override val inset: Boolean) : PageRow {
        override val key get() = "h-" + th.id
    }

    /** A turn; [teamWords]: those of the team's turns it starts a run of, as one line on top. */
    data class Body(val t: Turn, override val inset: Boolean, val teamWords: List<String> = emptyList()) : PageRow {
        override val key get() = "t-" + t.turn_id
    }

    data class Leader(val l: Placed) : PageRow {
        override val key get() = "l-" + l.id
    }
}

/** Readable width for the conversation, centred on wide screens. */
private val ReadableWidth = 760.dp

/**
 * A session: its turns, the cards waiting in it, and a box to write to the
 * agent (docs/architecture.md §7.3, §7.4).
 */
@Composable
fun SessionScreen(
    hubs: Hubs, hub: HubState, key: String, onBack: (() -> Unit)?, onTerminal: (() -> Unit)? = null,
    onOpen: (String) -> Unit = {},
    /** Opens the welcome page with this session's machine, project and agent. */
    onNewSession: ((NewSessionSeed) -> Unit)? = null,
) {
    val summary = hub.fleet.session(key)
    val link = hubs.link(hub.account.hubId) ?: return
    val scope = rememberCoroutineScope()
    val ref = remember(key) {
        val p = key.split("/", limit = 3)
        SessionRef(machine_id = p[0], env_id = p.getOrElse(1) { "" }, session_id = p.getOrElse(2) { "" })
    }
    // Opened by the starting page, loaded already (Starting).
    val handed = remember(hub.account.hubId, key) { SessionModel.take(hub.account.hubId, key) }
    val model = remember(hub.account.hubId, key) { handed?.model ?: SessionModel(link, ref, scope) }
    DisposableEffect(model) {
        model.open()
        onDispose { model.close() }
    }
    val view by model.view.collectAsStateWithLifecycle()
    // What is typed, here so that an answer can be quoted into it; kept on
    // the phone until sent, and on the hub for the other devices.
    var draft by remember(hub.account.hubId, key) { mutableStateOf(hubs.draft(hub.account.hubId, key)) }
    LaunchedEffect(draft) { hubs.editDraft(hub.account.hubId, key, draft) }
    // Edited later on another device: go on from there.
    LaunchedEffect(summary?.draft?.edited_at_ms) {
        val t = hubs.draft(hub.account.hubId, key)
        if (t != draft) draft = t
    }
    val cards = ownPendingCards(hub.fleet.pending, key)
    val state = summary?.state ?: SessionState.SESSION_STATE_UNKNOWN
    val ended = summary?.host_status == HostStatus.HOST_STATUS_NOT_RUNNING
    val fireKeeper = summary?.isFireKeeper == true
    val canSwap = fireKeeper && !ended && canRequestFireKeeperSwap(hub.account.role, hub.status) &&
        hub.fleet.fireKeeperSwapEnvs().any { it.machine_id == ref.machine_id && it.env_id == ref.env_id }
    var swapSheet by remember(hub.account.hubId, key) { mutableStateOf(false) }
    var swapSubmitted by remember(hub.account.hubId, key) { mutableStateOf<Pair<FireKeeperSwapStatus?, String>?>(null) }
    val swapStatus = hub.fireKeeperSwap
    val swapPending = swapSubmitted?.takeIf { it.first == swapStatus }?.second
    val p = palette

    // Back in front on this page: what finished meanwhile is seen now.
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) {
        if (state == SessionState.SESSION_STATE_UNREAD) scope.launch { model.markSeen() }
    }
    // Seen while it finishes in front of the user (docs/architecture.md §6.4).
    LaunchedEffect(state) {
        if (state == SessionState.SESSION_STATE_UNREAD) model.markSeen()
        // Stopped without taking what was queued: the transcript would have
        // shown it by now.
        if (state != SessionState.SESSION_STATE_WORKING && view.pending.isNotEmpty()) {
            delay(15_000)
            model.dropPending()
        }
    }
    // The session the pane went on with (a new conversation), if any.
    val continued = summary?.continued_by?.takeIf { it.isNotEmpty() }?.let { "${ref.machine_id}/${ref.env_id}/$it" }
    var menu by remember { mutableStateOf(false) }
    var confirmEnd by remember { mutableStateOf(false) }
    // The page's one line of feedback, above the box: what runs, went through, or failed (docs/ui-polish.md §5).
    val feedback = remember(hub.account.hubId, key) { Feedback() }
    // Its place in a team (docs/layout.md §11.3): a leader's or keeper's own, a worker's leader.
    val hubId = hub.account.hubId
    val here = remember(hub.fleet) { hub.fleet.sessions.values.map { Placed(hubId, it, hub.fleet.machines[it.ref?.machine_id]?.name.orEmpty()) } }
    val me = summary?.let { Placed(hubId, it, hub.fleet.machines[ref.machine_id]?.name.orEmpty()) }
    val team = me?.takeIf { it.isLeader || it.isKeeper }?.let { teamOf(here, it) }.orEmpty()
    val leader = me?.takeIf { it.isWorker }?.let { parentOf(here, it) }
    val now = rememberNow()
    // When the user last looked, as it was on opening: the page marks it seen.
    val seenAt = remember(hubId, key) { summary?.seen_at_ms ?: 0L }
    // A worker's card its leader passed up: answered in the brief.
    val passedUp = me?.s?.escalation?.interaction_id?.takeIf { it.isNotEmpty() }?.let { hub.fleet.interactions[it] }
        ?.takeIf { it.session.key() != key && it.state == bonfire.v1.InteractionState.INTERACTION_STATE_PENDING }
    var teamTab by rememberSaveable(hubId, key) { mutableStateOf(false) }
    val listState = rememberLazyListState()
    // A word to a worker not taken over asks once on this page.
    var speakOk by remember(hubId, key) { mutableStateOf(false) }
    var speakAsk by remember { mutableStateOf(false) }
    var stopping by remember { mutableStateOf(false) }
    var changes by remember { mutableStateOf(false) }
    if (changes) ChangesDialog(model) { changes = false }
    val owner = hub.account.role == "owner"
    fun takeOver() {
        scope.launch {
            val err = hubs.takeOver(hubId, key)
            if (err == null) feedback.done("已接管，它的提问都给你") else feedback.failed("没接管：$err")
        }
    }
    if (stopping && me != null) {
        StopTeamDialog(me, onStop = {
            stopping = false
            scope.launch { hubs.stopTeam(hubId, key)?.let { feedback.failed("队伍没解散：$it") } }
        }, onDismiss = { stopping = false })
    }
    if (speakAsk) {
        SpeakToWorkerDialog(
            onTakeOver = if (owner) ({ speakAsk = false; speakOk = true; takeOver() }) else null,
            onOnce = { speakAsk = false; speakOk = true }, onDismiss = { speakAsk = false },
        )
    }
    // The page could not follow the session: said on the line while it lasts.
    var openNotice by remember(hub.account.hubId, key) { mutableStateOf<Notice?>(null) }
    LaunchedEffect(view.error) {
        val e = view.error
        if (e != null) openNotice = feedback.failed("会话没打开：$e。连上 Firelink 后会自己再试")
        else openNotice?.let { feedback.clear(it) }
    }
    // The terminal and the cards go back to the computer, and herdr there
    // shows this session (docs/architecture.md §8.6).
    // What the session's agent lets the phone do (docs/protocol.md §6.5–6.7).
    val canWrite = hub.account.role == "owner" || hub.account.role == "limited"
    val actions = summary?.let { hub.fleet.actions(it) }.orEmpty()
    // What its environment does: herdr all of it, a plugin what it says (docs/protocol.md §11.11).
    val caps = summary?.let { hub.fleet.caps(it) } ?: EnvCaps.ALL
    // Going back to before one of the user's messages works where the agent offers it, from a device that
    // may write, while it does nothing (docs/protocol.md §6.6). The message comes back into the box. Only
    // Claude puts the code back too.
    val canRewind = "rewind" in actions && !ended && state != SessionState.SESSION_STATE_WORKING && canWrite
    fun rewind(t: Turn, code: Boolean) {
        val n = feedback.working("正在回到这句话之前…")
        scope.launch {
            val first = { s: String -> s.trim().substringBefore('\n') }
            // Later turns with the same words, to tell them apart.
            val skip = model.view.value.turns.count { it.seq_from > t.seq_from && !it.abandoned && first(it.prompt) == first(t.prompt) }
            model.rewind(t, skip, code).fold(
                { r ->
                    draft = if (draft.isEmpty()) t.prompt else draft + "\n" + t.prompt
                    feedback.done("已回到这句话之前，这句话放回输入框了" + if (code && !r.code_restored) "（这一段没有可回退的代码）" else "")
                },
                { e -> feedback.failed("没回到这句话之前：${e.message.orEmpty()}") },
            )
            if (feedback.notice === n) feedback.clear(n)
        }
    }

    // After the agent gave up on a passing error: go on (docs/protocol.md §6.8).
    val canRetry = !ended && caps.send && state != SessionState.SESSION_STATE_WORKING && (hub.account.role == "owner" || hub.account.role == "limited")
    fun retry() = scope.launch {
        feedback.clearOutcome()
        when (val o = model.send("继续")) {
            is SendOutcome.Refused -> feedback.failed("没发出去：${o.message}")
            is SendOutcome.Failed -> feedback.failed(if (o.maybeSent) o.message else "没发出去：${o.message}")
            else -> {}
        }
    }

    // Long press on a queued message: send now, or take it back into the box. local: one the app shows
    // itself (Codex, Pi); Codex and Pi stop what runs to send now.
    fun queue(kind: QueueActionKind, index: Int, text: String, local: Boolean) = scope.launch {
        val withdraw = kind == QueueActionKind.QUEUE_ACTION_KIND_WITHDRAW
        feedback.clearOutcome()
        model.queueAction(kind, index, text).fold(
            { taken ->
                feedback.done(
                    if (withdraw && taken.isNotEmpty()) {
                        draft = if (draft.isEmpty()) taken else draft + "\n" + taken
                        if (local) model.forgetPending(text)
                        "已撤回，放回输入框了"
                    } else if (summary?.agent == "claude") "已交给 agent" else "已中断这一轮，交给 agent 了",
                )
            },
            { e -> feedback.failed((if (withdraw) "没撤回：" else "没交给 agent：") + e.message.orEmpty()) },
        )
    }

    fun returnToComputer() {
        feedback.clearOutcome()
        scope.launch {
            model.returnToComputer().fold(
                { r -> feedback.done("电脑上已切到这个会话" + if (r.handed_back > 0) " · ${r.handed_back} 个问题交回终端" else "") },
                { e -> feedback.failed("没切到电脑上：${e.message.orEmpty()}", retry = ::returnToComputer); Unit },
            )
        }
    }

    val gallery = remember(model) { { pageImages(model.view.value.turns.filterNot { it.abandoned }, model.blobSource.session) } }
    val focus = LocalFocusManager.current
    val keyboard = LocalSoftwareKeyboardController.current
    // The agent's own command works only where it runs in a terminal.
    val resumeCommand = summary?.takeIf { caps.herdr }?.resumeCommand()
    val clipboard = LocalClipboardManager.current
    CompositionLocalProvider(LocalBlobSource provides model.blobSource, LocalGallery provides gallery, LocalFeedback provides feedback) {
    ImageViewerHost {
    Column(Modifier.fillMaxSize().background(p.page).imePadding()) {
        PageHeader(
            title = summary?.displayTitle() ?: ref.session_id,
            onBack = onBack,
            leading = summary?.let { s -> { SessionFace(hub.account.hubId, s, projectName(s), 34.dp) } },
            subtitle = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                    StateDot(state, 7.dp)
                    val loud = state == SessionState.SESSION_STATE_NEEDS_YOU
                    Text(
                        stateLabel(state), style = MaterialTheme.typography.labelSmall,
                        color = if (loud) StatePalette.needsYou.text() else p.textSecondary,
                        fontWeight = if (loud) FontWeight.SemiBold else FontWeight.Normal,
                    )
                    Text(
                        listOfNotNull(me?.let(::roleLabel), summary?.agent?.let(::agentLabel), hub.fleet.machines[ref.machine_id]?.name, summary?.let(::place))
                            .filter { it.isNotBlank() }.joinToString(" · ", prefix = "· "),
                        style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    )
                }
            },
            actions = {
                if (onTerminal != null && !ended && caps.terminal) RoundIcon(Icons.Rounded.Terminal, "打开终端", onTerminal)
                val newSession = onNewSession?.takeIf { caps.start }?.let { open -> summary?.let { s -> { open(s.seed(hub.account.hubId)) } } }
                // Its task emoji, where the hub lets this device (docs/layout.md §5).
                val avatars = LocalAvatarActions.current
                val changeAvatar = avatars?.takeIf { summary != null && hub.account.hubId in LocalAvatarLook.current.editable }
                    ?.let { a -> { a.changeEmoji(hub.account.hubId, key) } }
                val rename = avatars?.takeIf { summary != null && hub.account.hubId in LocalAvatarLook.current.nameable }
                    ?.let { a -> { a.rename(hub.account.hubId, key) } }
                val live = !ended && (caps.focus || caps.files || caps.end)
                if (live || newSession != null || resumeCommand != null || changeAvatar != null || rename != null || canSwap) Box {
                    RoundIcon(Icons.Rounded.MoreHoriz, "更多会话操作", { menu = true })
                    DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                        if (canSwap) DropdownMenuItem(
                            text = { Text("换 agent") },
                            enabled = swapPending == null && !swapStatus?.phase.blocksSwap(),
                            onClick = { menu = false; swapSheet = true },
                        )
                        // A new tab beside this one; this session stays as it is.
                        if (newSession != null) DropdownMenuItem(
                            text = { Text("新建会话") }, leadingIcon = { Icon(Icons.Rounded.Add, null) },
                            onClick = { menu = false; newSession() },
                        )
                        if (changeAvatar != null) DropdownMenuItem(
                            text = { Text("换头像") }, leadingIcon = { Icon(Icons.Rounded.Face, null) },
                            onClick = { menu = false; changeAvatar() },
                        )
                        if (rename != null) DropdownMenuItem(
                            text = { Text("改名字") }, leadingIcon = { Icon(Icons.Rounded.DriveFileRenameOutline, null) },
                            onClick = { menu = false; rename() },
                        )
                        if (!ended && caps.focus) DropdownMenuItem(
                            text = { Text("回到电脑") }, leadingIcon = { Icon(Icons.Rounded.Computer, null) },
                            onClick = { menu = false; returnToComputer() },
                        )
                        // To go on with it in a terminal on the computer (docs/ui-research.md R20).
                        if (resumeCommand != null) DropdownMenuItem(
                            text = { Text("复制恢复命令") }, leadingIcon = { Icon(Icons.Rounded.ContentCopy, null) },
                            onClick = {
                                menu = false
                                clipboard.setText(AnnotatedString(resumeCommand))
                                // Android 13 and later say so themselves (docs/ui-guidelines.md 5.9).
                                if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) feedback.done("已复制恢复命令")
                            },
                        )
                        if (!ended && caps.files) DropdownMenuItem(
                            text = { Text("看改动") }, leadingIcon = { Icon(Icons.Rounded.Difference, null) },
                            onClick = { menu = false; changes = true },
                        )
                        // As the long press on its card (docs/ui-guidelines.md 7.2).
                        if (me != null && canWrite && !me.isWorker) {
                            DropdownMenuItem(
                                text = { Text(if (me.s.muted) "取消静音" else "静音") },
                                leadingIcon = { Icon(if (me.s.muted) Icons.Rounded.Notifications else Icons.Rounded.NotificationsOff, null) },
                                onClick = {
                                    menu = false
                                    scope.launch { hubs.setMuted(hubId, key, !me.s.muted)?.let { feedback.failed("没改成：$it") } }
                                },
                            )
                            val archived = me.s.archived_at_ms > 0
                            DropdownMenuItem(
                                text = { Text(if (archived) "取消归档" else "归档") },
                                leadingIcon = { Icon(if (archived) Icons.Rounded.Unarchive else Icons.Rounded.Archive, null) },
                                onClick = {
                                    menu = false
                                    scope.launch { hubs.archive(hubId, key, !archived)?.let { feedback.failed("没改成：$it") } }
                                },
                            )
                        }
                        // Dangerous, so last and red (docs/ui-guidelines.md 1.5). A leader ends with its team.
                        if (me?.isLeader == true && owner && !ended) DangerMenuItem("解散队伍", Icons.Rounded.GroupOff) {
                            menu = false
                            stopping = true
                        } else if (!ended && caps.end) DangerMenuItem("结束会话", Icons.Rounded.StopCircle, enabled = state != SessionState.SESSION_STATE_WORKING) {
                            menu = false
                            confirmEnd = true
                        }
                    }
                }
            },
        )
        if (fireKeeper && summary != null) {
            FireKeeperSwapNotice(swapStatus, swapPending, Modifier.padding(horizontal = Space.l))
            if (summary.fire_keeper_replaced_agent.isNotEmpty()) {
                Text("接替了 ${fireKeeperAgentName(summary.fire_keeper_replaced_agent)} 的 Fire Keeper",
                    modifier = Modifier.padding(horizontal = Space.l), style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
            }
            summary.fire_keeper_replaces?.let { old ->
                TextButton(onClick = { onOpen(old.key()) }) { Text("看上次的对话") }
            }
            if (ended && swapStatus?.request?.previous?.key() == key) {
                swapStatus.replacement?.let { replacement ->
                    TextButton(onClick = { onOpen(replacement.key()) }) { Text("看新的 Fire Keeper") }
                }
            }
            if (swapSheet && canSwap) {
                FireKeeperSwapSheet(hub, summary, link, onDismiss = { swapSheet = false }, onSubmitted = {
                    swapSubmitted = swapStatus to it
                    swapSheet = false
                })
            }
        }
        if (confirmEnd) {
            fun end(closePane: Boolean) {
                confirmEnd = false
                val n = feedback.working("正在结束会话…")
                scope.launch {
                    val err = model.endSession(closePane)
                    if (err == null) feedback.clear(n)
                    else feedback.failed("会话没结束：$err。可以再试，或者在电脑上退出 agent", retry = { confirmEnd = true }, retryLabel = "再结束一次")
                }
            }
            EndSessionDialog(::end, onDismiss = { confirmEnd = false })
        }
        // Unfolded wide enough, the brief and the team stay in a column on the right; else the brief is the
        // top of the conversation (and of the team tab), scrolling away with it, and the team a tab
        // (docs/layout.md §11.3, §11.5).
        BoxWithConstraints(Modifier.weight(1f).fillMaxWidth()) {
        val side = maxWidth >= SideColumnFrom && me != null
        val brief: @Composable (Modifier) -> Unit = { m ->
            if (me != null) BriefHeader(
                me, passedUp?.takeIf { !teamTab || side }, cards.firstOrNull(),
                passedUp?.let { hub.fleet.session(it.session.key())?.agent } ?: me.s.agent, onAnswer = { ix, r -> answerCard(hubs, hubId, ix.id, r) },
                // Its own card is in the conversation: scrolled to, answered there (docs/ui-guidelines.md 0.4, 1.6).
                onSeeBelow = {
                    teamTab = false
                    // Newest at the bottom: the first card is above the later ones, under 窗格里新建了会话.
                    scope.launch { listState.animateScrollToItem((if (continued != null) 1 else 0) + cards.size - 1) }
                },
                modifier = m, hubs = hubs,
            )
        }
        val teamPane: @Composable (Modifier) -> Unit = { m ->
            TeamPane(team, now, null, { onOpen(it.key) }, if (owner && me?.isLeader == true && !ended) ({ stopping = true }) else null, m,
                header = if (side) null else ({ brief(Modifier.padding(bottom = Space.s)) }))
        }
        val showTeam = !side && teamTab && me?.isLeader == true
        Column(Modifier.fillMaxSize()) {
        if (me != null && me.isWorker) {
            WorkerBar(
                me, leader, onLeader = leader?.let { l -> { onOpen(l.key) } }, onTakeOver = if (owner && !ended) ({ takeOver() }) else null,
                modifier = Modifier.padding(horizontal = Space.l, vertical = Space.xs),
            )
        }
        if (!side && me?.isLeader == true) {
            TeamTabs(teamTab, team.size, { teamTab = it }, Modifier.padding(horizontal = Space.l, vertical = Space.xs))
        }
        Row(Modifier.weight(1f).fillMaxWidth()) {
        Box(
            // A tap on the page, off any control, puts the keyboard away.
            Modifier.weight(1f).fillMaxHeight().pointerInput(Unit) { detectTapGestures(onTap = { focus.clearFocus(); keyboard?.hide() }) },
            contentAlignment = Alignment.TopCenter,
        ) {
            if (showTeam) teamPane(Modifier.widthIn(max = ReadableWidth))
            else TurnList(model, listState, view.turns, view.items, view.liveTail, view.hasEarlier, view.loaded, cards, summary?.agent.orEmpty(),
                summary?.queued.orEmpty() + view.pending, summary?.cwd.orEmpty(), onAnswer = { ix, r -> answerCard(hubs, hub.account.hubId, ix.id, r) },
                // Claude's queue shows in its transcript; Codex's and Pi's only in the app (pending). Either is
                // worked where the agent allows.
                hubQueued = summary?.queued.orEmpty().size,
                // The team's queued words: one faint line, not bubbles (docs/layout.md §11.3).
                teamQueued = summary?.team_queued.orEmpty(),
                team = teamTitle(summary?.role), teamNew = teamNewTurn(summary?.attention, view.turns),
                queueActions = if (canWrite) actions.filter { it.startsWith("queue.") }.toSet() else emptySet(),
                onQueue = ::queue,
                onRewind = if (canRewind) { t, code -> rewind(t, code) } else null,
                rewindsCode = "rewind.code" in actions,
                onRetry = if (canRetry) ({ retry() }) else null,
                onQuote = { q -> draft = quote(q) + draft }, onContinued = continued?.let { k -> { onOpen(k) } },
                seenAt = seenAt, now = now,
                waiting = isWaitingOnUser(summary, cards.size),
                leaders = if (me?.isKeeper == true) leadersByTurn(view.turns, team) else emptyMap(), onLeader = { onOpen(it.key) },
                header = if (side || me == null) null else ({ brief(Modifier.padding(bottom = Space.s)) }))
        }
        if (side) {
            VerticalDivider(color = p.separator)
            Column(Modifier.width(SideColumnWidth).fillMaxHeight().padding(top = Space.s)) {
                brief(Modifier.padding(horizontal = Space.l))
                if (me?.isLeader == true) {
                    GroupTitle(if (team.isEmpty()) "队伍" else "队伍 ${team.size}", Modifier.padding(horizontal = Space.l))
                    teamPane(Modifier.weight(1f))
                }
            }
        }
        }
        }
        }
        // The accounts of the session's agent on its computer.
        val usage = summary?.let { s -> hub.fleet.machines[ref.machine_id]?.usage?.firstOrNull { it.agent == s.agent } }
        // How its background tasks can be stopped from here (docs/protocol.md §6.7).
        val taskStop = when {
            !canWrite -> TaskStop.NONE
            "background.stop" in actions -> TaskStop.EACH
            "background.stop_all" in actions -> TaskStop.ALL
            else -> TaskStop.NONE
        }
        Box {
            Composer(model, draft, { draft = it }, working = state == SessionState.SESSION_STATE_WORKING, ended = ended,
                asking = cards.any { it.question != null }, session = summary, usage = usage,
                suggestion = view.suggestion, taskStop = taskStop, focusFirst = handed?.focus == true, caps = caps)
            // A worker not taken over: the first tap on the box asks once (docs/layout.md §11.3).
            if (me != null && me.isWorker && !me.s.taken_over && !speakOk && !ended && canWrite) {
                Box(
                    Modifier.matchParentSize().clickable(onClickLabel = "跟 Worker 说", role = Role.Button) { speakAsk = true },
                )
            }
        }
    }
    }
    }
}

/** From this width of the session's pane the brief and the team stay on the right (docs/layout.md §11.5). */
private val SideColumnFrom = 640.dp
private val SideColumnWidth = 320.dp

/** The files it changed, full screen; back goes from a file to the list, then out. */
@Composable
private fun ChangesDialog(model: SessionModel, onClose: () -> Unit) {
    androidx.compose.ui.window.Dialog(onClose, androidx.compose.ui.window.DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        Column(Modifier.fillMaxSize().background(palette.page).systemBarsPadding()) {
            PageHeader("改动", onBack = onClose)
            ChangesPane(model, Modifier.weight(1f))
        }
    }
}

@Composable
private fun TurnList(
    model: SessionModel,
    listState: LazyListState,
    turns: List<Turn>,
    items: Map<Long, Item>,
    liveTail: String,
    hasEarlier: Boolean,
    loaded: Boolean,
    cards: List<Interaction>,
    agent: String,
    queued: List<String>,
    cwd: String,
    onAnswer: suspend (Interaction, bonfire.v1.Resolution) -> String?,
    /** How many of queued come from the agent's transcript (the hub); the rest are the app's own. */
    hubQueued: Int,
    /** Which of the hub's queued the team sent (SessionSummary.team_queued): one line, not taken back. */
    teamQueued: List<Int> = emptyList(),
    /** The title of a thing the team began (teamTitle). */
    team: String = "",
    /** The team's turn the hub counted as new progress (teamNewTurn). */
    teamNew: String = "",
    queueActions: Set<String>,
    onQueue: (kind: QueueActionKind, index: Int, text: String, local: Boolean) -> Unit,
    onRewind: ((Turn, Boolean) -> Unit)?,
    rewindsCode: Boolean,
    onRetry: (() -> Unit)?,
    onQuote: (String) -> Unit,
    onContinued: (() -> Unit)?,
    /** When the user last looked, for "新"; 0 when not known. */
    seenAt: Long = 0,
    now: Long = System.currentTimeMillis(),
    /** Waiting on the user: no live activity spinner (docs/ui-guidelines.md 9.7). */
    waiting: Boolean = false,
    /** A keeper's leaders, by the turn each shows after (docs/layout.md §11.3). */
    leaders: Map<String, List<Placed>> = emptyMap(),
    onLeader: (Placed) -> Unit = {},
    /** At the very top, scrolling away with the conversation: the brief (docs/layout.md §11.3). */
    header: (@Composable () -> Unit)? = null,
) {
    val open = remember { mutableStateMapOf<String, Boolean>() }
    // Things and earlier conversations opened or folded by hand, kept while the page is open; the last two things
    // start open, so what the user just read and answered stays whole (docs/layout.md §11.3).
    val unfolded = remember { mutableStateMapOf<String, Boolean>() }
    val convOpen = remember { mutableStateMapOf<String, Boolean>() }
    // Turns the conversation went back past are no longer in it (docs/protocol.md §6.6).
    val conversations = remember(turns) { conversations(turns.filterNot { isUnchanged(it) || it.abandoned }) }
    // Until the turn ends: the session's state may change before the words
    // reach the transcript, and the hub clears them once they have.
    val live = liveTail.isNotBlank() && turns.lastOrNull()?.state == TurnState.TURN_STATE_RUNNING
    // Follow new content while the user is at the bottom: the list keeps its
    // first visible item in place, so anything added below it would stay
    // out of view.
    var follow by remember { mutableStateOf(true) }
    LaunchedEffect(listState) {
        snapshotFlow { listState.isScrollInProgress }.collect { moving ->
            if (!moving) follow = listState.firstVisibleItemIndex == 0 && listState.firstVisibleItemScrollOffset < 48
        }
    }
    // The user's queued messages, by where they are in queued; the team's as one line where its first one is.
    val q = remember(queued, hubQueued, teamQueued) { queue(queued, hubQueued, teamQueued) }
    val queueRows = q.mine.size + if (q.team > 0) 1 else 0
    val bottom = (if (onContinued != null) "continued" else null)
        ?: cards.lastOrNull()?.id ?: queued.lastOrNull()?.let { "q${queued.size}" } ?: turns.lastOrNull()?.turn_id
    LaunchedEffect(bottom) { if (follow) listState.scrollToItem(0) }
    // The page top to bottom, then laid out from the bottom.
    val rows = buildList {
        fun things(c: Conversation, inset: Boolean) {
            c.things.forEachIndexed { i, th ->
                if (i > 0) add(PageRow.Rule(th.id, inset))
                val isOpen = isThingOpen(th.id, conversations, unfolded)
                add(PageRow.Head(th, isOpen, inset))
                if (isOpen) {
                    val words = teamWords(th)
                    th.turns.forEach { add(PageRow.Body(it, inset, words[it.turn_id].orEmpty())) }
                }
                th.turns.flatMap { leaders[it.turn_id].orEmpty() }.forEach { add(PageRow.Leader(it)) }
            }
        }
        conversations.dropLast(1).forEach { c ->
            val isOpen = convOpen[c.id] == true
            add(PageRow.Earlier(c, isOpen))
            if (isOpen) things(c, inset = true)
        }
        conversations.lastOrNull()?.let { c ->
            if (c.afterBoundary) add(PageRow.Title(c))
            things(c, inset = false)
        }
    }
    val lastTurn = turns.lastOrNull()?.turn_id
    // A line just opened: what opened pushes it up in a list laid out from the bottom, so it goes to the top.
    // Its key, and a count so that the same line can ask again.
    var reveal by remember { mutableStateOf<Pair<String, Int>?>(null) }
    LaunchedEffect(reveal) {
        val k = reveal?.first ?: return@LaunchedEffect
        val at = rows.indexOfFirst { it.key == k }.takeIf { it >= 0 } ?: return@LaunchedEffect
        val index = (if (onContinued != null) 1 else 0) + cards.size + queueRows + rows.size - 1 - at
        listState.scrollToItem(index)
        // Offsets run from the bottom; the line's top goes to the top of the list, as far as it scrolls. Kept
        // there while what opened takes its height (answers, chips), up to half a second: the list holds its
        // bottom, so that growth would push the line back up.
        val until = System.nanoTime() + 500_000_000L
        while (System.nanoTime() < until) {
            val info = listState.layoutInfo
            val item = info.visibleItemsInfo.firstOrNull { it.index == index }
            if (item == null) listState.scrollToItem(index) else {
                val by = item.offset - (info.viewportEndOffset - info.afterContentPadding - item.size)
                if (by != 0) listState.scrollBy(by.toFloat())
            }
            withFrameNanos {}
        }
    }
    // Newest at the bottom: the list is reversed, so index 0 is the bottom.
    LazyColumn(
        state = listState, reverseLayout = true,
        modifier = Modifier.widthIn(max = ReadableWidth).fillMaxSize(),
        contentPadding = PaddingValues(horizontal = Space.xl, vertical = Space.l),
        verticalArrangement = Arrangement.spacedBy(Space.m, Alignment.Bottom),
    ) {
        if (onContinued != null) item(key = "continued") {
            Box(Modifier.fillMaxWidth().padding(top = Space.m), contentAlignment = Alignment.Center) {
                TextButton(onContinued) {
                    Text("窗格里新建了会话")
                    Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, Modifier.size(18.dp))
                }
            }
        }
        items(cards.reversed(), key = { "ix-" + it.id }) { ix ->
            Box(Modifier.animateItem(fadeInSpec = Motion.smooth(), placementSpec = Motion.smooth(), fadeOutSpec = Motion.snappy()).padding(top = Space.m)) {
                InteractionPanel(ix, agent) { r -> onAnswer(ix, r) }
            }
        }
        // Typed while it works: waiting in the agent's queue (docs/protocol.md §6.5, ui-guidelines 8.13).
        fun mine(from: Int, to: Int) = items((from until to).toList().asReversed(), key = { "q-" + q.mine[it].index }) { pos ->
            val (i, text) = q.mine[pos]
            val local = i >= hubQueued
            val index = if (local) i - hubQueued else i
            val note = queuedLabel(pos, q.mine.size)
            if (queueActions.isNotEmpty()) {
                QueuedBubble(text, note, queueActions, { kind -> onQueue(kind, index, text, local) }, Modifier.animateItem().padding(top = Space.m))
            } else {
                Bubble(text, note = note, queued = true, modifier = Modifier.animateItem().padding(top = Space.m))
            }
        }
        // Bottom up: the user's after the team's line, the line where the team's first one is in the queue (a
        // faint line, nothing to send or take back, docs/layout.md §11.3), then the user's before it.
        mine(q.teamAt, q.mine.size)
        if (q.team > 0) item(key = "q-team") {
            TeamQueuedLine(q.team, Modifier.animateItem().padding(top = Space.m))
        }
        mine(0, q.teamAt)
        items(rows.asReversed(), key = { it.key }) { r ->
            // One level in for an earlier conversation's things (docs/ui-guidelines.md 7.6).
            val m = Modifier.animateItem().padding(start = if (r.inset) Space.l else 0.dp)
            when (r) {
                is PageRow.Earlier -> ConversationLine(r.c, r.open, { convOpen[r.c.id] = !r.open; if (!r.open) reveal = r.key to (reveal?.second ?: 0) + 1 }, m, team)
                is PageRow.Title -> GroupTitle(conversationTitle(r.c), m.padding(bottom = Space.xs))
                // Between two things, a thin rule with about 12 above and below (docs/ui-guidelines.md 2.4).
                is PageRow.Rule -> HorizontalDivider(m.padding(vertical = Space.xs), color = palette.separator)
                is PageRow.Head -> ThingRow(r.th, r.open, seenAt, { unfolded[r.th.id] = !r.open; if (!r.open) reveal = r.key to (reveal?.second ?: 0) + 1 }, m, team, teamNew)
                is PageRow.Leader -> LeaderInChat(r.l, now, { onLeader(r.l) }, m)
                is PageRow.Body -> Box(m.padding(top = Space.xs, bottom = Space.s)) {
                    val t = r.t
                    // What it writes now goes with the turn under way.
                    val tail = if (live && t.turn_id == lastTurn) liveTail else ""
                    TurnView(t, cwd, items, open, model::loadItems, onQuote, tail, onRetry = if (t.turn_id == lastTurn) onRetry else null,
                        teamWords = r.teamWords, waiting = waiting) { text, note, files ->
                        if (note == null && onRewind != null) PromptBubble(text, files, rewindsCode) { code -> onRewind(t, code) } else Bubble(text, note, files)
                    }
                }
            }
        }
        item(key = "top") {
            when {
                !loaded -> Box(Modifier.fillMaxWidth().padding(Space.xxl), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator(Modifier.size(24.dp), strokeWidth = 2.dp, color = palette.textTertiary)
                }
                hasEarlier && turns.isNotEmpty() -> {
                    LaunchedEffect(turns.firstOrNull()?.turn_id) { model.loadEarlier() }
                    Box(Modifier.fillMaxWidth().padding(Space.m), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = palette.textTertiary)
                    }
                }
            }
        }
        // Last in the reversed list: above everything, the first thing on the page.
        if (header != null) item(key = "brief") { header() }
    }
}

/**
 * What you said, on the right, with the files sent with it. A note under it
 * says when it is not a plain prompt: still queued (dashed and faint), or
 * taken in mid-turn.
 */
@Composable
internal fun Bubble(
    text: String, note: String? = null, attachments: List<Attachment> = emptyList(), modifier: Modifier = Modifier,
    queued: Boolean = false,
    // With a menu, a long press opens it rather than selecting text.
    menu: (@Composable (open: Boolean, close: () -> Unit) -> Unit)? = null,
) {
    val p = palette
    val waiting = queued
    Column(modifier.fillMaxWidth().padding(start = 48.dp), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(Space.xs)) {
        if (attachments.isNotEmpty()) AttachmentList(attachments)
        if (text.isNotBlank()) {
            val look = Modifier.clip(RoundedCornerShape(Radius.bubble)).background(p.bubble)
                .then(if (waiting) Modifier.dashedBorder(p.textTertiary, Radius.bubble) else Modifier)
            val body = @Composable { m: Modifier ->
                Text(
                    text, style = MaterialTheme.typography.bodyLarge, maxLines = 30, overflow = TextOverflow.Ellipsis,
                    color = if (waiting) p.textSecondary else p.text,
                    modifier = m.then(look).padding(horizontal = Space.l, vertical = Space.m),
                )
            }
            if (menu == null) {
                SelectionContainer { body(Modifier) }
            } else {
                var open by remember { mutableStateOf(false) }
                Box {
                    body(Modifier.pointerInput(Unit) { detectTapGestures(onLongPress = { open = true }) })
                    menu(open) { open = false }
                }
            }
        }
        if (note != null) Text(note, style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
    }
}

/**
 * The user's message: a long press goes back to before it (docs/protocol.md §6.6). withCode: the agent can
 * put the code back too (Claude).
 */
@Composable
private fun PromptBubble(text: String, attachments: List<Attachment>, withCode: Boolean, onRewind: (code: Boolean) -> Unit) {
    val clipboard = LocalClipboardManager.current
    val haptics = LocalHapticFeedback.current
    Bubble(text, attachments = attachments) { open, close ->
        LaunchedEffect(open) { if (open) haptics.performHapticFeedback(HapticFeedbackType.LongPress) }
        DropdownMenu(open, onDismissRequest = close) {
            if (withCode) {
                Text(
                    "从这里重来", style = MaterialTheme.typography.labelMedium, color = palette.textSecondary,
                    modifier = Modifier.padding(horizontal = Space.l, vertical = Space.s),
                )
                DropdownMenuItem(
                    text = { Text("回退对话和代码") }, leadingIcon = { Icon(Icons.AutoMirrored.Rounded.Undo, null) },
                    onClick = { close(); onRewind(true) },
                )
                DropdownMenuItem(
                    text = { Text("只回退对话") }, leadingIcon = { Icon(Icons.AutoMirrored.Rounded.Undo, null) },
                    onClick = { close(); onRewind(false) },
                )
            } else {
                DropdownMenuItem(
                    text = { Text("从这里重来") }, leadingIcon = { Icon(Icons.AutoMirrored.Rounded.Undo, null) },
                    onClick = { close(); onRewind(false) },
                )
            }
            DropdownMenuItem(
                text = { Text("复制") }, leadingIcon = { Icon(Icons.Rounded.ContentCopy, null) },
                onClick = { close(); clipboard.setText(AnnotatedString(text)) },
            )
        }
    }
}

/** The team's queued messages, as one faint line on the right where the queue is. */
@Composable
private fun TeamQueuedLine(n: Int, modifier: Modifier = Modifier) {
    val p = palette
    Row(
        modifier.fillMaxWidth().semantics(mergeDescendants = true) {},
        horizontalArrangement = Arrangement.spacedBy(Space.s, Alignment.End), verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(Icons.Rounded.Groups, null, tint = p.textTertiary, modifier = Modifier.size(14.dp))
        Text(teamQueuedLine(n), style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
    }
}

/**
 * A queued message: a long press sends it now or takes it back, as far as the agent allows
 * (docs/protocol.md §6.5).
 */
@Composable
private fun QueuedBubble(text: String, note: String, actions: Set<String>, onAction: (QueueActionKind) -> Unit, modifier: Modifier = Modifier) {
    val clipboard = LocalClipboardManager.current
    val haptics = LocalHapticFeedback.current
    Bubble(text, note = note, queued = true, modifier = modifier) { open, close ->
        LaunchedEffect(open) { if (open) haptics.performHapticFeedback(HapticFeedbackType.LongPress) }
        DropdownMenu(open, onDismissRequest = close) {
            if ("queue.send_now" in actions) DropdownMenuItem(
                text = { Text("立即发送") }, leadingIcon = { Icon(Icons.Rounded.ArrowUpward, null) },
                onClick = { close(); onAction(QueueActionKind.QUEUE_ACTION_KIND_SEND_NOW) },
            )
            if ("queue.withdraw" in actions) DropdownMenuItem(
                text = { Text("撤回") }, leadingIcon = { Icon(Icons.AutoMirrored.Rounded.Undo, null) },
                onClick = { close(); onAction(QueueActionKind.QUEUE_ACTION_KIND_WITHDRAW) },
            )
            DropdownMenuItem(
                text = { Text("复制") }, leadingIcon = { Icon(Icons.Rounded.ContentCopy, null) },
                onClick = { close(); clipboard.setText(AnnotatedString(text)) },
            )
        }
    }
}

/** A dashed outline, for things not settled yet. */
private fun Modifier.dashedBorder(color: Color, radius: Dp): Modifier = drawWithContent {
    drawContent()
    val r = radius.toPx()
    drawRoundRect(
        color, style = Stroke(1.dp.toPx(), pathEffect = PathEffect.dashPathEffect(floatArrayOf(4.dp.toPx(), 3.dp.toPx()))),
        cornerRadius = CornerRadius(r, r),
    )
}

/**
 * The box to write to the agent, with the refusals explained. The round key
 * sends; with nothing typed while the agent works it stops the agent.
 */
@Composable
private fun Composer(
    model: SessionModel, text: String, onText: (String) -> Unit, working: Boolean, ended: Boolean,
    // A question card waits: stopping would cancel the question (F17).
    asking: Boolean,
    session: SessionSummary?, usage: AgentUsage?, suggestion: String = "", taskStop: TaskStop = TaskStop.NONE,
    // The starting page's box had the keyboard: this one takes it.
    focusFirst: Boolean = false,
    caps: EnvCaps = EnvCaps.ALL,
    openUsage: Int = 0,
) {
    val p = palette
    val currentText by rememberUpdatedState(text)
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    val keyboard = LocalSoftwareKeyboardController.current
    val focus = LocalFocusManager.current
    var sending by remember { mutableStateOf(false) }
    var resuming by remember { mutableStateOf(false) }
    val feedback = LocalFeedback.current ?: remember { Feedback() }
    var draft by remember { mutableStateOf<Pair<String, String>?>(null) } // draft, clearable
    var confirmStop by remember { mutableStateOf(false) }
    fun interrupt() {
        haptics.performHapticFeedback(HapticFeedbackType.LongPress)
        feedback.clearOutcome()
        scope.launch { model.interrupt()?.let { feedback.failed("没中断：$it") } }
    }
    var msgId by remember { mutableStateOf(UUID.randomUUID().toString()) }
    // The message just sent and when: voice typing still going when send was
    // tapped writes its final words back after the box was cleared (F26).
    var lastSent by remember { mutableStateOf<Pair<String, Long>?>(null) }
    // Files to go with the message, uploading or uploaded.
    val files = remember { mutableStateListOf<OutgoingFile>() }
    val inputFocus = remember { FocusRequester() }
    // The box's text with its cursor: text put in from outside (a suggestion,
    // a draft) leaves the cursor at its end.
    var field by remember { mutableStateOf(TextFieldValue(text, TextRange(text.length))) }
    if (field.text != text) field = TextFieldValue(text, TextRange(text.length))
    LaunchedEffect(Unit) {
        // Not attached yet when the box is not there (an ended session): nothing to focus.
        if (focusFirst && runCatching { inputFocus.requestFocus() }.isSuccess) keyboard?.show()
    }

    fun upload(f: OutgoingFile) {
        f.error = null
        f.progress = 0f
        f.job = scope.launch {
            try {
                f.sent = model.upload(f)
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (e: Exception) {
                f.error = e.message ?: "传不上去"
            }
        }
    }

    fun send(clear: String = "", message: String = text) {
        val typed = text
        sending = true
        feedback.clearOutcome()
        scope.launch {
            when (val r = model.send(message, files.mapNotNull { it.sent }, msgId, clear)) {
                SendOutcome.Sent -> {
                    // Claude's transcript shows its queue; the others' do not.
                    if (working && session?.agent != "claude") model.notePending(message)
                    // What was typed meanwhile stays; the message as voice typing rewrote it goes (F26).
                    onText(leftAfterSend(currentText, typed))
                    lastSent = typed to System.currentTimeMillis()
                    files.clear()
                    msgId = UUID.randomUUID().toString()
                    haptics.performHapticFeedback(HapticFeedbackType.Confirm)
                    // Sent: the keyboard goes; refused or failed it stays, to fix and send again.
                    keyboard?.hide()
                    focus.clearFocus()
                }
                is SendOutcome.Refused -> {
                    if (r.refusal.clearable.isNotEmpty()) draft = r.refusal.draft to r.refusal.clearable
                    feedback.failed("没发出去：" + r.message + if (r.refusal.draft.isNotEmpty() && r.refusal.clearable.isEmpty()) "：「${r.refusal.draft}」" else "")
                    haptics.performHapticFeedback(HapticFeedbackType.Reject)
                }
                is SendOutcome.Failed -> {
                    feedback.failed(if (r.maybeSent) r.message else "没发出去：${r.message}")
                    if (r.maybeSent) msgId = UUID.randomUUID().toString()
                    haptics.performHapticFeedback(HapticFeedbackType.Reject)
                }
            }
            sending = false
        }
    }

    fun resume() {
        val s = session ?: return
        resuming = true
        feedback.clearOutcome()
        scope.launch {
            model.resume(s.cwd, s.launcher, s.workspace_name)?.let { feedback.failed("会话没恢复：$it", retry = ::resume) }
            resuming = false
        }
    }

    val stop = working && caps.interrupt && text.isBlank() && files.isEmpty()
    val canSend = !sending && (text.isNotBlank() || files.isNotEmpty()) && files.all { it.sent != null }
    val keyColor by animateColorAsState(if (stop) p.danger else p.ink, Motion.snappy(), label = "key")
    val keyAlpha by animateFloatAsState(if (stop || canSend || sending) 1f else 0.18f, Motion.snappy(), label = "keyAlpha")

    Column(Modifier.fillMaxWidth().navigationBarsPadding().padding(start = Space.l, end = Space.l, top = Space.xs, bottom = Space.m)) {
        // What the agent suggests sending next, over the bar; a tap puts it in the box to edit and send
        // (docs/ui-polish.md U7, F18, F25).
        val offer = suggestion.takeIf { caps.send && !ended && !working && text.isBlank() && files.isEmpty() && !sending }.orEmpty()
        AnimatedVisibility(offer.isNotEmpty(), enter = expandVertically(Motion.snappy()) + fadeIn(), exit = shrinkVertically(Motion.snappy()) + fadeOut()) {
            Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                SuggestionChip(
                    onClick = {
                        onText(offer)
                        inputFocus.requestFocus()
                        keyboard?.show()
                    },
                    label = { Text(offer, maxLines = 2, overflow = TextOverflow.Ellipsis, textAlign = TextAlign.Center) },
                    icon = { Icon(Icons.Rounded.AutoAwesome, null, modifier = Modifier.size(SuggestionChipDefaults.IconSize)) },
                    shape = CircleShape,
                    modifier = Modifier.widthIn(max = ReadableWidth).padding(bottom = Space.xs),
                )
            }
        }
        FeedbackLine(feedback, Modifier.widthIn(max = ReadableWidth).fillMaxWidth().align(Alignment.CenterHorizontally).padding(bottom = Space.xs))
        if (ended) {
            // The session has ended: run the agent again with the same
            // conversation (docs/features.md §2.2), where its environment can.
            if (caps.start && session?.isFireKeeper != true) Box(
                Modifier.widthIn(max = ReadableWidth).fillMaxWidth().align(Alignment.CenterHorizontally)
                    .heightIn(min = 44.dp).clip(RoundedCornerShape(Radius.panel)).background(p.ink)
                    .clickable(enabled = !resuming && session != null) { resume() },
                contentAlignment = Alignment.Center,
            ) {
                if (resuming) {
                    CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = p.onInk)
                } else {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
                        Icon(Icons.Rounded.PlayArrow, null, tint = p.onInk, modifier = Modifier.size(20.dp))
                        Text("恢复会话", color = p.onInk, fontWeight = FontWeight.SemiBold)
                    }
                }
            }
        } else {
            if (session != null) {
                ControlBar(
                    session, usage, model,
                    Modifier.widthIn(max = ReadableWidth).fillMaxWidth().align(Alignment.CenterHorizontally).padding(bottom = Space.xs),
                    taskStop, canChange = caps.options, openUsage = openUsage,
                )
            }
            // Nothing can be typed here: at most the key that stops the agent (docs/protocol.md §11.11).
            if (!caps.send) {
                if (stop) Row(Modifier.widthIn(max = ReadableWidth).fillMaxWidth().align(Alignment.CenterHorizontally), horizontalArrangement = Arrangement.End) {
                    RoundKey("中断这一轮", { if (asking) confirmStop = true else interrupt() }, p.danger) {
                        Icon(Icons.Rounded.Stop, null, tint = p.onInk, modifier = Modifier.size(22.dp))
                    }
                }
            } else {
                // Typing a slash command: the agent's commands to pick from.
                val slash = text.takeIf { it.startsWith("/") && it.none(Char::isWhitespace) }?.drop(1)
                AnimatedVisibility(caps.commands && slash != null && files.isEmpty() && !sending, enter = expandVertically(Motion.snappy()) + fadeIn(), exit = shrinkVertically(Motion.snappy()) + fadeOut()) {
                    LaunchedEffect(Unit) { model.loadCommands() }
                    CommandPalette(model.commands, slash.orEmpty(), Modifier.widthIn(max = ReadableWidth).fillMaxWidth().padding(bottom = Space.s)) { name ->
                        send(message = "/$name")
                    }
                }
                // Typing "@": the directory's files to pick from.
                val at = AtWord.find(text)?.takeIf { it.range.first == 0 || text[it.range.first - 1].isWhitespace() }
                AnimatedVisibility(caps.files && at != null && !sending, enter = expandVertically(Motion.snappy()) + fadeIn(), exit = shrinkVertically(Motion.snappy()) + fadeOut()) {
                    FilePalette(model, at?.value?.drop(1).orEmpty(), Modifier.widthIn(max = ReadableWidth).fillMaxWidth().padding(bottom = Space.s)) { path ->
                        AtWord.find(text)?.let { m -> onText(text.replaceRange(m.range, "@$path ")) }
                    }
                }
                AnimatedVisibility(files.isNotEmpty(), enter = expandVertically(Motion.snappy()) + fadeIn(), exit = shrinkVertically(Motion.snappy()) + fadeOut()) {
                    OutgoingFiles(
                        files, onRemove = { it.job?.cancel(); files.remove(it) }, onRetry = ::upload,
                        modifier = Modifier.widthIn(max = ReadableWidth).fillMaxWidth().padding(bottom = Space.s),
                    )
                }
                Row(
                    Modifier.widthIn(max = ReadableWidth).fillMaxWidth().align(Alignment.CenterHorizontally),
                    verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(Space.m),
                ) {
                    // Photos, the camera, files.
                    AddFilesKey(enabled = !sending, onPick = { files += it; upload(it) }, onFail = { feedback.failed(it) })
                    // 2 dp above and below: level with the keys, which take 48 dp to hit around 44 to see.
                    Box(
                        Modifier.weight(1f).padding(vertical = Space.xxs).heightIn(min = 44.dp).clip(RoundedCornerShape(Radius.panel)).background(p.card)
                            .padding(horizontal = Space.xl, vertical = Space.m),
                        contentAlignment = Alignment.CenterStart,
                    ) {
                        if (text.isEmpty()) {
                            Text(
                                // While it works, say how it lands (docs/ui-guidelines.md 8.13).
                                if (working) sendWhileWorking(session?.busy_default) else "发给 agent",
                                style = MaterialTheme.typography.bodyLarge, color = p.textTertiary, maxLines = 1, overflow = TextOverflow.Ellipsis,
                            )
                        }
                        // Not disabled while sending: that would take the keyboard away mid-send (F5, F6).
                        BasicTextField(
                            value = field, onValueChange = { v ->
                                val l = lastSent
                                val late = l != null && v.text.isNotEmpty() && System.currentTimeMillis() - l.second < 5000 && sameWords(v.text, l.first)
                                field = if (late) TextFieldValue("") else v
                                onText(field.text)
                            },
                            textStyle = MaterialTheme.typography.bodyLarge.copy(color = p.text),
                            cursorBrush = SolidColor(p.text), maxLines = 8,
                            modifier = Modifier.fillMaxWidth().heightIn(max = 180.dp).focusRequester(inputFocus),
                        )
                    }
                    RoundKey(
                        if (stop) "中断这一轮" else if (working) sendWhileWorking(session?.busy_default) else "发送消息",
                        {
                            if (stop) {
                                if (asking) confirmStop = true else interrupt()
                            } else {
                                send()
                            }
                        },
                        keyColor, Modifier.alpha(keyAlpha), enabled = stop || canSend,
                    ) {
                        when {
                            sending -> CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = p.onInk)
                            stop -> Icon(Icons.Rounded.Stop, null, tint = p.onInk, modifier = Modifier.size(22.dp))
                            else -> Icon(Icons.Rounded.ArrowUpward, null, tint = p.onInk, modifier = Modifier.size(22.dp))
                        }
                    }
                }
            }
        }
        Spacer(Modifier.height(Space.xxs))
    }

    // Stopping is Esc, which also cancels a question waiting on screen.
    if (confirmStop) {
        AlertDialog(
            onDismissRequest = { confirmStop = false },
            title = { Text("中断这一轮？") },
            text = { Text("会取消 " + agentLabel(session?.agent ?: "claude") + " 的提问。要回答，先在上面答完") },
            confirmButton = { DangerButton("中断", { confirmStop = false; interrupt() }) },
            dismissButton = { TextButton(onClick = { confirmStop = false }) { Text("取消") } },
        )
    }

    draft?.let { (d, clearable) ->
        AlertDialog(
            onDismissRequest = { draft = null },
            title = { Text("电脑上有没发出去的字") },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(Space.m)) {
                    Text("输入框里现在是：")
                    Text(d, style = Mono, modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(p.well).padding(Space.m))
                    Text("清空它再发你的消息？")
                }
            },
            confirmButton = { DangerButton("清空并发送", { draft = null; send(clearable) }) },
            dismissButton = { TextButton(onClick = { draft = null }) { Text("取消") } },
        )
    }
}

/** The welcome page's picks for a new session beside this one. */
private fun SessionSummary.seed(hubId: String) = NewSessionSeed(
    hubId = hubId, machineId = ref?.machine_id.orEmpty(), envId = ref?.env_id.orEmpty(),
    cwd = cwd, launcher = launcher, agent = agent,
)

/** An answer quoted at the top of a reply: its start, in 「」. */
private fun quote(answer: String): String {
    val line = answer.lineSequence().map { it.trim().trimStart('#', '>', '-', '*', ' ') }.firstOrNull { it.isNotBlank() }.orEmpty()
    val short = if (line.length > 80) line.take(79) + "…" else line
    return "「$short」\n"
}

/**
 * The images a session page shows, in order: what the user sent, what
 * answers name (once fetched), what the agent sent. The viewer swipes
 * through them (docs/ui-polish.md §4, F4).
 */
fun pageImages(turns: List<Turn>, session: String): List<Attachment> {
    val out = mutableListOf<Attachment>()
    for (t in turns) {
        out += t.prompt_attachments.filter { it.isImage }
        val placed = (t.shared + t.interjection_attachments).filter { it.isImage }.map { it.seq to it }.toMutableList()
        for (s in t.steps) {
            if (s.kind != StepKind.STEP_KIND_TEXT) continue
            for (path in namedFiles(s.text)) Files.named(session, path)?.takeIf { it.isImage }?.let { placed += s.seq_from to it }
        }
        out += placed.sortedBy { it.first }.map { it.second }
    }
    return out.distinctBy { it.blob_id }
}

/** An "@" being typed at the end of the message, and what follows it. */
private val AtWord = Regex("""@[^\s@]*$""")
