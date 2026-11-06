package app.bonfire.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.UnfoldMore
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.KeeperFrom
import app.bonfire.data.KeeperTarget
import app.bonfire.data.keeperTargets
import app.bonfire.data.pickTarget
import app.bonfire.data.shownTargets
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import kotlinx.coroutines.launch

/**
 * "+" (docs/layout.md §11.2): 跟 Keeper 说 first, a place (project, machine,
 * env, hub) and a line to it; 自己开一个会话 under it opens the welcome page.
 * [from] picks the place to start with (pickTarget); the user can change it.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AskKeeperSheet(
    hubs: Hubs, states: List<HubState>, from: KeeperFrom?, onDismiss: () -> Unit,
    onAsked: (hubId: String, key: String) -> Unit, onNewSession: (() -> Unit)?,
) {
    val p = palette
    val scope = rememberCoroutineScope()
    val now = rememberNow()
    val targets = remember(states) { keeperTargets(states, now) }
    val manyHubs = states.size > 1
    var picked by rememberSaveable { mutableStateOf(pickTarget(targets, from)?.id) }
    var text by rememberSaveable { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    // Fleets that come in later: start where it should, once there is a place.
    if (picked == null) pickTarget(targets, from)?.let { picked = it.id }
    val target = targets.firstOrNull { it.id == picked }
    val shown = shownTargets(targets, target)
    fun send() {
        val t = target ?: return
        if (text.isBlank() || busy) return
        busy = true
        error = null
        scope.launch {
            hubs.askKeeper(t.hubId, t.ask(text.trim())).fold(
                { key -> text = ""; onAsked(t.hubId, key) },
                { e -> error = "没发给 Keeper：${e.message.orEmpty()}" },
            )
            busy = false
        }
    }
    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true), containerColor = p.page) {
        Column(Modifier.fillMaxWidth().imePadding().navigationBarsPadding().padding(horizontal = Space.xl), verticalArrangement = Arrangement.spacedBy(Space.l)) {
            Text("跟 Keeper 说", style = MaterialTheme.typography.titleLarge)
            if (targets.isEmpty()) {
                Text("没有能交给 Keeper 的项目：Firelink 要升级到有 Keeper 的版本", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
            } else {
                // The place, one row that opens the list: chips of every place left no room for the box over the keyboard (8.4).
                PlaceRow(target, shown, manyHubs) { picked = it.id }
                OutlinedTextField(
                    text, { text = it }, Modifier.fillMaxWidth(), minLines = 3, maxLines = 8,
                    placeholder = { Text("想让它做什么") },
                )
                error?.let { NoticeLine(it, NoticeKind.ERROR, onRetry = ::send) }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                    Capsule(target?.let { "发给 ${it.project} Keeper" } ?: "发给 Keeper", ::send, emphasized = true, enabled = text.isNotBlank() && target != null, busy = busy)
                }
            }
            if (onNewSession != null) {
                HorizontalDivider(color = p.separator)
                Row(
                    Modifier.fillMaxWidth().clickable(role = Role.Button, onClick = onNewSession).padding(vertical = Space.l),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.l),
                ) {
                    Icon(Icons.Rounded.Add, null, tint = p.textSecondary, modifier = Modifier.size(20.dp))
                    Text("自己开一个会话", style = MaterialTheme.typography.bodyLarge, modifier = Modifier.weight(1f))
                    Icon(Icons.AutoMirrored.Rounded.KeyboardArrowRight, null, tint = p.textTertiary)
                }
            }
        }
    }
}

/**
 * The picked place: its face, "bonfire · my-mac", and what happens there
 * ("my-mac 上的 Keeper"); a tap lists the others. None picked: "选一个项目".
 */
@Composable
private fun PlaceRow(target: KeeperTarget?, targets: List<KeeperTarget>, manyHubs: Boolean, onPick: (KeeperTarget) -> Unit) {
    val p = palette
    var open by remember { mutableStateOf(false) }
    Box {
        Row(
            Modifier.fillMaxWidth().clip(RoundedCornerShape(Radius.brief)).background(p.card)
                .clickable(role = Role.Button, onClickLabel = "换一个项目或电脑") { open = true }
                .padding(horizontal = Space.l, vertical = Space.m),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.l),
        ) {
            if (target != null) ProjectAvatar(target.project, target.face, 28.dp)
            Column(Modifier.weight(1f)) {
                Text(target?.label(manyHubs) ?: "选一个项目", style = MaterialTheme.typography.bodyLarge,
                    color = if (target != null) p.text else p.textSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                // Which machine it goes to: the keeper there, or one that starts there.
                target?.let { Text(it.line, style = MaterialTheme.typography.bodySmall, color = p.textSecondary, maxLines = 2) }
            }
            Icon(Icons.Rounded.UnfoldMore, null, tint = p.textTertiary, modifier = Modifier.size(20.dp))
        }
        DropdownMenu(open, onDismissRequest = { open = false }, containerColor = p.card) {
            for (t in targets) {
                val on = t.id == target?.id
                DropdownMenuItem(
                    text = {
                        Column {
                            Text(t.project, style = MaterialTheme.typography.bodyLarge, fontWeight = if (on) FontWeight.SemiBold else FontWeight.Normal)
                            Text(t.place(manyHubs).joinToString(" · "), style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
                        }
                    },
                    leadingIcon = { ProjectAvatar(t.project, t.face, 24.dp) },
                    trailingIcon = { if (on) Icon(Icons.Rounded.Check, null, tint = p.ink) },
                    onClick = { open = false; onPick(t) },
                )
            }
        }
    }
}
