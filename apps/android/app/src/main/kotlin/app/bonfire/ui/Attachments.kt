package app.bonfire.ui

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.text.format.Formatter
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.rememberTransformableState
import androidx.compose.foundation.gestures.transformable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.InsertDriveFile
import androidx.compose.material.icons.rounded.BrokenImage
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.Description
import androidx.compose.material.icons.rounded.FolderZip
import androidx.compose.material.icons.rounded.Image
import androidx.compose.material.icons.rounded.Movie
import androidx.compose.material.icons.rounded.PictureAsPdf
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.FileProvider
import app.bonfire.data.BlobSource
import app.bonfire.data.Files
import app.bonfire.data.OutgoingFile
import android.webkit.MimeTypeMap
import app.bonfire.data.isImage
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import bonfire.v1.Attachment
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File

/** Where the files of the session on screen come from. */
val LocalBlobSource = staticCompositionLocalOf<BlobSource?> { null }

fun fileIcon(mime: String): ImageVector = when {
    mime.startsWith("image/") -> Icons.Rounded.Image
    mime.startsWith("video/") -> Icons.Rounded.Movie
    mime == "application/pdf" -> Icons.Rounded.PictureAsPdf
    mime.startsWith("text/") -> Icons.Rounded.Description
    "zip" in mime || "compressed" in mime || "tar" in mime -> Icons.Rounded.FolderZip
    else -> Icons.AutoMirrored.Rounded.InsertDriveFile
}

/** The files waiting to go with the message, above the box. */
@Composable
fun OutgoingFiles(files: List<OutgoingFile>, onRemove: (OutgoingFile) -> Unit, onRetry: (OutgoingFile) -> Unit, modifier: Modifier = Modifier) {
    LazyRow(modifier, horizontalArrangement = Arrangement.spacedBy(Space.m)) {
        items(files, key = { it.id }) { f -> OutgoingChip(f, { onRemove(f) }, { onRetry(f) }, Modifier.animateItem()) }
    }
}

@Composable
private fun OutgoingChip(f: OutgoingFile, onRemove: () -> Unit, onRetry: () -> Unit, modifier: Modifier = Modifier) {
    val p = palette
    Box(modifier.padding(top = 6.dp, end = 6.dp)) {
        Box(
            Modifier.size(64.dp).clip(RoundedCornerShape(Radius.control)).background(p.card)
                .clickable(enabled = f.error != null, onClick = onRetry),
            contentAlignment = Alignment.Center,
        ) {
            val thumb = f.thumb
            if (thumb != null) {
                Image(thumb, null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop)
            } else {
                Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.padding(6.dp)) {
                    Icon(fileIcon(f.mime), null, tint = p.textSecondary, modifier = Modifier.size(22.dp))
                    Text(f.name, style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                }
            }
            when {
                f.error != null -> Box(Modifier.fillMaxSize().background(Color.Black.copy(alpha = 0.35f)), contentAlignment = Alignment.Center) {
                    Icon(Icons.Rounded.Refresh, "重试：${f.error}", tint = Color.White, modifier = Modifier.size(26.dp))
                }
                f.sent == null -> Box(Modifier.fillMaxSize().background(Color.Black.copy(alpha = 0.25f)), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator({ f.progress.coerceAtLeast(0.02f) }, Modifier.size(26.dp), color = Color.White, strokeWidth = 3.dp)
                }
            }
        }
        Box(
            Modifier.align(Alignment.TopEnd).padding(top = 0.dp).size(22.dp).clip(CircleShape)
                .background(Color.Black.copy(alpha = 0.6f)).clickable(onClick = onRemove)
                .graphicsLayer { translationX = 6.dp.toPx(); translationY = -6.dp.toPx() },
            contentAlignment = Alignment.Center,
        ) { Icon(Icons.Rounded.Close, "去掉", tint = Color.White, modifier = Modifier.size(14.dp)) }
    }
}

