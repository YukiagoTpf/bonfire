package app.bonfire.ui

import androidx.compose.foundation.layout.heightIn
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.AddCircleOutline
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.DeleteOutline
import androidx.compose.material.icons.rounded.Image
import androidx.compose.material.icons.rounded.MoreHoriz
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.RadioButton
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import app.bonfire.data.COMMON_EMOJI
import app.bonfire.data.COMMON_FAMILIES
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.Personas
import app.bonfire.data.Placed
import app.bonfire.data.familyName
import app.bonfire.data.validEmoji
import app.bonfire.data.validFamily
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import bonfire.v1.Persona
import kotlinx.coroutines.launch

/*
 * Changing avatars (docs/layout.md §5): a session's task emoji from its
 * sheet, and on the 头像 page the mode this device shows and the persona
 * pictures each hub keeps.
 */

/** The hub capability for session avatars (docs/protocol.md §2.4). */
const val AVATARS_CAP = "avatars"

/** Whether this device may change sessions' emoji on a hub: an owner or limited one, on a hub that keeps them. */
fun canSetEmoji(h: HubState): Boolean =
    (h.account.role == "owner" || h.account.role == "limited") &&
        AVATARS_CAP in (h.status as? LinkStatus.Online)?.welcome?.capabilities.orEmpty()

/**
 * A session's emoji sheet: give it back to the agents (their pick shows on
 * that choice), one of the common ones, or any from the keyboard. A pick
 * closes the sheet; the row shows it at once.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun EmojiSheet(p: Placed, onPick: (String) -> Unit, onDismiss: () -> Unit) {
    val pal = palette
    val s = p.s
    val haptics = LocalHapticFeedback.current
    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    // What it has now: the user's emoji, or "" for the agents' pick. Picking it again changes nothing.
    val current = if (s.emoji_by_user) s.emoji else ""
    fun pick(e: String) {
        if (e == current) return onDismiss()
        haptics.performHapticFeedback(HapticFeedbackType.Confirm)
        onPick(e)
    }
    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = sheet, containerColor = pal.card) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal = Space.xl).padding(bottom = Space.xl),
            verticalArrangement = Arrangement.spacedBy(Space.l),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.l)) {
                SessionFace(p.hubId, s, p.project, 44.dp)
                Column(Modifier.weight(1f)) {
                    Text("换头像", style = MaterialTheme.typography.titleMedium)
                    Text(s.displayTitle(), style = MaterialTheme.typography.bodySmall, color = pal.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
            // The agents' pick: chosen while the user has not picked one.
            val auto = !s.emoji_by_user
            Row(
                Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.control)).background(if (auto) pal.pressed else pal.well)
                    .selectable(auto, role = Role.RadioButton) { pick("") }.padding(horizontal = Space.l, vertical = Space.m),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.l),
            ) {
                if (s.agent_emoji.isNotEmpty()) EmojiTile(s.agent_emoji, p.project, 36.dp) else ProjectAvatar(p.project, p, 36.dp)
                Text("让 agent 挑", style = MaterialTheme.typography.bodyLarge, modifier = Modifier.weight(1f))
                if (auto) Icon(Icons.Rounded.Check, null, tint = pal.text, modifier = Modifier.size(20.dp))
            }
            // Any other, from the keyboard's emoji; up here, where the keyboard leaves it in sight.
            var typed by remember { mutableStateOf("") }
            val candidate = typed.trim()
            val ok = validEmoji(candidate)
            Column(verticalArrangement = Arrangement.spacedBy(Space.xs)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m)) {
                    // The keyboard's done key, or the check beside the field (docs/ui-guidelines.md 1.1).
                    WellField(typed, { typed = it }, "用键盘输入其它 emoji", Modifier.weight(1f), onDone = { if (ok) pick(candidate) })
                    IconButton({ pick(candidate) }, enabled = ok) { Icon(Icons.Rounded.Check, "用这个 emoji", tint = if (ok) pal.text else pal.textTertiary) }
                }
                if (candidate.isNotEmpty() && !ok) {
                    Text("只能是一个 emoji", style = MaterialTheme.typography.bodySmall, color = pal.textSecondary,
                        modifier = Modifier.padding(start = Space.xs))
                }
            }
            val mine = s.emoji.takeIf { s.emoji_by_user && it.isNotEmpty() }
            val choices = listOfNotNull(mine?.takeIf { it !in COMMON_EMOJI }) + COMMON_EMOJI
            // Eight across on a phone; more on a wide sheet, so that cells stay finger-sized.
            BoxWithConstraints(Modifier.fillMaxWidth()) {
                val columns = (maxWidth / EmojiCellWidth).toInt().coerceAtLeast(8)
                Column(verticalArrangement = Arrangement.spacedBy(Space.xs)) {
                    for (row in choices.chunked(columns)) {
                        Row(horizontalArrangement = Arrangement.spacedBy(Space.xs)) {
                            for (e in row) EmojiCell(e, selected = e == mine, Modifier.weight(1f)) { pick(e) }
                            repeat(columns - row.size) { Spacer(Modifier.weight(1f)) }
                        }
                    }
                }
            }
        }
    }
}

/** How wide an emoji's cell is at most before the sheet fits another column. */
private val EmojiCellWidth = 56.dp

