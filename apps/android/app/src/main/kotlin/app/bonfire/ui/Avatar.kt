package app.bonfire.ui

import android.content.Context
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Folder
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import app.bonfire.data.Personas
import app.bonfire.data.Placed
import app.bonfire.data.RepoFaces
import app.bonfire.data.familyName
import app.bonfire.data.modelFamily
import app.bonfire.data.pickPersona
import app.bonfire.data.familyColor
import app.bonfire.data.key
import app.bonfire.net.HubLink
import app.bonfire.net.LinkStatus
import app.bonfire.ui.theme.palette
import bonfire.v1.Persona
import bonfire.v1.SessionSummary
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlin.math.cos
import kotlin.math.sin

/*
 * Avatars (docs/layout.md §5). A session wears its task's emoji, or its
 * project's face until it has one, with its persona's picture (or its
 * agent's mark) in the corner; in persona mode the persona's picture, with
 * the emoji in the corner. A project wears its repository's picture, else
 * a folder on its colour. Colours come from the project's name, from a
 * palette that keeps clear of red, amber, green and grey: those are the
 * states' (docs/architecture.md §5.5).
 */

/** Which picture leads (docs/layout.md §5): the task's emoji, or who does it. */
enum class AvatarMode { TASK, PERSONA }

/** The avatar mode, chosen on this device only (docs/layout.md §5). */
class AvatarPrefs(context: Context) {
    private val prefs = context.getSharedPreferences("avatars", Context.MODE_PRIVATE)
    var mode by mutableStateOf(if (prefs.getString(KEY, null) == "persona") AvatarMode.PERSONA else AvatarMode.TASK)
        private set

    fun set(m: AvatarMode) {
        mode = m
        prefs.edit().putString(KEY, if (m == AvatarMode.PERSONA) "persona" else "task").apply()
    }

    private companion object {
        const val KEY = "mode"
    }
}

@Composable
fun rememberAvatarPrefs(): AvatarPrefs {
    val ctx = LocalContext.current
    return remember { AvatarPrefs(ctx.applicationContext) }
}

/** What sessions' avatars show on this device, and the hubs' persona pictures (docs/layout.md §5). */
@Immutable
data class AvatarLook(
    val mode: AvatarMode = AvatarMode.TASK,
    /** Each hub's persona pictures by family, by hub id, in the hubs' order. */
    val personas: Map<String, Map<String, Persona>> = emptyMap(),
    /** The hubs on which this device may change a session's emoji. */
    val editable: Set<String> = emptySet(),
    /** The hubs on which this device may name a session (docs/protocol.md §5.5). */
    val nameable: Set<String> = emptySet(),
)

/** What can be done with avatars from anywhere: fetch a persona's picture from its hub, open a session's emoji sheet or name it. */
class AvatarActions(
    val link: (String) -> HubLink?,
    val changeEmoji: (hubId: String, key: String) -> Unit,
    val rename: (hubId: String, key: String) -> Unit = { _, _ -> },
)

val LocalAvatarLook = compositionLocalOf { AvatarLook() }
val LocalAvatarActions = staticCompositionLocalOf<AvatarActions?> { null }

/** Blues, violets and magentas: none reads as a state's colour, all carry white marks. */
private val AvatarColors = listOf(
    Color(0xFF2563EB), Color(0xFF0891B2), Color(0xFF0369A1), Color(0xFF4F46E5), Color(0xFF7C3AED),
    Color(0xFF9333EA), Color(0xFFC026D3), Color(0xFF86198F), Color(0xFF1E40AF), Color(0xFF5B6CC8),
)

/** A stable index for a name: FNV-1a over its UTF-8 bytes, the same on every device and platform. */
fun avatarColorIndex(name: String, n: Int = AvatarColors.size): Int {
    var h = 0x811c9dc5.toInt()
    for (b in name.trim().lowercase().encodeToByteArray()) {
        h = h xor (b.toInt() and 0xff)
        h *= 0x01000193
    }
    return ((h.toLong() and 0xffffffffL) % n).toInt()
}

fun avatarColor(name: String): Color = AvatarColors[avatarColorIndex(name)]

/**
 * A name's first letter for its circle: the first letter or digit, upper
 * case ("bonfire" → "B", ".dotfiles" → "D", "篝火" → "篝"); "#" when it has none.
 */
fun monogram(name: String): String {
    var i = 0
    while (i < name.length) {
        val cp = name.codePointAt(i)
        if (Character.isLetterOrDigit(cp)) return String(Character.toChars(cp)).uppercase()
        i += Character.charCount(cp)
    }
    return "#"
}