/** Files that came with a message: images first, then the rest as cards. */
@Composable
fun AttachmentList(attachments: List<Attachment>, end: Boolean = true) {
    val images = attachments.filter { it.isImage }
    Column(horizontalAlignment = if (end) Alignment.End else Alignment.Start, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (images.isNotEmpty()) ImageRow(images, end = end)
        for (a in attachments.filterNot { it.isImage }) FileCard(a)
    }
}

/** Images side by side; scrolls when they do not fit. */
@Composable
fun ImageRow(images: List<Attachment>, height: Dp = 150.dp, end: Boolean = false) {
    if (images.size == 1) {
        BlobImage(images[0], height)
    } else {
        LazyRow(
            horizontalArrangement = Arrangement.spacedBy(6.dp, if (end) Alignment.End else Alignment.Start),
            reverseLayout = end,
        ) {
            items(if (end) images.reversed() else images, key = { it.blob_id }) { BlobImage(it, height * 0.8f) }
        }
    }
}

/** An image from the hub; full screen on a tap. */
@Composable
fun BlobImage(a: Attachment, height: Dp) {
    val src = LocalBlobSource.current
    val px = with(LocalDensity.current) { (height * 1.8f).roundToPx() }
    val thumb by produceState<Result<ImageBitmap>?>(null, a.blob_id, src) {
        value = if (src == null || a.blob_id.isEmpty()) Result.failure(IllegalStateException()) else runCatching { Files.thumbnail(src, a, px) }
    }
    var viewing by remember { mutableStateOf(false) }
    val width = if (a.width > 0 && a.height > 0) minOf(height * (a.width.toFloat() / a.height), height * 1.8f) else height
    Box(
        Modifier.size(width, height).clip(RoundedCornerShape(Radius.bubble)).background(palette.card)
            .clickable(enabled = thumb?.isSuccess == true) { viewing = true },
        contentAlignment = Alignment.Center,
    ) {
        val r = thumb
        when {
            r == null -> CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp, color = palette.textTertiary)
            r.isSuccess -> Image(r.getOrThrow(), "图片", Modifier.fillMaxSize(), contentScale = ContentScale.Crop)
            else -> Icon(Icons.Rounded.BrokenImage, "图片打不开", tint = palette.textTertiary)
        }
    }
    if (viewing && src != null) ImageViewer(src, a) { viewing = false }
}

/** An image full screen: pinch to zoom, double tap to zoom in or back, tap to close. */
@Composable
private fun ImageViewer(src: BlobSource, a: Attachment, onClose: () -> Unit) {
    val full by produceState<ImageBitmap?>(null, a.blob_id) {
        value = runCatching { withContext(Dispatchers.IO) { Files.decode(Files.file(src, a), 4096).asImageBitmap() } }.getOrNull()
    }
    var scale by remember { mutableFloatStateOf(1f) }
    var offset by remember { mutableStateOf(Offset.Zero) }
    val zoom = rememberTransformableState { _, z, pan, _ ->
        scale = (scale * z).coerceIn(1f, 6f)
        offset = if (scale == 1f) Offset.Zero else offset + pan
    }
    Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        Box(
            Modifier.fillMaxSize().background(Color.Black)
                .pointerInput(Unit) {
                    detectTapGestures(
                        onTap = { onClose() },
                        onDoubleTap = { if (scale > 1f) { scale = 1f; offset = Offset.Zero } else scale = 2.5f },
                    )
                }
                .transformable(zoom),
            contentAlignment = Alignment.Center,
        ) {
            val img = full
            if (img == null) {
                CircularProgressIndicator(color = Color.White)
            } else {
                Image(
                    img, "图片", Modifier.fillMaxSize().graphicsLayer {
                        scaleX = scale; scaleY = scale; translationX = offset.x; translationY = offset.y
                    },
                    contentScale = ContentScale.Fit,
                )
            }
        }
    }
}