@Composable
private fun EmojiCell(emoji: String, selected: Boolean, modifier: Modifier = Modifier, onClick: () -> Unit) {
    val p = palette
    val shape = RoundedCornerShape(Radius.control)
    EmojiGlyph(
        emoji, 26.dp,
        modifier.aspectRatio(1f).clip(shape).background(if (selected) p.pressed else Color.Transparent)
            .then(if (selected) Modifier.border(1.5.dp, p.text, shape) else Modifier).clickable(onClick = onClick),
    )
}

/** An emoji at a size in dp, whatever the font scale: it is a picture. */
@Composable
private fun EmojiGlyph(emoji: String, size: Dp, modifier: Modifier) {
    val sp = with(LocalDensity.current) { size.toSp() }
    Box(modifier, contentAlignment = Alignment.Center) {
        Text(emoji, style = TextStyle(fontSize = sp, lineHeight = sp), textAlign = TextAlign.Center)
    }
}

/**
 * The 头像 page (docs/layout.md §5): which picture leads on this device,
 * and each hub's persona pictures. Owner devices import, change and delete
 * them; the others see them.
 */
@Composable
fun AvatarsPage(hubs: Hubs, states: List<HubState>, prefs: AvatarPrefs, onBack: (() -> Unit)?) {
    val p = palette
    val now = rememberNow()
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val snackbar = remember { SnackbarHostState() }
    // The picture being picked for: "hubId\nfamily"; kept while the picker is open.
    var importing by rememberSaveable { mutableStateOf<String?>(null) }
    // Uploads and deletions under way, by "hubId\nfamily".
    val busy = remember { mutableStateMapOf<String, Boolean>() }
    var deleting by remember { mutableStateOf<Pair<HubState, String>?>(null) }
    // A hub to add another family to.
    var naming by remember { mutableStateOf<HubState?>(null) }

    fun run(hubId: String, family: String, what: suspend () -> Unit) {
        val k = "$hubId\n$family"
        busy[k] = true
        scope.launch {
            val r = runCatching { what() }
            busy.remove(k)
            r.exceptionOrNull()?.let { snackbar.showSnackbar(it.message ?: "人设图没改成，再试一次") }
        }
    }
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.PickVisualMedia()) { uri ->
        val target = importing?.split("\n", limit = 2)
        importing = null
        if (uri == null || target == null || target.size < 2) return@rememberLauncherForActivityResult
        val (hubId, family) = target
        val link = hubs.link(hubId) ?: return@rememberLauncherForActivityResult
        run(hubId, family) { Personas.upload(context, link, family, uri) }
    }
    fun pick(hubId: String, family: String) {
        importing = "$hubId\n$family"
        picker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly))
    }

    deleting?.let { (h, family) ->
        AlertDialog(
            onDismissRequest = { deleting = null },
            title = { Text("删除 ${familyName(family)} 的人设图？") },
            text = { Text("会删除 Firelink 上的图，连着它的设备都不再显示。") },
            confirmButton = {
                DangerButton("删除图片", {
                    deleting = null
                    hubs.link(h.account.hubId)?.let { link -> run(h.account.hubId, family) { Personas.delete(link, family) } }
                })
            },
            dismissButton = { TextButton(onClick = { deleting = null }) { Text("取消") } },
        )
    }
    naming?.let { h ->
        var name by remember { mutableStateOf("") }
        val family = name.trim().lowercase()
        AlertDialog(
            onDismissRequest = { naming = null },
            title = { Text("添加其它家族") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(Space.m)) {
                    WellField(name, { name = it }, "比如 mistral")
                    Text("小写字母或数字开头，可以带 . _ -，最长 32 个字符。mistral、llama、minimax 能对上会话的模型，别的名字只是存着。",
                        style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
                }
            },
            confirmButton = {
                TextButton(enabled = validFamily(family), onClick = { naming = null; pick(h.account.hubId, family) }) { Text("选图") }
            },
            dismissButton = { TextButton(onClick = { naming = null }) { Text("取消") } },
        )
    }

    Column(Modifier.fillMaxSize().background(p.page)) {
        PageHeader("头像", onBack)
        Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.TopCenter) {
            LazyColumn(
                Modifier.widthIn(max = 720.dp).fillMaxSize(),
                contentPadding = PaddingValues(start = Space.xl, end = Space.xl, bottom = Space.xxxl),
            ) {
                item(key = "mode") { SectionHeader("头像风格") }
                item(key = "mode-rows") {
                    // How a Claude session working on a puzzle looks each way.
                    val claude = states.firstNotNullOfOrNull { h -> h.fleet.personas["claude"]?.let { h.account.hubId to it } }
                    val picture = rememberPersonaImage(claude?.first.orEmpty(), claude?.second)
                    Column(Modifier.fillMaxWidth()) {
                        ModeRow(AvatarMode.TASK, "任务", "大图是任务 emoji，角标是人设", prefs.mode, picture, first = true, last = false) { prefs.set(it) }
                        ModeRow(AvatarMode.PERSONA, "人设", "大图是人设，角标是任务 emoji", prefs.mode, picture, first = false, last = true) { prefs.set(it) }
                    }
                }
                for (h in states) {
                    val hubId = h.account.hubId
                    val online = h.status as? LinkStatus.Online
                    val old = online != null && AVATARS_CAP !in online.welcome.capabilities
                    // Changed from an owner device, while its hub is in reach.
                    val owner = h.account.role == "owner" && online != null
                    item(key = "hub-$hubId") {
                        SectionHeader(if (states.size > 1) "人设图 · ${h.account.hubName.ifBlank { hubId }}" else "人设图") {
                            when {
                                h.stale(now) -> Tag("连不上")
                                h.account.role != "owner" -> Tag("只读")
                            }
                        }
                    }
                    if (old) {
                        item(key = "old-$hubId") {
                            Text(
                                "这个 Firelink 的版本太旧，升级以后才能用人设图", style = MaterialTheme.typography.bodySmall, color = p.textSecondary,
                                modifier = Modifier.fillMaxWidth().cardSlice(true, true, p.card).padding(horizontal = RowPadH, vertical = Space.l),
                            )
                        }
                        continue
                    }
                    // fire_keeper is the Fire Keeper's own picture (docs/layout.md 12.3), not a model family.
                    val families = COMMON_FAMILIES + h.fleet.personas.keys.filter { it !in COMMON_FAMILIES && it != "fire_keeper" }.sorted()
                    val rows = families.size + if (owner) 1 else 0
                    itemsIndexed(families, key = { _, f -> "f-$hubId-$f" }) { i, f ->
                        PersonaRow(
                            hubId, f, h.fleet.personas[f], owner, busy["$hubId\n$f"] == true, first = i == 0, last = i == rows - 1,
                            onImport = { pick(hubId, f) }, onDelete = { deleting = h to f },
                        )
                    }
                    if (owner) {
                        item(key = "other-$hubId") {
                            ActionRow(Icons.Rounded.Add, "添加其它家族", first = false, last = true) { naming = h }
                        }
                    }
                }
                item(key = "note") {
                    Text(
                        "图只存在你自己的 Firelink 上，连着它的设备看到的一样。按会话用的模型认家族：Pi 跑 DeepSeek 时用 DeepSeek 的图。",
                        style = MaterialTheme.typography.bodySmall, color = p.textSecondary,
                        modifier = Modifier.padding(horizontal = Space.xs, vertical = Space.l),
                    )
                }
                item(key = "end") { Spacer(Modifier.navigationBarsPadding()) }
            }
            SnackbarHost(snackbar, Modifier.align(Alignment.BottomCenter).navigationBarsPadding())
        }
    }
}