/** A persona's picture once fetched; at once when it was already. */
@Composable
fun rememberPersonaImage(hubId: String, p: Persona?): ImageBitmap? {
    val actions = LocalAvatarActions.current
    val id = p?.image_id.orEmpty()
    val image by produceState(if (p == null) null else Personas.cached(id), hubId, id) {
        if (p != null && value == null) value = Personas.image(actions?.link?.invoke(hubId), p)
    }
    return image
}

/**
 * The repository picture session s names (docs/protocol.md §5.4), through
 * the hub [hubId] shows it from; at once when it was decoded already. A
 * hub or machine out of reach is asked again a few times while it shows.
 */
@Composable
fun rememberRepoFace(hubId: String, s: SessionSummary?): ImageBitmap? {
    val actions = LocalAvatarActions.current
    val id = s?.repo_avatar.orEmpty()
    val session = s?.ref.key()
    val image = remember(id) { mutableStateOf(RepoFaces.cached(id)) }
    LaunchedEffect(id, hubId, session) {
        if (id.isEmpty() || image.value != null) return@LaunchedEffect
        // Kept on this phone: no hub needed.
        RepoFaces.image(null, session, id)?.let { image.value = it; return@LaunchedEffect }
        repeat(REPO_FACE_TRIES) {
            val link = actions?.link?.invoke(hubId) ?: return@LaunchedEffect
            link.status.first { it is LinkStatus.Online }
            RepoFaces.image(link, session, id)?.let { image.value = it; return@LaunchedEffect }
            delay(RepoFaces.RETRY_MS)
        }
    }
    return image.value
}

private const val REPO_FACE_TRIES = 4

/**
 * A session's avatar as this device shows it: its emoji or its project's
 * tile, its family's persona picture, in the mode set here.
 */
@Composable
fun SessionFace(hubId: String, s: SessionSummary, project: String, size: Dp, modifier: Modifier = Modifier) {
    val look = LocalAvatarLook.current
    val family = modelFamily(s.model, s.agent)
    val found = pickPersona(look.personas, hubId, family)
    val picture = rememberPersonaImage(found?.first ?: hubId, found?.second)
    // Its repository's picture shows only in task mode, until it has an emoji.
    val repo = rememberRepoFace(hubId, s.takeIf { look.mode == AvatarMode.TASK && s.emoji.isBlank() })
    SessionAvatar(project, s.agent, family, s.emoji, picture, repo, look.mode, size, modifier)
}

/**
 * A session's face. Task mode: the task's [emoji], else the [project]'s
 * tile ([repo], its repository's picture, else a folder), with the
 * [persona] picture (else the [agent]'s mark) in the corner. Persona
 * mode: the persona picture, else its [family]'s initial in a circle,
 * with the emoji in the corner. Its state is never drawn on it: the row's
 * dot says that.
 */
@Composable
fun SessionAvatar(
    project: String,
    agent: String,
    family: String? = null,
    emoji: String? = null,
    persona: ImageBitmap? = null,
    repo: ImageBitmap? = null,
    mode: AvatarMode = AvatarMode.TASK,
    size: Dp = 40.dp,
    modifier: Modifier = Modifier,
) {
    val badge = size * 0.46f
    Box(modifier.size(size + badge * 0.18f)) {
        Box(Modifier.size(size)) {
            when (mode) {
                AvatarMode.TASK -> if (!emoji.isNullOrBlank()) EmojiTile(emoji, project, size) else ProjectTile(project, repo, size)
                // Pi on a model the table does not know: its own initial.
                AvatarMode.PERSONA -> PersonaCircle(family?.let(::familyName) ?: agentLabel(agent).ifBlank { "?" }, persona, size)
            }
        }
        val p = palette
        Box(
            Modifier.align(Alignment.BottomEnd).size(badge).clip(CircleShape).background(p.card).border(1.5.dp, p.card, CircleShape),
            contentAlignment = Alignment.Center,
        ) {
            when (mode) {
                AvatarMode.TASK -> if (persona != null) {
                    // Small, the picture alone may not say whose it is: its family's colour around it does.
                    val ring = familyColor(family)?.let { Color(it) }
                    Image(
                        persona, null, contentScale = ContentScale.Crop,
                        modifier = Modifier.size(badge).clip(CircleShape)
                            .then(if (ring != null) Modifier.border(1.5.dp, ring, CircleShape) else Modifier),
                    )
                } else {
                    AgentGlyph(agent, badge * 0.72f, p.text)
                }
                AvatarMode.PERSONA -> if (!emoji.isNullOrBlank()) {
                    Text(emoji, style = glyphStyle(badge * 0.62f), textAlign = TextAlign.Center)
                } else {
                    AgentGlyph(agent, badge * 0.72f, p.text)
                }
            }
        }
    }
}

