package app.bonfire.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.AltRoute
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.bonfire.data.SwitcherSpace
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette

/**
 * Minimal space switcher at the top of the main screen (docs/spaces.md §5 S4):
 * shows the current space and small chips for the others, with a red dot when
 * another hub's own fleet has waiting items. Hidden when at most one hub is
 * paired.
 */
@Composable
fun SpaceSwitcher(
    items: List<SwitcherSpace>,
    onSelect: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    if (items.size <= 1) return
    val p = palette
    Row(
        modifier
            .fillMaxWidth()
            .statusBarsPadding()
            .horizontalScroll(rememberScrollState())
            .padding(horizontal = Space.xl, vertical = Space.xs),
        horizontalArrangement = Arrangement.spacedBy(Space.s),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        for (item in items) {
            val desc = if (item.hasWaiting) "${item.name}，有待处理事项" else item.name
            Box(
                Modifier
                    .minimumInteractiveComponentSize()
                    .heightIn(min = 34.dp)
                    .clip(CircleShape)
                    .background(if (item.active) p.ink else p.chip)
                    .clickable(role = Role.Tab) { if (!item.active) onSelect(item.hubId) }
                    .semantics {
                        selected = item.active
                        contentDescription = desc
                    }
                    .padding(horizontal = Space.l, vertical = Space.xs),
                contentAlignment = Alignment.Center,
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Space.s),
                ) {
                    Text(
                        item.name,
                        style = MaterialTheme.typography.labelLarge,
                        fontWeight = if (item.active) FontWeight.SemiBold else FontWeight.Medium,
                        color = if (item.active) p.onInk else p.textSecondary,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    item.relayDescription?.let { relayDesc ->
                        Icon(
                            Icons.AutoMirrored.Rounded.AltRoute,
                            contentDescription = relayDesc,
                            modifier = Modifier.size(14.dp),
                            tint = if (item.active) p.onInk else p.textSecondary,
                        )
                    }
                    if (item.hasWaiting) {
                        Box(
                            Modifier
                                .size(7.dp)
                                .clip(CircleShape)
                                .background(StatePalette.needsYou.dot),
                        )
                    }
                }
            }
        }
    }
}
