package app.bonfire.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Computer
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.LocalFireDepartment
import androidx.compose.material.icons.rounded.Computer
import androidx.compose.material.icons.rounded.Folder
import androidx.compose.material.icons.rounded.LocalFireDepartment
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.NavigationDrawerItem
import androidx.compose.material3.NavigationDrawerItemDefaults
import androidx.compose.material3.NavigationRail
import androidx.compose.material3.NavigationRailItem
import androidx.compose.material3.PermanentDrawerSheet
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.Project
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette

/*
 * The three tabs (docs/layout.md §2, §4): a bar at the bottom on phones and
 * the outer screen; unfolded, a rail (or, wider still, a drawer) on the
 * left with the pinned projects under the tabs.
 */

/** The app's three tabs. 现在 wears the bonfire: where one rests and sees what goes on. */
enum class Tab(val label: String, val icon: ImageVector, val selectedIcon: ImageVector) {
    NOW("现在", Icons.Outlined.LocalFireDepartment, Icons.Rounded.LocalFireDepartment),
    PROJECTS("项目", Icons.Outlined.Folder, Icons.Rounded.Folder),
    MACHINES("电脑", Icons.Outlined.Computer, Icons.Rounded.Computer),
}

/** A pinned project in the side bar; [project] is null while none of its sessions are known. */
data class PinnedItem(val name: String, val project: Project?)

val RailWidth = 80.dp

@Composable
private fun TabIcon(t: Tab, selected: Boolean, needsYou: Int) {
    BadgedBox(badge = {
        if (t == Tab.NOW && needsYou > 0) Badge(containerColor = StatePalette.needsYou.dot, contentColor = Color.White) { Text("$needsYou") }
    }) {
        Icon(if (selected) t.selectedIcon else t.icon, null)
    }
}

/** The bottom bar on phones and the outer screen; 现在 wears how many need you. */
@Composable
fun TabBar(tab: Tab, needsYou: Int, onTab: (Tab) -> Unit) {
    val p = palette
    NavigationBar(containerColor = p.card, tonalElevation = 0.dp) {
        for (t in Tab.entries) {
            NavigationBarItem(
                selected = t == tab, onClick = { onTab(t) },
                icon = { TabIcon(t, t == tab, needsYou) },
                label = { Text(t.label) },
            )
        }
    }
}

/** The most pressing count of a pinned project, in its state's colour: needs you, else working, else unread. */
private fun pressing(pr: Project?): Pair<Int, Color>? = when {
    pr == null -> null
    pr.needsYou > 0 -> pr.needsYou to StatePalette.needsYou.dot
    pr.working > 0 -> pr.working to StatePalette.working.dot
    pr.unread > 0 -> pr.unread to StatePalette.unread.dot
    else -> null
}

/** The rail on the unfolded inner screen: the tabs, then the pinned projects with their most pressing count. */
@Composable
fun SideRail(tab: Tab, pinnedOpen: String?, needsYou: Int, pinned: List<PinnedItem>, onTab: (Tab) -> Unit, onPinned: (String) -> Unit) {
    val p = palette
    NavigationRail(Modifier.width(RailWidth).fillMaxHeight(), containerColor = p.page) {
        Spacer(Modifier.height(Space.m))
        for (t in Tab.entries) {
            val on = t == tab && !(t == Tab.PROJECTS && pinnedOpen != null && pinnedOpen in pinned.map { it.name })
            NavigationRailItem(
                selected = on, onClick = { onTab(t) },
                icon = { TabIcon(t, on, needsYou) },
                label = { Text(t.label) },
            )
        }
        if (pinned.isNotEmpty()) {
            HorizontalDivider(Modifier.width(40.dp).padding(vertical = Space.m), color = p.separator)
            Column(
                Modifier.weight(1f).verticalScroll(rememberScrollState()),
                horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(Space.xs),
            ) {
                for (item in pinned) {
                    val count = pressing(item.project)
                    NavigationRailItem(
                        selected = tab == Tab.PROJECTS && pinnedOpen == item.name, onClick = { onPinned(item.name) },
                        icon = {
                            BadgedBox(badge = { if (count != null) Badge(containerColor = count.second, contentColor = Color.White) { Text("${count.first}") } }) {
                                ProjectAvatar(item.name, item.project?.face, 28.dp)
                            }
                        },
                        label = { Text(item.name, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                    )
                }
            }
        }
    }
}

/** The drawer on wide windows: the tabs with labels, then the pinned projects with every count. */
@Composable
fun SideDrawer(tab: Tab, pinnedOpen: String?, needsYou: Int, pinned: List<PinnedItem>, onTab: (Tab) -> Unit, onPinned: (String) -> Unit) {
    val p = palette
    PermanentDrawerSheet(Modifier.width(232.dp).fillMaxHeight(), drawerContainerColor = p.page, drawerTonalElevation = 0.dp) {
        Column(Modifier.statusBarsPadding().padding(horizontal = Space.m).verticalScroll(rememberScrollState())) {
            Text("Bonfire", style = MaterialTheme.typography.titleLarge, modifier = Modifier.padding(start = Space.l, top = Space.xl, bottom = Space.l))
            val colors = NavigationDrawerItemDefaults.colors(selectedContainerColor = p.pressed, unselectedContainerColor = p.page)
            for (t in Tab.entries) {
                val on = t == tab && !(t == Tab.PROJECTS && pinnedOpen != null && pinnedOpen in pinned.map { it.name })
                NavigationDrawerItem(
                    label = { Text(t.label) }, selected = on, onClick = { onTab(t) }, colors = colors,
                    icon = { Icon(if (on) t.selectedIcon else t.icon, null) },
                    badge = { if (t == Tab.NOW && needsYou > 0) Badge(containerColor = StatePalette.needsYou.dot, contentColor = Color.White) { Text("$needsYou") } },
                )
            }
            if (pinned.isNotEmpty()) {
                Text("置顶", style = MaterialTheme.typography.labelMedium, color = p.textSecondary,
                    modifier = Modifier.padding(start = Space.l, top = Space.xl, bottom = Space.s))
                for (item in pinned) {
                    val pr = item.project
                    NavigationDrawerItem(
                        label = { Text(item.name, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        selected = tab == Tab.PROJECTS && pinnedOpen == item.name, onClick = { onPinned(item.name) }, colors = colors,
                        icon = { ProjectAvatar(item.name, pr?.face, 24.dp) },
                        badge = { if (pr != null) StateCounts(pr.needsYou, pr.working, pr.unread) },
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
            }
        }
    }
}
