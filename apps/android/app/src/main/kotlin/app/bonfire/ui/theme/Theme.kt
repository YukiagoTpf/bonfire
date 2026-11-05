package app.bonfire.ui.theme

import androidx.compose.ui.platform.LocalContext
import androidx.compose.runtime.setValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.DisposableEffect
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.DurationBasedAnimationSpec
import android.provider.Settings
import android.os.Looper
import android.os.Handler
import android.database.ContentObserver
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.FiniteAnimationSpec
import androidx.compose.animation.core.tween
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Surface
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.ReadOnlyComposable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import bonfire.v1.SessionState

/*
 * The design language (docs/architecture.md §5.5): warm greys, white cards
 * on a grey page, ink for what you tap, ember only on the app's own mark.
 * Colour for states stays with the states.
 */

/** The app's colours beyond Material's roles. */
@Immutable
data class Palette(
    val dark: Boolean,
    /** The page behind cards. */
    val page: Color,
    /** Cards and sheets. */
    val card: Color,
    /** Wells: input fields, grouped option boxes. */
    val well: Color,
    /** Chips and quiet buttons. */
    val chip: Color,
    /** A pressed or selected row. */
    val pressed: Color,
    val separator: Color,
    val text: Color,
    val textSecondary: Color,
    val textTertiary: Color,
    /** What you tap: buttons, the send key. */
    val ink: Color,
    val onInk: Color,
    /** Your own messages. */
    val bubble: Color,
    /** The app's mark only. */
    val ember: Color,
    /** Errors' icons and words, and dangerous buttons; not a state (docs/ui-guidelines.md 4.1). */
    val danger: Color,
    /** Warnings' icons and words: an old build, a permission mode that lets everything through. */
    val warning: Color,
    /** Lines a diff adds and removes. */
    val diffAdded: Color,
    val diffRemoved: Color,
)

/** The bonfire's own colour, for the app's mark wherever it shows (notifications too). */
val Ember = Color(0xFFE8833A)

private val LightPalette = Palette(
    dark = false,
    page = Color(0xFFF3F1EE), card = Color.White, well = Color(0xFFF0EDE9), chip = Color(0xFFEAE6E1),
    pressed = Color(0xFFE7E2DC), separator = Color(0xFFE6E1DB),
    text = Color(0xFF1C1917), textSecondary = Color(0xFF6F6863), textTertiary = Color(0xFFA29B95),
    ink = Color(0xFF1C1917), onInk = Color.White, bubble = Color(0xFFEDE6DE), ember = Ember,
    danger = Color(0xFFD1242F), warning = Color(0xFF9A6700), diffAdded = Color(0xFF1A7F37), diffRemoved = Color(0xFFCF222E),
)

private val DarkPalette = Palette(
    dark = true,
    page = Color(0xFF0F0D0C), card = Color(0xFF1B1817), well = Color(0xFF242120), chip = Color(0xFF2B2725),
    pressed = Color(0xFF2E2A28), separator = Color(0xFF2C2826),
    text = Color(0xFFF4F1EE), textSecondary = Color(0xFFA8A19B), textTertiary = Color(0xFF746D68),
    ink = Color(0xFFF4F1EE), onInk = Color(0xFF151210), bubble = Color(0xFF2C2622), ember = Color(0xFFF0954F),
    danger = Color(0xFFFF7B72), warning = Color(0xFFD29922), diffAdded = Color(0xFF3FB950), diffRemoved = Color(0xFFF85149),
)

val LocalPalette = staticCompositionLocalOf { LightPalette }

/** The palette of the current theme. */
val palette: Palette
    @Composable @ReadOnlyComposable get() = LocalPalette.current

/** How full a meter (context, quota) is, as docs/ui-guidelines.md 4.1 colours it. */
enum class MeterLevel { NORMAL, WARNING, DANGER }

/** Below 80 %: plain; from 80 %: a warning; from 95 %: danger. [fraction] is 0–1. */
fun meterLevel(fraction: Float): MeterLevel = when {
    fraction >= 0.95f -> MeterLevel.DANGER
    fraction >= 0.80f -> MeterLevel.WARNING
    else -> MeterLevel.NORMAL
}

