package app.bonfire.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.painter.Painter
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import app.bonfire.ui.theme.palette
import kotlin.math.cos
import kotlin.math.sin

/*
 * Avatars (docs/layout.md §5). A session wears its task's emoji, or its
 * project's monogram until it has one, with its agent's mark in the corner;
 * in persona mode the persona's picture, with the emoji in the corner. A
 * project wears its monogram. Colours come from the project's name, from a
 * palette that keeps clear of red, amber, green and grey: those are the
 * states' (docs/architecture.md §5.5).
 */

/** Which picture leads (docs/layout.md §5): the task's emoji, or who does it. */
enum class AvatarMode { TASK, PERSONA }

/** Blues, violets and magentas: none reads as a state's colour, all carry white letters. */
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
 * A name's first letter for its tile: the first letter or digit, upper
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

/**
 * The family a session's persona comes from (docs/layout.md §5): by its
 * model, else by its agent. "Claude", "GPT", "DeepSeek", …
 */
fun personaFamily(model: String, agent: String): String {
    val m = model.lowercase().substringAfterLast('/')
    return when {
        m.startsWith("claude") || m.startsWith("opus") || m.startsWith("sonnet") || m.startsWith("haiku") -> "Claude"
        m.startsWith("gpt") || m.startsWith("codex") || Regex("^o\\d").containsMatchIn(m) -> "GPT"
        "deepseek" in m -> "DeepSeek"
        "gemini" in m -> "Gemini"
        "kimi" in m || "moonshot" in m -> "Kimi"
        "qwen" in m -> "Qwen"
        "glm" in m -> "GLM"
        "grok" in m -> "Grok"
        else -> when (agent) {
            "claude" -> "Claude"
            "codex" -> "GPT"
            else -> agentLabel(agent).ifBlank { "?" }
        }
    }
}

/**
 * A session's face. Task mode: the task's [emoji], else the [project]'s
 * monogram tile, with the [agent]'s mark (or the persona's small picture)
 * in the corner. Persona mode: the [persona] picture, else its family's
 * initial in a circle, with the emoji in the corner. Its state is never
 * drawn on it: the row's dot says that.
 */
@Composable
fun SessionAvatar(
    project: String,
    agent: String,
    model: String = "",
    emoji: String? = null,
    persona: Painter? = null,
    mode: AvatarMode = AvatarMode.TASK,
    size: Dp = 40.dp,
    modifier: Modifier = Modifier,
) {
    val badge = size * 0.46f
    Box(modifier.size(size + badge * 0.18f)) {
        Box(Modifier.size(size)) {
            when (mode) {
                AvatarMode.TASK -> if (!emoji.isNullOrBlank()) EmojiTile(emoji, project, size) else MonogramTile(project, size)
                AvatarMode.PERSONA -> if (persona != null) {
                    Image(persona, null, contentScale = ContentScale.Crop, modifier = Modifier.size(size).clip(CircleShape))
                } else {
                    val family = personaFamily(model, agent)
                    MonogramTile(family, size, shape = CircleShape)
                }
            }
        }
        val p = palette
        Box(
            Modifier.align(Alignment.BottomEnd).size(badge).clip(CircleShape).background(p.card).border(1.5.dp, p.card, CircleShape),
            contentAlignment = Alignment.Center,
        ) {
            when (mode) {
                AvatarMode.TASK -> if (persona != null) {
                    Image(persona, null, contentScale = ContentScale.Crop, modifier = Modifier.size(badge).clip(CircleShape))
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

/** A project's face: its monogram on its colour. */
@Composable
fun ProjectAvatar(name: String, size: Dp = 40.dp, modifier: Modifier = Modifier) {
    Box(modifier) { MonogramTile(name, size) }
}

@Composable
private fun MonogramTile(name: String, size: Dp, shape: androidx.compose.ui.graphics.Shape = RoundedCornerShape(size * 0.28f)) {
    Box(Modifier.size(size).clip(shape).background(avatarColor(name)), contentAlignment = Alignment.Center) {
        Text(monogram(name), style = glyphStyle(size * 0.46f, FontWeight.SemiBold), color = Color.White, textAlign = TextAlign.Center)
    }
}

@Composable
private fun EmojiTile(emoji: String, project: String, size: Dp) {
    val tint = avatarColor(project).copy(alpha = if (palette.dark) 0.30f else 0.14f)
    Box(Modifier.size(size).clip(RoundedCornerShape(size * 0.28f)).background(tint), contentAlignment = Alignment.Center) {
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
