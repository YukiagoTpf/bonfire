package app.bonfire.ui

import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.takeOrElse
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.em
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.palette
import com.mikepenz.markdown.m3.Markdown
import com.mikepenz.markdown.m3.markdownColor
import com.mikepenz.markdown.m3.markdownTypography

/**
 * An answer or plan in Markdown, on the app's type scale: headings stay
 * near the body size (the library's defaults are display sizes), inline
 * code is the body in monospace on a light well.
 */
@Composable
fun MarkdownText(text: String, modifier: Modifier = Modifier, small: Boolean = false, color: Color = Color.Unspecified) {
    val t = MaterialTheme.typography
    val body = if (small) t.bodyMedium else t.bodyLarge
    val p = palette
    Markdown(
        content = text,
        modifier = modifier,
        typography = markdownTypography(
            h1 = t.titleLarge, h2 = t.titleMedium, h3 = t.titleSmall,
            h4 = t.titleSmall, h5 = t.titleSmall, h6 = t.titleSmall,
            text = body, paragraph = body, ordered = body, bullet = body, list = body, quote = body.copy(color = p.textSecondary),
            code = Mono, inlineCode = body.copy(fontFamily = FontFamily.Monospace, fontSize = 0.9.em),
            table = body,
        ),
        colors = markdownColor(text = color.takeOrElse { p.text }, codeBackground = p.well, inlineCodeBackground = p.well, dividerColor = p.separator),
    )
}
