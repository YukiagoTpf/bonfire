package app.bonfire.ui

import android.content.Context
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext
import app.bonfire.data.Grouping

/** The 现在 tab's two ways to lay its sessions out (docs/layout.md §10.2). */
enum class NowMode { WALL, BOARD }

/** How many tiles side by side on a phone: 1 a big preview, 2 the default, 3 only the title, state and progress. */
enum class Density(val columns: Int) { ONE(1), TWO(2), THREE(3) }

/**
 * What the 现在 tab keeps on this device (docs/layout.md §10.4): wall or
 * board, how the wall groups, its density, and the pinned sessions ("hub|key",
 * in the order pinned). Later the hub may keep the pins for every device.
 */
@Stable
class NowPrefs(context: Context) {
    private val prefs = context.getSharedPreferences("now", Context.MODE_PRIVATE)

    var mode by mutableStateOf(enumOr(prefs.getString(MODE, null), NowMode.WALL))
        private set
    var grouping by mutableStateOf(enumOr(prefs.getString(GROUPING, null), Grouping.MACHINE))
        private set
    var density by mutableStateOf(enumOr(prefs.getString(DENSITY, null), Density.TWO))
        private set
    val pins = mutableStateListOf<String>().apply {
        addAll(prefs.getString(PINS, "").orEmpty().split('\n').filter { it.isNotEmpty() })
    }

    fun pick(m: NowMode) {
        mode = m
        prefs.edit().putString(MODE, m.name).apply()
    }

    fun pick(g: Grouping) {
        grouping = g
        prefs.edit().putString(GROUPING, g.name).apply()
    }

    fun pick(d: Density) {
        density = d
        prefs.edit().putString(DENSITY, d.name).apply()
    }

    fun pinned(id: String) = id in pins

    fun togglePin(id: String) {
        if (id in pins) pins.remove(id) else pins.add(id)
        prefs.edit().putString(PINS, pins.joinToString("\n")).apply()
    }

    private companion object {
        const val MODE = "mode"
        const val GROUPING = "grouping"
        const val DENSITY = "density"
        const val PINS = "pinnedSessions"

        inline fun <reified E : Enum<E>> enumOr(name: String?, default: E): E =
            enumValues<E>().firstOrNull { it.name == name } ?: default
    }
}

@Composable
fun rememberNowPrefs(): NowPrefs {
    val ctx = LocalContext.current
    return remember { NowPrefs(ctx.applicationContext) }
}
