package app.bonfire.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.KeyboardArrowRight
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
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
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.Placed
import app.bonfire.data.Projects
import app.bonfire.data.TEAMS_CAP
import app.bonfire.data.isKeeper
import app.bonfire.data.placed
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import bonfire.v1.AskKeeper
import kotlinx.coroutines.launch

/** The hub knows of keepers and leaders, is in reach, and this device is its owner: AskKeeper works there. */
fun canAskKeeper(h: HubState): Boolean =
    h.account.role == "owner" && TEAMS_CAP in (h.status as? LinkStatus.Online)?.welcome?.capabilities.orEmpty()

/** A project a keeper can be told about, on the hub its latest session is on. */
data class KeeperTarget(val project: String, val hubId: String, val face: Placed?, val hasKeeper: Boolean)

/** The projects to pick from, those with something lately first. */
fun keeperTargets(states: List<HubState>, now: Long): List<KeeperTarget> {
    val ok = states.filter(::canAskKeeper).map { it.account.hubId }.toSet()
    return Projects.recent(Projects.group(placed(states, now)), limit = 12).mapNotNull { pr ->
        val latest = pr.sessions.filter { it.hubId in ok && !it.stale }.maxByOrNull { it.s.updated_at_ms } ?: return@mapNotNull null
        KeeperTarget(pr.name, latest.hubId, pr.face, pr.sessions.any { it.isKeeper && !it.ended })
    }
}

/**
 * "+" (docs/layout.md §11.2): 跟 Keeper 说 first, a project and a line to
 * it; 自己开一个会话 under it opens the welcome page. [project] picks one
 * to start with (the project page's).
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun AskKeeperSheet(
    hubs: Hubs, states: List<HubState>, project: String?, onDismiss: () -> Unit,
    onAsked: (hubId: String, key: String) -> Unit, onNewSession: (() -> Unit)?,
) {
    val p = palette
    val scope = rememberCoroutineScope()
    val now = rememberNow()
    val targets = remember(states) { keeperTargets(states, now) }
    var picked by rememberSaveable { mutableStateOf(project?.takeIf { pr -> targets.any { it.project == pr } } ?: targets.firstOrNull()?.project) }
    var text by rememberSaveable { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val target = targets.firstOrNull { it.project == picked }
    fun send() {
        val t = target ?: return
        if (text.isBlank() || busy) return
        busy = true
        error = null
        scope.launch {
            hubs.askKeeper(t.hubId, AskKeeper(project = t.project, text = text.trim())).fold(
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
                FlowRow(horizontalArrangement = Arrangement.spacedBy(Space.m), verticalArrangement = Arrangement.spacedBy(Space.xs)) {
                    for (t in targets) {
                        FilterChip(
                            selected = t.project == picked, onClick = { picked = t.project },
                            label = { Text(t.project, maxLines = 1) },
                            leadingIcon = { ProjectAvatar(t.project, t.face, 18.dp) },
                        )
                    }
                }
                OutlinedTextField(
                    text, { text = it }, Modifier.fillMaxWidth(), minLines = 3, maxLines = 8,
                    placeholder = { Text(if (target?.hasKeeper == false) "想让它做什么（这个项目还没有 Keeper，会先开一个）" else "想让它做什么") },
                )
                error?.let { NoticeLine(it, NoticeKind.ERROR, onRetry = ::send) }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                    Capsule("发给 ${picked.orEmpty()} Keeper", ::send, emphasized = true, enabled = text.isNotBlank() && target != null, busy = busy)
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