/** A meter's colour on the current theme. Never a state's: a full context is not "needs you". */
@Composable
@ReadOnlyComposable
fun meterColor(fraction: Float): Color = when (meterLevel(fraction)) {
    MeterLevel.NORMAL -> palette.textSecondary
    MeterLevel.WARNING -> palette.warning
    MeterLevel.DANGER -> palette.danger
}

/** A 4 dp grid. */
object Space {
    val xxs = 2.dp
    val xs = 4.dp
    val s = 6.dp
    val m = 8.dp
    val l = 12.dp
    val xl = 16.dp
    val xxl = 24.dp
    val xxxl = 32.dp
}

/** Five corner sizes, from small tags to panels. */
object Radius {
    val badge = 6.dp
    val control = 10.dp
    val card = 14.dp
    /** A brief's card on 现在 and the project page (docs/layout.md §11.2). */
    val brief = 16.dp
    val bubble = 20.dp
    val panel = 22.dp
}

/**
 * Motion: state changes snap, layout changes glide. Only the "needs you"
 * dot moves on its own, and not when the system asks for less motion
 * ([LocalReducedMotion]; docs/ui-guidelines.md 9.1, 9.2).
 */
object Motion {
    private val emphasized = CubicBezierEasing(0.2f, 0f, 0f, 1f)
    private val decelerate = CubicBezierEasing(0.05f, 0.7f, 0.1f, 1f)
    fun <T> snappy(): FiniteAnimationSpec<T> = tween(250, easing = emphasized)
    fun <T> smooth(): FiniteAnimationSpec<T> = tween(300, easing = decelerate)
    const val SMOOTH_MS = 300

    /** One breath of the "needs you" dot's ring. */
    fun <T> breath(): DurationBasedAnimationSpec<T> = tween(1_000, easing = LinearEasing)
}

/**
 * Whether the system asks for less motion: 「移除动画」 sets the animator
 * duration scale to 0. Nothing repeats on its own then.
 */
val LocalReducedMotion = staticCompositionLocalOf { false }

/** The animator duration scale's 0, followed while the app shows. */
@Composable
private fun rememberReducedMotion(): Boolean {
    val resolver = LocalContext.current.contentResolver
    fun read() = Settings.Global.getFloat(resolver, Settings.Global.ANIMATOR_DURATION_SCALE, 1f) == 0f
    var reduced by remember { mutableStateOf(read()) }
    DisposableEffect(resolver) {
        val watch = object : ContentObserver(Handler(Looper.getMainLooper())) {
            override fun onChange(selfChange: Boolean) {
                reduced = read()
            }
        }
        resolver.registerContentObserver(Settings.Global.getUriFor(Settings.Global.ANIMATOR_DURATION_SCALE), false, watch)
        onDispose { resolver.unregisterContentObserver(watch) }
    }
    return reduced
}

private val Type = Typography(
    // Display: the app's title.
    displaySmall = TextStyle(fontSize = 28.sp, lineHeight = 34.sp, fontWeight = FontWeight.Bold),
    titleLarge = TextStyle(fontSize = 22.sp, lineHeight = 28.sp, fontWeight = FontWeight.SemiBold),
    // Heading: page titles, card titles.
    titleMedium = TextStyle(fontSize = 17.sp, lineHeight = 23.sp, fontWeight = FontWeight.SemiBold),
    // Row titles.
    titleSmall = TextStyle(fontSize = 16.sp, lineHeight = 22.sp, fontWeight = FontWeight.SemiBold),
    bodyLarge = TextStyle(fontSize = 16.sp, lineHeight = 24.sp),
    bodyMedium = TextStyle(fontSize = 15.sp, lineHeight = 21.sp),
    bodySmall = TextStyle(fontSize = 13.sp, lineHeight = 18.sp),
    // Buttons.
    labelLarge = TextStyle(fontSize = 15.sp, lineHeight = 20.sp, fontWeight = FontWeight.Medium),
    // Section headers: smaller than row titles, carried by weight and grey.
    labelMedium = TextStyle(fontSize = 13.sp, lineHeight = 18.sp, fontWeight = FontWeight.SemiBold),
    labelSmall = TextStyle(fontSize = 12.sp, lineHeight = 16.sp),
    headlineSmall = TextStyle(fontSize = 20.sp, lineHeight = 26.sp, fontWeight = FontWeight.SemiBold),
)

