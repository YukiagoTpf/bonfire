package app.bonfire.ui

import android.widget.Toast
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.runtime.CompositionLocalProvider
import app.bonfire.data.BlobSource
import app.bonfire.data.askedBy
import app.bonfire.data.escalationFiles
import app.bonfire.data.escalationFilesFrom
import app.bonfire.data.isImage
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Archive
import androidx.compose.material.icons.rounded.ChatBubbleOutline
import androidx.compose.material.icons.rounded.DriveFileRenameOutline
import androidx.compose.material.icons.rounded.Face
import androidx.compose.material.icons.rounded.GroupOff
import androidx.compose.material.icons.rounded.Notifications
import androidx.compose.material.icons.rounded.NotificationsOff
import androidx.compose.material.icons.rounded.StopCircle
import androidx.compose.material.icons.rounded.Unarchive
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import app.bonfire.data.Hubs
import app.bonfire.data.HubState
import app.bonfire.data.KeeperLine
import app.bonfire.data.Placed
import app.bonfire.data.askLine
import app.bonfire.data.attention
import app.bonfire.data.goal
import app.bonfire.data.isKeeper
import app.bonfire.data.isLeader
import app.bonfire.data.isWorker
import app.bonfire.data.key
import app.bonfire.data.nowLine
import app.bonfire.data.waitsOnYou
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import bonfire.v1.Attention
import bonfire.v1.Interaction
import bonfire.v1.SessionState
import kotlinx.coroutines.launch

/*
 * Briefs (docs/layout.md §11): a session as the work it does, in at most
 * three lines, with colour only on the state dot and the left bar of one
 * that waits on you.
 */

/** The state a dot draws for an attention: 等你 red, 工作中 amber, 新进展 green, the rest grey. */
fun Attention.asState(): SessionState = when (this) {
    Attention.ATTENTION_WAITING_ON_YOU -> SessionState.SESSION_STATE_NEEDS_YOU
    Attention.ATTENTION_RUNNING -> SessionState.SESSION_STATE_WORKING
    Attention.ATTENTION_NEW -> SessionState.SESSION_STATE_UNREAD
    else -> SessionState.SESSION_STATE_IDLE
}

/** "Keeper", "Leader", "Worker"; null for one on its own. */
fun roleLabel(p: Placed): String? = when (p.s.role) {
    bonfire.v1.SessionRole.SESSION_ROLE_KEEPER -> "Keeper"
    bonfire.v1.SessionRole.SESSION_ROLE_LEADER -> "Leader"
    bonfire.v1.SessionRole.SESSION_ROLE_WORKER -> "Worker"
    else -> null
}

/** What its dot draws: a worker in its team by its own state, the rest by attention. */
val Placed.dotState: SessionState
    get() = if (attention == Attention.ATTENTION_TEAM) state else attention.asState()

/** Its state in a word: a worker's its own (工作中, 已看), the rest their attention's. */
val Placed.stateWord: String
    get() = when {
        isLeader && s.done_at_ms > 0 -> "熄火"
        attention == Attention.ATTENTION_TEAM -> stateLabel(state)
        else -> attentionLabel(attention)
    }

/** The attention in words (docs/ui-guidelines.md 11.8). */
fun attentionLabel(a: Attention): String = when (a) {
    Attention.ATTENTION_WAITING_ON_YOU -> "等你"
    Attention.ATTENTION_NEW -> "新进展"
    Attention.ATTENTION_RUNNING -> "工作中"
    Attention.ATTENTION_ARCHIVED -> "已归档"
    else -> "安静"
}

/** The card a session waits on you with: its own (not one its leader handles), or the one its escalation passed up. */
fun cardFor(states: List<HubState>, p: Placed): Interaction? {
    val f = states.firstOrNull { it.account.hubId == p.hubId }?.fleet ?: return null
    p.s.escalation?.interaction_id?.takeIf { it.isNotEmpty() }?.let { id -> f.interactions[id]?.let { return it } }
    return f.pending.firstOrNull { it.session.key() == p.key && it.handled_by == null }
}

/** The left bar's width on a card that waits on you. */
private val BAR = 3.dp

