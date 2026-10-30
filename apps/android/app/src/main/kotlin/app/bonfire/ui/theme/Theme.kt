package app.bonfire.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import bonfire.v1.SessionState

private val Ember = Color(0xFFF2A541)
private val Ash = Color(0xFF1B1410)

private val Dark = darkColorScheme(
    primary = Ember, onPrimary = Ash, secondary = Color(0xFFE07A3F),
    background = Color(0xFF121010), surface = Color(0xFF181514), surfaceVariant = Color(0xFF26201D),
    surfaceContainer = Color(0xFF1E1A18), surfaceContainerHigh = Color(0xFF26211E),
)
private val Light = lightColorScheme(
    primary = Color(0xFFB4651C), onPrimary = Color.White, secondary = Color(0xFFC0582A),
)

@Composable
fun BonfireTheme(content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = if (isSystemInDarkTheme()) Dark else Light) {
        // Gives everything the theme's background and text colours.
        Surface(color = MaterialTheme.colorScheme.background, content = content)
    }
}

/**
 * The unified states' colours never follow the theme
 * (docs/architecture.md §6.3).
 */
object StateColors {
    val NeedsYou = Color(0xFFE5484D)
    val Working = Color(0xFFF5A524)
    val Unread = Color(0xFF30A46C)
    val Idle = Color(0xFF8B8D98)
    val Offline = Color(0xFFC1C2C9)
    val Unknown = Color(0xFF8B8D98)

    fun of(s: SessionState): Color = when (s) {
        SessionState.SESSION_STATE_NEEDS_YOU -> NeedsYou
        SessionState.SESSION_STATE_WORKING -> Working
        SessionState.SESSION_STATE_UNREAD -> Unread
        SessionState.SESSION_STATE_IDLE -> Idle
        SessionState.SESSION_STATE_OFFLINE -> Offline
        else -> Unknown
    }

    /** Needs you and working breathe. */
    fun breathes(s: SessionState) = s == SessionState.SESSION_STATE_NEEDS_YOU || s == SessionState.SESSION_STATE_WORKING
}