/** A file that is not an image: name, size; opens in the app that handles it. */
@Composable
fun FileCard(a: Attachment) {
    val src = LocalBlobSource.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val p = palette
    var loading by remember { mutableStateOf(false) }
    var failed by remember { mutableStateOf<String?>(null) }
    var playing by remember { mutableStateOf(false) }
    fun open() {
        loading = true
        failed = null
        scope.launch {
            failed = runCatching { openFile(context, Files.file(src!!, a), a.mime) }.exceptionOrNull()?.let { it.message ?: "打不开" }
            loading = false
        }
    }
    Row(
        Modifier.widthIn(max = 280.dp).clip(RoundedCornerShape(Radius.bubble)).background(p.bubble)
            .clickable(enabled = !loading && src != null) { if (a.mime.startsWith("video/")) playing = true else open() }
            .padding(horizontal = 12.dp, vertical = 9.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Box(Modifier.width(26.dp), contentAlignment = Alignment.Center) {
            if (loading) CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = p.textSecondary)
            else Icon(fileIcon(a.mime), null, tint = p.textSecondary)
        }
        Column {
            Text(a.name, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
            Text(
                failed ?: Formatter.formatShortFileSize(context, a.size), style = MaterialTheme.typography.labelSmall,
                color = if (failed == null) p.textSecondary else StatePalette.needsYou.text(),
            )
        }
    }
    if (playing && src != null) VideoPlayer(src, a, onOtherApp = { open() }) { playing = false }
}

/** Opens a fetched file in the app that handles its type (a PDF reader, a video it cannot play). */
private fun openFile(context: Context, f: File, mime: String) {
    val uri = FileProvider.getUriForFile(context, context.packageName + ".files", f)
    val view = Intent(Intent.ACTION_VIEW).setDataAndType(uri, mime).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    try {
        context.startActivity(Intent.createChooser(view, f.name))
    } catch (_: ActivityNotFoundException) {
        throw IllegalStateException("没有能打开它的应用")
    }
}

/** Files an answer names: fetched from the computer only when tapped (docs/features.md §4.4). */
@Composable
fun NamedFiles(paths: List<String>) {
    val src = LocalBlobSource.current ?: return
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val p = palette
    var loading by remember { mutableStateOf<String?>(null) }
    var failed by remember { mutableStateOf(mapOf<String, String>()) }
    var viewing by remember { mutableStateOf<Attachment?>(null) }
    var playing by remember { mutableStateOf<Attachment?>(null) }
    LazyRow(horizontalArrangement = Arrangement.spacedBy(Space.s)) {
        items(paths, key = { it }) { path ->
            val error = failed[path]
            Row(
                Modifier.clip(CircleShape).background(p.card)
                    .clickable(enabled = loading == null) {
                        loading = path
                        failed = failed - path
                        scope.launch {
                            runCatching {
                                val a = Files.fetch(src, path)
                                when {
                                    a.mime.startsWith("image/") -> viewing = a
                                    a.mime.startsWith("video/") -> playing = a
                                    else -> openFile(context, Files.file(src, a), a.mime)
                                }
                            }.onFailure { failed = failed + (path to (it.message ?: "打不开")) }
                            loading = null
                        }
                    }
                    .padding(horizontal = 10.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                if (loading == path) {
                    CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = p.textSecondary)
                } else {
                    val ext = path.substringAfterLast('.', "").lowercase()
                    val mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext) ?: ""
                    Icon(fileIcon(mime), null, tint = if (error == null) p.textSecondary else StatePalette.needsYou.text(), modifier = Modifier.size(16.dp))
                }
                Text(
                    error ?: "查看 ${path.substringAfterLast('/').substringAfterLast('\\')}", style = MaterialTheme.typography.labelMedium,
                    color = if (error == null) p.textSecondary else StatePalette.needsYou.text(), maxLines = 1,
                )
            }
        }
    }
    viewing?.let { ImageViewer(src, it) { viewing = null } }
    playing?.let { v ->
        VideoPlayer(src, v, onOtherApp = { scope.launch { runCatching { openFile(context, Files.file(src, v), v.mime) } } }) { playing = null }
    }
}