/** A persona's picture in a circle; without one, the initial of [name] (a family's, an agent's). */
@Composable
fun PersonaCircle(name: String, picture: ImageBitmap?, size: Dp, modifier: Modifier = Modifier) {
    Box(modifier.size(size)) {
        if (picture != null) {
            Image(picture, null, contentScale = ContentScale.Crop, modifier = Modifier.size(size).clip(CircleShape))
        } else {
            MonogramCircle(name, size)
        }
    }
}

/**
 * A project's face (docs/layout.md §5): the repository picture of [face],
 * the session of it chosen to show one ([app.bonfire.data.Project.face]);
 * without one, a folder on its colour.
 */
@Composable
fun ProjectAvatar(name: String, face: Placed?, size: Dp = 40.dp, modifier: Modifier = Modifier) {
    Box(modifier) { ProjectTile(name, rememberRepoFace(face?.hubId.orEmpty(), face?.s), size) }
}

/**
 * A project's tile: its repository's [picture] on white, a hairline round
 * it; while there is none (not fetched, not found, failed), a folder on
 * the project's colour. Initials only repeat the name beside them.
 */
@Composable
private fun ProjectTile(name: String, picture: ImageBitmap?, size: Dp) {
    val shape = RoundedCornerShape(size * 0.28f)
    if (picture != null) {
        // White under it, so a cut-out icon stays in sight on a dark page; the hairline keeps it off a white card.
        Image(
            picture, null, contentScale = ContentScale.Crop,
            modifier = Modifier.size(size).clip(shape).background(Color.White).border(0.5.dp, palette.separator, shape),
        )
    } else {
        Box(Modifier.size(size).clip(shape).background(avatarColor(name)), contentAlignment = Alignment.Center) {
            Icon(Icons.Rounded.Folder, null, tint = Color.White, modifier = Modifier.size(size * 0.5f))
        }
    }
}

@Composable
private fun MonogramCircle(name: String, size: Dp) {
    Box(Modifier.size(size).clip(CircleShape).background(avatarColor(name)), contentAlignment = Alignment.Center) {
        Text(monogram(name), style = glyphStyle(size * 0.46f, FontWeight.SemiBold), color = Color.White, textAlign = TextAlign.Center)
    }
}

/** An emoji on its project's tint, as a session wears it. */
@Composable
fun EmojiTile(emoji: String, project: String, size: Dp, modifier: Modifier = Modifier) {
    val tint = avatarColor(project).copy(alpha = if (palette.dark) 0.30f else 0.14f)
    Box(modifier.size(size).clip(RoundedCornerShape(size * 0.28f)).background(tint), contentAlignment = Alignment.Center) {
        Text(emoji, style = glyphStyle(size * 0.56f), textAlign = TextAlign.Center)
    }
}

/**
 * An agent's mark: Claude's eight-spoked asterisk (drawn, so no emoji font
 * turns it into a green box), Codex's prompt ">_", Pi's π; another
 * agent's initial.
 */
@Composable
fun AgentGlyph(agent: String, size: Dp, color: Color) {
    when (agent) {
        "claude" -> Canvas(Modifier.size(size)) {
            val r = this.size.minDimension * 0.42f
            val c = Offset(this.size.width / 2, this.size.height / 2)
            for (i in 0 until 4) {
                val a = Math.PI * i / 4
                val d = Offset((cos(a) * r).toFloat(), (sin(a) * r).toFloat())
                drawLine(color, c - d, c + d, strokeWidth = this.size.minDimension * 0.15f, cap = StrokeCap.Round)
            }
        }
        "codex" -> Text(">_", style = glyphStyle(size * 0.62f, FontWeight.Bold, FontFamily.Monospace), color = color, textAlign = TextAlign.Center)
        "pi" -> Text("π", style = glyphStyle(size * 0.9f, FontWeight.SemiBold), color = color, textAlign = TextAlign.Center)
        else -> Text(monogram(agent), style = glyphStyle(size * 0.8f, FontWeight.SemiBold), color = color, textAlign = TextAlign.Center)
    }
}

/** Text sized to a box, whatever the user's font scale: avatars are pictures. */
@Composable
private fun glyphStyle(size: Dp, weight: FontWeight = FontWeight.Normal, family: FontFamily? = null): TextStyle {
    val sp = with(LocalDensity.current) { size.toSp() }
    return TextStyle(fontSize = sp, lineHeight = sp, fontWeight = weight, fontFamily = family)
}