/**
 * One brief as a card (docs/layout.md §11.2): the task's face and goal, where
 * it stands or what it asks, and a line of state. [meta] is the third line
 * after the dot, without the state's own word when [meta] says it.
 * [answer] is the card's one button ("回答", "允许"); none when null.
 * [below] goes under the lines: the files a question came with.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun BriefCard(
    p: Placed,
    second: String,
    meta: String,
    modifier: Modifier = Modifier,
    selected: Boolean = false,
    faceSize: Dp = 32.dp,
    answer: @Composable (() -> Unit)? = null,
    below: @Composable (() -> Unit)? = null,
    onClick: () -> Unit,
) {
    val pal = palette
    val a = p.attention
    var menu by remember { mutableStateOf(false) }
    val actions = LocalSessionMenu.current
    Row(
        modifier.fillMaxWidth().height(IntrinsicSize.Min).clip(RoundedCornerShape(Radius.brief))
            .background(if (selected) pal.pressed else pal.card)
            .combinedClickable(
                onClickLabel = "打开会话", onLongClickLabel = if (actions != null) "会话操作" else null,
                onLongClick = if (actions != null) ({ menu = true }) else null, onClick = onClick,
            )
            .semantics(mergeDescendants = true) { stateDescription = p.stateWord },
    ) {
        if (a == Attention.ATTENTION_WAITING_ON_YOU) Box(Modifier.width(BAR).fillMaxHeight().background(StatePalette.needsYou.dot))
        Row(
            Modifier.weight(1f).padding(start = Space.xl - (if (a == Attention.ATTENTION_WAITING_ON_YOU) BAR else 0.dp), end = Space.xl, top = Space.xl, bottom = Space.xl),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.align(Alignment.Top)) {
                SessionFace(p.hubId, p.s, p.project, faceSize)
                if (actions != null) SessionMenu(p, menu, actions) { menu = false }
            }
            Spacer(Modifier.width(Space.l))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
                // Two lines at accessibility sizes (docs/ui-guidelines.md 3.5).
                Text(p.s.goal(), style = MaterialTheme.typography.titleMedium, color = pal.text, maxLines = if (largeText()) 2 else 1, overflow = TextOverflow.Ellipsis)
                if (second.isNotBlank()) {
                    Text(second, style = MaterialTheme.typography.bodyMedium, color = pal.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                MetaLine(p.dotState, meta)
                below?.invoke()
            }
            if (answer != null) {
                Spacer(Modifier.width(Space.m))
                answer()
            }
        }
    }
}

/** The thumbnails' height: small, yet not rounded into a blob by the image's own corners. */
private val FILE_THUMB = 72.dp

/**
 * The files a question for you came with (docs/protocol.md §5.7): images
 * as small thumbnails, the rest as file cards, in a row that scrolls
 * sideways. A tap opens them as on the session page; they are fetched from
 * the machine of files_from. Nothing when there are none.
 */
@Composable
fun EscalationFiles(hubs: Hubs, p: Placed, modifier: Modifier = Modifier) {
    val files = p.escalationFiles
    if (files.isEmpty()) return
    val link = hubs.link(p.hubId) ?: return
    val from = p.escalationFilesFrom
    val src = remember(link, from) { BlobSource(link, from) }
    val images = files.filter { it.isImage }
    CompositionLocalProvider(LocalBlobSource provides src) {
        // Not a lazy row: the brief card measures its height by intrinsics.
        Row(
            modifier.padding(top = Space.s).horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(Space.s), verticalAlignment = Alignment.CenterVertically,
        ) {
            for (a in images) BlobImage(a, FILE_THUMB, set = images)
            // Narrower than in a conversation, its name shortened in the middle, so that the row reads as one that goes on.
            for (a in files.filterNot { it.isImage }) Box(Modifier.widthIn(max = 200.dp)) { FileCard(a) }
        }
    }
}

/** "来自 Leader <名字> ›" on a keeper's question: opens that leader. */
@Composable
private fun AskedBy(leader: Placed, onClick: () -> Unit) {
    val pal = palette
    val name = leader.s.displayTitle()
    Row(
        Modifier.minimumInteractiveComponentSize().clickable(onClickLabel = "打开 Leader $name", onClick = onClick),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text("来自 Leader $name", style = MaterialTheme.typography.bodySmall, color = pal.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f, fill = false))
        Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = pal.textTertiary, modifier = Modifier.size(16.dp))
    }
}