/** One way avatars can look, with a sample of it. */
@Composable
private fun ModeRow(
    mode: AvatarMode, title: String, detail: String, current: AvatarMode, picture: ImageBitmap?,
    first: Boolean, last: Boolean, onSelect: (AvatarMode) -> Unit,
) {
    val p = palette
    Column(Modifier.fillMaxWidth().cardSlice(first, last, p.card).selectable(mode == current, role = Role.RadioButton) { onSelect(mode) }) {
        if (!first) Hairline(start = RowTextStart)
        Row(Modifier.padding(horizontal = RowPadH, vertical = Space.l), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.width(44.dp)) { SessionAvatar("bonfire", "claude", "claude", "🧩", picture, mode = mode, size = 40.dp) }
            Spacer(Modifier.width(Space.l))
            Column(Modifier.weight(1f)) {
                Text(title, style = MaterialTheme.typography.bodyLarge)
                Text(detail, style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
            }
            RadioButton(selected = mode == current, onClick = null)
        }
    }
}

/** A family's persona picture on a hub, with what an owner can do to it. */
@Composable
private fun PersonaRow(
    hubId: String, family: String, persona: Persona?, owner: Boolean, busy: Boolean, first: Boolean, last: Boolean,
    onImport: () -> Unit, onDelete: () -> Unit,
) {
    val p = palette
    val picture = rememberPersonaImage(hubId, persona)
    var menu by remember { mutableStateOf(false) }
    val name = familyName(family)
    // A tap on the row picks the picture; one icon at the end has the rest (docs/ui-guidelines.md).
    val tap = if (owner && !busy) Modifier.clickable(onClickLabel = if (persona == null) "导入" else "换一张", onClick = onImport) else Modifier
    Column(Modifier.fillMaxWidth().cardSlice(first, last, p.card)) {
        if (!first) Hairline(start = RowTextStart)
        Row(tap.padding(start = RowPadH, end = Space.xs).heightIn(min = 60.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.width(44.dp)) { PersonaCircle(name, picture, 40.dp) }
            Spacer(Modifier.width(Space.l))
            Text(name, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            when {
                busy -> CircularProgressIndicator(Modifier.padding(end = Space.l).size(20.dp), strokeWidth = 2.dp, color = p.textTertiary)
                !owner -> {}
                persona == null -> IconButton(onClick = onImport) { Icon(Icons.Rounded.AddCircleOutline, "导入 $name 的人设图", tint = p.textSecondary) }
                else -> Box {
                    IconButton(onClick = { menu = true }) { Icon(Icons.Rounded.MoreHoriz, "$name 的人设图", tint = p.textSecondary) }
                    DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                        DropdownMenuItem(
                            text = { Text("换一张") }, leadingIcon = { Icon(Icons.Rounded.Image, null) },
                            onClick = { menu = false; onImport() },
                        )
                        DangerMenuItem("删除", Icons.Rounded.DeleteOutline) { menu = false; onDelete() }
                    }
                }
            }
        }
    }
}