/** Code, paths, ids: things you compare or copy. */
val Mono = TextStyle(fontFamily = FontFamily.Monospace, fontSize = 13.sp, lineHeight = 19.sp)

@Composable
fun BonfireTheme(content: @Composable () -> Unit) {
    val p = if (isSystemInDarkTheme()) DarkPalette else LightPalette
    val scheme = (if (p.dark) darkColorScheme() else lightColorScheme()).copy(
        primary = p.ink, onPrimary = p.onInk, primaryContainer = p.chip, onPrimaryContainer = p.text,
        secondary = p.textSecondary, onSecondary = p.card, secondaryContainer = p.chip, onSecondaryContainer = p.text,
        tertiary = p.ember,
        background = p.page, onBackground = p.text, surface = p.card, onSurface = p.text,
        surfaceVariant = p.well, onSurfaceVariant = p.textSecondary,
        surfaceContainerLowest = p.card, surfaceContainerLow = p.card, surfaceContainer = p.card,
        surfaceContainerHigh = p.card, surfaceContainerHighest = p.well, surfaceBright = p.card,
        outline = p.textTertiary, outlineVariant = p.separator,
        error = p.danger,
    )
    val shapes = Shapes(
        extraSmall = RoundedCornerShape(Radius.badge), small = RoundedCornerShape(Radius.control),
        medium = RoundedCornerShape(Radius.card), large = RoundedCornerShape(Radius.panel),
        extraLarge = RoundedCornerShape(Radius.panel),
    )
    CompositionLocalProvider(LocalPalette provides p, LocalReducedMotion provides rememberReducedMotion()) {
        MaterialTheme(colorScheme = scheme, typography = Type, shapes = shapes) {
            Surface(color = p.page, contentColor = p.text, content = content)
        }
    }
}

/** One state's colours: the dot, small text on light, and a light fill. */
@Immutable
data class StateTone(val dot: Color, val textLight: Color, val textDark: Color, val tintLight: Color, val tintDark: Color)

/**
 * The unified states' colours never follow the accent
 * (docs/architecture.md §6.3).
 */
object StatePalette {
    val needsYou = StateTone(Color(0xFFE5484D), Color(0xFFC4282E), Color(0xFFFF8F92), Color(0xFFFDECEC), Color(0xFF3A1B1C))
    val working = StateTone(Color(0xFFF5A524), Color(0xFF9A5B00), Color(0xFFF7C46A), Color(0xFFFEF3DC), Color(0xFF3A2C12))
    val unread = StateTone(Color(0xFF30A46C), Color(0xFF1C7547), Color(0xFF71D69F), Color(0xFFE5F5EC), Color(0xFF16301F))
    val idle = StateTone(Color(0xFF8B8D98), Color(0xFF5F636B), Color(0xFFB2B5BC), Color(0xFFF0F0F3), Color(0xFF26272B))
    val offline = StateTone(Color(0xFFC1C2C9), Color(0xFF80838D), Color(0xFF8E9199), Color(0xFFF2F2F4), Color(0xFF232427))

    fun of(s: SessionState): StateTone = when (s) {
        SessionState.SESSION_STATE_NEEDS_YOU -> needsYou
        SessionState.SESSION_STATE_WORKING -> working
        SessionState.SESSION_STATE_UNREAD -> unread
        SessionState.SESSION_STATE_OFFLINE -> offline
        else -> idle
    }
}

/** A state's text colour on the current theme. */
@Composable
@ReadOnlyComposable
fun StateTone.text(): Color = if (palette.dark) textDark else textLight

@Composable
@ReadOnlyComposable
fun StateTone.tint(): Color = if (palette.dark) tintDark else tintLight

/** The dot colours, for code that only needs those. */
object StateColors {
    val NeedsYou = StatePalette.needsYou.dot
    val Working = StatePalette.working.dot
    val Unread = StatePalette.unread.dot
    val Idle = StatePalette.idle.dot
    val Offline = StatePalette.offline.dot

    fun of(s: SessionState): Color = StatePalette.of(s).dot
}