/** A state dot and a short line after it. */
@Composable
fun MetaLine(state: SessionState, text: String, modifier: Modifier = Modifier) {
    Row(modifier, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s)) {
        StateDot(state, 7.dp)
        Text(text, style = MaterialTheme.typography.bodySmall, color = palette.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

/** A leader's team in a few words: "4 个 Worker · 1 个出错"; "" when not known. */
fun teamLine(p: Placed): String {
    val t = p.s.team ?: return ""
    if (t.workers == 0) return ""
    return listOfNotNull("${t.workers} 个 Worker", if (t.failed > 0) "${t.failed} 个出错" else null).joinToString(" · ")
}

/** The second line of a brief: what it asks when it waits on you, else where it stands. */
fun secondLine(p: Placed, card: Interaction?): String =
    if (p.waitsOnYou) p.askLine(card, ::askText).ifEmpty { preview(p.s.nowLine()) } else preview(p.s.nowLine())

/** A card in one line for a brief: a command to run as "要运行 …", else the card's own words. */
fun askText(ix: Interaction): String {
    val perm = ix.permission ?: return cardText(ix)
    return if (perm.tool_name == "Bash" && perm.summary.isNotBlank()) "要运行 ${perm.summary}" else cardText(ix)
}

/** The third line: the state in a word (when [withState]), [extra], and when it last moved. */
fun metaLine(p: Placed, now: Long, extra: String = "", withState: Boolean = true): String =
    listOfNotNull(
        p.stateWord.takeIf { withState },
        extra.takeIf { it.isNotBlank() },
        ago(p.s.updated_at_ms, now).takeIf { it.isNotBlank() },
    ).joinToString(" · ")

/**
 * The card's one button: 允许 a permission at once (once), else 回答 on
 * the session page, where the question is whole.
 */
@Composable
fun AnswerButton(hubs: Hubs, p: Placed, card: Interaction, onOpen: () -> Unit) {
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    var busy by remember(card.id) { mutableStateOf(false) }
    // What cannot be undone or cannot be allowed once is answered on the session page (docs/ui-guidelines.md 6.4).
    val allow = allowsOnceAway(card)
    Capsule(
        if (allow) "允许" else "回答",
        onClick = {
            if (!allow) { onOpen(); return@Capsule }
            val r = quickAnswers(card).firstOrNull() ?: run { onOpen(); return@Capsule }
            busy = true
            scope.launch {
                answerCard(hubs, p.hubId, card.id, r.resolution)?.let { Toast.makeText(context, "没允许成：$it", Toast.LENGTH_LONG).show() }
                busy = false
            }
        },
        busy = busy,
        description = if (allow) "允许「${p.s.goal()}」运行" else "回答「${p.s.goal()}」",
    )
}

/**
 * The keepers as one card (docs/layout.md §11.2), a row each: the
 * project's face, "<项目> Keeper", its state and leaders, its last words,
 * and the faces of the leaders at it.
 */
@Composable
fun KeeperPanel(
    lines: List<KeeperLine>, now: Long, selected: String?, onOpen: (Placed) -> Unit, modifier: Modifier = Modifier, hubs: Hubs? = null,
    where: (Placed) -> String? = { null },
) {
    Column(modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.brief)).background(palette.card)) {
        lines.forEachIndexed { i, k ->
            if (i > 0) Hairline(start = Space.xl + 40.dp + Space.l)
            KeeperRow(k, hubs, where(k.keeper), selected = selected == k.keeper.id, onOpenLeader = onOpen) { onOpen(k.keeper) }
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun KeeperRow(k: KeeperLine, hubs: Hubs?, where: String?, selected: Boolean, onOpenLeader: (Placed) -> Unit, onClick: () -> Unit) {
    val pal = palette
    val p = k.keeper
    var menu by remember { mutableStateOf(false) }
    val actions = LocalSessionMenu.current
    val state = when {
        k.waiting -> Attention.ATTENTION_WAITING_ON_YOU
        k.busy -> Attention.ATTENTION_RUNNING
        else -> Attention.ATTENTION_QUIET
    }
    val status = listOfNotNull(
        when (state) {
            Attention.ATTENTION_WAITING_ON_YOU -> "等你"
            Attention.ATTENTION_RUNNING -> if (k.working == 0) "工作中" else null
            else -> "空闲"
        },
        if (k.working > 0) "${k.working} 个 Leader 在干" else null,
    ).joinToString(" · ")
    Row(
        Modifier.fillMaxWidth().background(if (selected) pal.pressed else pal.card)
            .combinedClickable(
                onClickLabel = "打开对话", onLongClickLabel = if (actions != null) "会话操作" else null,
                onLongClick = if (actions != null) ({ menu = true }) else null, onClick = onClick,
            )
            .semantics(mergeDescendants = true) { stateDescription = status }
            .padding(horizontal = Space.xl, vertical = Space.l),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.align(Alignment.Top)) {
            ProjectAvatar(p.project, p.takeIf { it.s.repo_avatar.isNotEmpty() }, 40.dp)
            if (actions != null) SessionMenu(p, menu, actions) { menu = false }
        }
        Spacer(Modifier.width(Space.l))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
            // Which one, where the project has more than one (docs/layout.md §11.2): "· my-mac"; two lines
            // then, so that large text does not cut it off and leave two rows the same.
            Text(listOfNotNull("${p.project} Keeper", where).joinToString(" · "), style = MaterialTheme.typography.titleMedium,
                maxLines = if (where != null) 2 else 1, overflow = TextOverflow.Ellipsis)
            MetaLine(state.asState(), status)
            // What it asks you, when it asks; else its last words.
            val last = p.s.escalation?.text?.trim()?.takeIf { it.isNotEmpty() && p.waitsOnYou } ?: preview(p.s.nowLine())
            if (last.isNotBlank()) Text(last, style = MaterialTheme.typography.bodySmall, color = pal.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
            // A leader's question it passes on: who asked, and the files that came with it.
            p.askedBy(k.leaders)?.let { l -> AskedBy(l) { onOpenLeader(l) } }
            if (hubs != null) EscalationFiles(hubs, p)
        }
        val at = k.leaders.filter { it.state == SessionState.SESSION_STATE_WORKING || it.waitsOnYou }
        if (at.isNotEmpty() && !largeText()) {
            Spacer(Modifier.width(Space.m))
            // By the first lines, not the middle of a row that grew files.
            Row(Modifier.align(Alignment.Top).padding(top = Space.l), horizontalArrangement = Arrangement.spacedBy((-6).dp), verticalAlignment = Alignment.CenterVertically) {
                // The task alone: no persona mark in the corner at this size.
                for (l in at.take(3)) EmojiTile(l.s.emoji, l.project, 24.dp)
                if (at.size > 3) {
                    Box(Modifier.offset(x = 2.dp).size(24.dp).clip(CircleShape).background(pal.chip), contentAlignment = Alignment.Center) {
                        Text("+${at.size - 3}", style = MaterialTheme.typography.labelSmall, color = pal.textSecondary)
                    }
                }
            }
        }
    }
}

/**
 * What can be done to a session from a long press anywhere (docs/layout.md
 * §11.5): mute, archive, rename, change its face, end it (a leader: stop
 * its team). Null entries: not on this device or hub.
 */
@Immutable
class SessionMenuActions(
    val canEdit: (Placed) -> Boolean,
    /** StopTeam, TakeOver, AskKeeper: owner only (docs/protocol.md §5.7). */
    val isOwner: (Placed) -> Boolean,
    val mute: (Placed, Boolean) -> Unit,
    val archive: (Placed, Boolean) -> Unit,
    val end: (Placed) -> Unit,
    val stopTeam: (Placed) -> Unit,
    val canEnd: (Placed) -> Boolean,
    /** 跟 Keeper 说 on a keeper's own hub and machine; null where no hub has keepers. */
    val askKeeper: ((Placed) -> Unit)? = null,
)

val LocalSessionMenu = staticCompositionLocalOf<SessionMenuActions?> { null }

/** The long press menu; the same as the session page's ⋯ (docs/ui-guidelines.md 7.2). */
@Composable
fun SessionMenu(p: Placed, open: Boolean, actions: SessionMenuActions, onDismiss: () -> Unit) {
    val avatars = LocalAvatarActions.current
    val look = LocalAvatarLook.current
    val edit = actions.canEdit(p)
    DropdownMenu(open, onDismissRequest = onDismiss) {
        if (edit && !p.isWorker) {
            val muted = p.s.muted
            DropdownMenuItem(
                text = { Text(if (muted) "取消静音" else "静音") },
                leadingIcon = { Icon(if (muted) Icons.Rounded.Notifications else Icons.Rounded.NotificationsOff, null) },
                onClick = { onDismiss(); actions.mute(p, !muted) },
            )
            val archived = p.s.archived_at_ms > 0
            DropdownMenuItem(
                text = { Text(if (archived) "取消归档" else "归档") },
                leadingIcon = { Icon(if (archived) Icons.Rounded.Unarchive else Icons.Rounded.Archive, null) },
                onClick = { onDismiss(); actions.archive(p, !archived) },
            )
        }
        if (avatars != null && p.hubId in look.nameable) DropdownMenuItem(
            text = { Text("改名字") }, leadingIcon = { Icon(Icons.Rounded.DriveFileRenameOutline, null) },
            onClick = { onDismiss(); avatars.rename(p.hubId, p.key) },
        )
        if (p.isKeeper && !p.ended && actions.askKeeper != null && actions.isOwner(p)) DropdownMenuItem(
            text = { Text("跟 Keeper 说") }, leadingIcon = { Icon(Icons.Rounded.ChatBubbleOutline, null) },
            onClick = { onDismiss(); actions.askKeeper(p) },
        )
        if (avatars != null && p.hubId in look.editable) DropdownMenuItem(
            text = { Text("换头像") }, leadingIcon = { Icon(Icons.Rounded.Face, null) },
            onClick = { onDismiss(); avatars.changeEmoji(p.hubId, p.key) },
        )
        if (p.isLeader && actions.isOwner(p)) {
            DangerMenuItem("解散队伍", Icons.Rounded.GroupOff) { onDismiss(); actions.stopTeam(p) }
        } else if (actions.canEnd(p)) {
            DangerMenuItem("结束会话", Icons.Rounded.StopCircle) { onDismiss(); actions.end(p) }
        }
    }
}

/** Ending a team asks first (docs/ui-guidelines.md 6.1). */
@Composable
fun StopTeamDialog(p: Placed, onStop: () -> Unit, onDismiss: () -> Unit) {
    val workers = p.s.team?.workers ?: 0
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("解散「${p.s.goal()}」的队伍？") },
        text = { Text(if (workers > 0) "结束 Leader 和 $workers 个 Worker，关掉它们的页签。改动留在各自的目录里。" else "结束 Leader，关掉它的页签。改动留在它的目录里。") },
        confirmButton = { DangerButton("解散队伍", onStop) },
        dismissButton = { TextButton(onDismiss) { Text("取消") } },
    )
}

/**
 * The long press menu's actions for every list, with the dialogs that
 * confirm ending (docs/ui-guidelines.md 6.1); what did not go through
 * says so in a toast.
 */
@Composable
fun rememberSessionMenu(hubs: Hubs, states: List<HubState>, onAskKeeper: ((Placed) -> Unit)? = null): SessionMenuActions {
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    var ending by remember { mutableStateOf<Placed?>(null) }
    var stopping by remember { mutableStateOf<Placed?>(null) }
    fun failed(what: String, err: String?) { if (err != null) Toast.makeText(context, "$what：$err", Toast.LENGTH_LONG).show() }
    ending?.let { pl ->
        EndSessionDialog(
            onEnd = { close -> ending = null; scope.launch { failed("会话没结束", hubs.endSession(pl.hubId, pl.key, close)) } },
            onDismiss = { ending = null }, title = pl.s.displayTitle(),
        )
    }
    stopping?.let { pl ->
        StopTeamDialog(pl, onStop = { stopping = null; scope.launch { failed("队伍没解散", hubs.stopTeam(pl.hubId, pl.key)) } }, onDismiss = { stopping = null })
    }
    val current = states
    val ask by rememberUpdatedState(onAskKeeper)
    val canAsk = onAskKeeper != null
    return remember(hubs, current, canAsk) {
        fun role(p: Placed) = current.firstOrNull { it.account.hubId == p.hubId }?.account?.role
        SessionMenuActions(
            canEdit = { p -> !p.stale && role(p).let { it == "owner" || it == "limited" } },
            isOwner = { p -> !p.stale && role(p) == "owner" },
            mute = { p, m -> scope.launch { failed(if (m) "没静音" else "没取消静音", hubs.setMuted(p.hubId, p.key, m)) } },
            archive = { p, a -> scope.launch { failed(if (a) "没归档" else "没取消归档", hubs.archive(p.hubId, p.key, a)) } },
            end = { ending = it },
            stopTeam = { stopping = it },
            canEnd = { p ->
                val h = current.firstOrNull { it.account.hubId == p.hubId }
                h != null && !p.ended && (h.account.role == "owner" || h.account.role == "limited") && h.fleet.caps(p.s).end
            },
            askKeeper = if (canAsk) ({ p -> ask?.invoke(p) }) else null,
        )
    }
}
