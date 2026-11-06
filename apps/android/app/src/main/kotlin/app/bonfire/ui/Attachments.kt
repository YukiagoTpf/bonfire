package app.bonfire.ui

import android.content.ActivityNotFoundException
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.Folder
import androidx.compose.material.icons.rounded.PhotoCamera
import androidx.compose.material.icons.rounded.PhotoLibrary
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import android.content.Context
import android.content.Intent
import android.text.format.Formatter
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.rememberTransformableState
import androidx.compose.foundation.gestures.transformable
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.runtime.mutableIntStateOf
import app.bonfire.data.FileError
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.offset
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
import androidx.compose.material3.IconButton
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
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
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text
import bonfire.v1.Attachment
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File

/** Where the files of the session on screen come from. */
val LocalBlobSource = staticCompositionLocalOf<BlobSource?> { null }

/** The images the page shows, in order, to swipe through in the viewer (docs/ui-polish.md §4, F4). */
val LocalGallery = staticCompositionLocalOf<(() -> List<Attachment>)?> { null }

fun fileIcon(mime: String): ImageVector = when {
    mime.startsWith("image/") -> Icons.Rounded.Image
    mime.startsWith("video/") -> Icons.Rounded.Movie
    mime == "application/pdf" -> Icons.Rounded.PictureAsPdf
    mime.startsWith("text/") -> Icons.Rounded.Description
    "zip" in mime || "compressed" in mime || "tar" in mime -> Icons.Rounded.FolderZip
    else -> Icons.AutoMirrored.Rounded.InsertDriveFile
}

/**
 * The "+" beside a message box: photos, the camera, files (docs/features.md
 * §4.2). Each pick is read off the main thread, images smaller and without
 * their metadata, the rest as they are, and handed to [onPick]; what cannot
 * be read, or a camera that does not open, is said through [onFail].
 */
@Composable
fun AddFilesKey(enabled: Boolean, onPick: (OutgoingFile) -> Unit, onFail: (String) -> Unit, modifier: Modifier = Modifier) {
    val p = palette
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var adding by remember { mutableStateOf(false) }
    // Numbers the picks that come without a name of their own.
    var picked by remember { mutableIntStateOf(0) }

    fun add(make: () -> OutgoingFile) {
        scope.launch {
            runCatching { withContext(Dispatchers.IO) { make() } }
                .onSuccess(onPick)
                .onFailure { onFail("文件没加上：" + (it.message ?: "读不了这个文件，换一个试试")) }
        }
    }

    fun add(uri: Uri) {
        val mime = context.contentResolver.getType(uri) ?: "application/octet-stream"
        val name = Files.nameOf(context, uri) ?: (if (mime.startsWith("video/")) "video" else "photo") + "-${Files.stamp()}-${++picked}${Files.ext(mime)}"
        add { if (mime.startsWith("image/")) Files.prepareImage(context, uri, name) else Files.copyToTemp(context, uri, name, mime) }
    }

    val pickMedia = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(10)) { uris -> uris.forEach(::add) }
    val pickFiles = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris -> uris.forEach(::add) }
    var shot by remember { mutableStateOf<File?>(null) }
    val camera = rememberLauncherForActivityResult(ActivityResultContracts.TakePicture()) { ok ->
        val f = shot ?: return@rememberLauncherForActivityResult
        if (ok) add { Files.prepareImage(context, Uri.fromFile(f), f.name) }
    }

    Box(modifier) {
        RoundKey("添加照片或文件", { adding = true }, p.card, enabled = enabled) {
            Icon(Icons.Rounded.Add, null, tint = p.text, modifier = Modifier.size(24.dp))
        }
        DropdownMenu(expanded = adding, onDismissRequest = { adding = false }) {
            DropdownMenuItem(
                text = { Text("照片") }, leadingIcon = { Icon(Icons.Rounded.PhotoLibrary, null) },
                onClick = {
                    adding = false
                    pickMedia.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageAndVideo))
                },
            )
            DropdownMenuItem(
                text = { Text("拍照") }, leadingIcon = { Icon(Icons.Rounded.PhotoCamera, null) },
                onClick = {
                    adding = false
                    val f = Files.cameraFile(context)
                    shot = f
                    runCatching { camera.launch(FileProvider.getUriForFile(context, context.packageName + ".files", f)) }
                        .onFailure { onFail("打不开相机，可以从照片里选") }
                },
            )
            DropdownMenuItem(
                text = { Text("文件") }, leadingIcon = { Icon(Icons.Rounded.Folder, null) },
                onClick = { adding = false; pickFiles.launch(arrayOf("*/*")) },
            )
        }
    }
}

/** The files waiting to go with the message, above the box. */
@Composable
fun OutgoingFiles(files: List<OutgoingFile>, onRemove: (OutgoingFile) -> Unit, onRetry: (OutgoingFile) -> Unit, modifier: Modifier = Modifier) {
    // Room above and to the right for the remove keys, which reach past their thumbnails.
    LazyRow(modifier, horizontalArrangement = Arrangement.spacedBy(Space.m), contentPadding = PaddingValues(top = Space.s, end = Space.s)) {
        items(files, key = { it.id }) { f -> OutgoingChip(f, { onRemove(f) }, { onRetry(f) }, Modifier.animateItem()) }
    }
}

@Composable
private fun OutgoingChip(f: OutgoingFile, onRemove: () -> Unit, onRetry: () -> Unit, modifier: Modifier = Modifier) {
    val p = palette
    Box(modifier.padding(top = Space.l, end = Space.l)) {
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
        // A small badge on the corner, inside a key that takes 48 dp to hit (docs/ui-guidelines.md 2.2).
        IconButton(onRemove, Modifier.align(Alignment.TopEnd).offset(x = 19.dp, y = (-19).dp)) {
            Box(Modifier.size(22.dp).clip(CircleShape).background(Color.Black.copy(alpha = 0.6f)), contentAlignment = Alignment.Center) {
                Icon(Icons.Rounded.Close, "去掉 ${f.name}", tint = Color.White, modifier = Modifier.size(14.dp))
            }
        }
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
            items(if (end) images.reversed() else images, key = { it.blob_id }) { BlobImage(it, height * 0.8f, set = images) }
        }
    }
}

/**
 * An image from the hub; full screen on a tap, swiping through the page's
 * images, or through [set] when the page doesn't show this one.
 */
@Composable
fun BlobImage(a: Attachment, height: Dp, set: List<Attachment> = emptyList()) {
    val src = LocalBlobSource.current
    val gallery = LocalGallery.current
    val px = with(LocalDensity.current) { (height * 1.8f).roundToPx() }
    val thumb by produceState<Result<ImageBitmap>?>(null, a.blob_id, src) {
        value = if (src == null || a.blob_id.isEmpty()) Result.failure(IllegalStateException()) else runCatching { Files.thumbnail(src, a, px) }
    }
    val viewer = LocalImageViewer.current
    var viewing by remember { mutableStateOf<List<Attachment>?>(null) }
    val width = if (a.width > 0 && a.height > 0) minOf(height * (a.width.toFloat() / a.height), height * 1.8f) else height
    Box(
        Modifier.size(width, height).clip(RoundedCornerShape(Radius.bubble)).background(palette.card)
            .clickable(enabled = thumb?.isSuccess == true) {
                val page = gallery?.invoke().orEmpty()
                val all = when {
                    page.any { it.blob_id == a.blob_id } -> page
                    set.any { it.blob_id == a.blob_id } -> set
                    else -> listOf(a)
                }
                if (viewer != null) viewer(all, all.indexOfFirst { it.blob_id == a.blob_id }.coerceAtLeast(0)) else viewing = all
            },
        contentAlignment = Alignment.Center,
    ) {
        val r = thumb
        when {
            r == null -> CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp, color = palette.textTertiary)
            r.isSuccess -> Image(r.getOrThrow(), "图片", Modifier.fillMaxSize(), contentScale = ContentScale.Crop)
            else -> Icon(Icons.Rounded.BrokenImage, "图片打不开", tint = palette.textTertiary)
        }
    }
    viewing?.let { all -> if (src != null) ImageViewer(src, all, all.indexOfFirst { it.blob_id == a.blob_id }.coerceAtLeast(0)) { viewing = null } }
}

/**
 * Opens images full screen from the page rather than from the row that
 * shows them: an update that rebuilds the row would close the viewer
 * (docs/ui-research.md R8). Null outside a page that holds one.
 */
val LocalImageViewer = staticCompositionLocalOf<((List<Attachment>, Int) -> Unit)?> { null }

/** Holds the full-screen images of what [content] shows. */
@Composable
fun ImageViewerHost(content: @Composable () -> Unit) {
    val src = LocalBlobSource.current
    var viewing by remember { mutableStateOf<Pair<List<Attachment>, Int>?>(null) }
    val open = remember { { all: List<Attachment>, at: Int -> viewing = all to at } }
    CompositionLocalProvider(LocalImageViewer provides open) { content() }
    viewing?.let { (all, at) -> if (src != null) ImageViewer(src, all, at) { viewing = null } }
}

/**
 * Images full screen, swiping from one to the next (docs/ui-polish.md §4,
 * F4): pinch to zoom, double tap to zoom in or back, tap to close.
 */
@Composable
private fun ImageViewer(src: BlobSource, images: List<Attachment>, start: Int, onClose: () -> Unit) {
    val pager = rememberPagerState(start) { images.size }
    var zoomed by remember { mutableStateOf(false) }
    Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        Box(Modifier.fillMaxSize().background(Color.Black)) {
            HorizontalPager(pager, Modifier.fillMaxSize(), beyondViewportPageCount = 1, userScrollEnabled = !zoomed, key = { images[it].blob_id }) { i ->
                ZoomableImage(src, images[i], onClose) { if (i == pager.currentPage) zoomed = it }
            }
            if (images.size > 1) {
                Text(
                    "${pager.currentPage + 1} / ${images.size}", style = MaterialTheme.typography.labelMedium, color = Color.White.copy(alpha = 0.8f),
                    modifier = Modifier.align(Alignment.BottomCenter).windowInsetsPadding(WindowInsets.navigationBars).padding(bottom = Space.l),
                )
            }
        }
    }
}

@Composable
private fun ZoomableImage(src: BlobSource, a: Attachment, onClose: () -> Unit, onZoomed: (Boolean) -> Unit) {
    val full by produceState<ImageBitmap?>(null, a.blob_id) {
        value = runCatching { withContext(Dispatchers.IO) { Files.decode(Files.file(src, a), 4096).asImageBitmap() } }.getOrNull()
    }
    var scale by remember { mutableFloatStateOf(1f) }
    var offset by remember { mutableStateOf(Offset.Zero) }
    fun zoom(to: Float) {
        scale = to
        if (to == 1f) offset = Offset.Zero
        onZoomed(to > 1f)
    }
    val gestures = rememberTransformableState { _, z, pan, _ ->
        zoom((scale * z).coerceIn(1f, 6f))
        if (scale > 1f) offset += pan
    }
    Box(
        Modifier.fillMaxSize()
            .pointerInput(Unit) {
                detectTapGestures(onTap = { onClose() }, onDoubleTap = { zoom(if (scale > 1f) 1f else 2.5f) })
            }
            // Unzoomed, a swipe turns the page.
            .transformable(gestures, canPan = { scale > 1f }),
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

/** Images an answer names, shown in place: fetched from the computer as they come into view (docs/features.md §4.4). */
@Composable
fun NamedImages(paths: List<String>) {
    if (paths.size == 1) {
        NamedImage(paths[0], 150.dp)
    } else {
        LazyRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            items(paths, key = { it }) { NamedImage(it, 120.dp) }
        }
    }
}

@Composable
private fun NamedImage(path: String, height: Dp) {
    val src = LocalBlobSource.current ?: return
    val p = palette
    var tries by remember { mutableIntStateOf(0) }
    val got by produceState<Result<Attachment>?>(null, path, tries) {
        value = null
        value = runCatching { Files.fetch(src, path) }.mapCatching { if (it.isImage) it else throw FileError("不是图片") }
    }
    val r = got
    when {
        r == null -> Box(
            Modifier.size(height * 1.3f, height).clip(RoundedCornerShape(Radius.bubble)).background(p.card),
            contentAlignment = Alignment.Center,
        ) { CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp, color = p.textTertiary) }
        r.isSuccess -> BlobImage(r.getOrThrow(), height)
        else -> Row(
            Modifier.minimumInteractiveComponentSize().clip(CircleShape).background(p.card).clickable(onClickLabel = "再试一次") { tries++ }
                .padding(horizontal = Space.l, vertical = Space.s),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Icon(Icons.Rounded.BrokenImage, null, tint = p.textSecondary, modifier = Modifier.size(16.dp))
            Text(
                "${path.substringAfterLast('/').substringAfterLast('\\')}：${r.exceptionOrNull()?.message ?: "打不开"}，点一下再试",
                style = MaterialTheme.typography.labelMedium, color = p.textSecondary, maxLines = 1,
            )
        }
    }
}

/** A file that is not an image: name, size; opens in the app's page if HTML, else in the app that handles it. */
@Composable
fun FileCard(a: Attachment) {
    val src = LocalBlobSource.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val p = palette
    var loading by remember { mutableStateOf(false) }
    var failed by remember { mutableStateOf<String?>(null) }
    var playing by remember { mutableStateOf(false) }
    var page by remember { mutableStateOf<File?>(null) }
    fun open() {
        loading = true
        failed = null
        scope.launch {
            failed = runCatching {
                val f = Files.file(src!!, a)
                if (isHtml(a.mime, a.name)) page = f else openFile(context, f, a.mime)
            }.exceptionOrNull()?.let { it.message ?: "打不开" }
            loading = false
        }
    }
    Row(
        Modifier.widthIn(max = 280.dp).clip(RoundedCornerShape(Radius.bubble)).background(p.bubble)
            .clickable(enabled = !loading && src != null) { if (a.mime.startsWith("video/")) playing = true else open() }
            .padding(horizontal = Space.l, vertical = Space.m),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m),
    ) {
        Box(Modifier.width(26.dp), contentAlignment = Alignment.Center) {
            if (loading) CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = p.textSecondary)
            else Icon(fileIcon(a.mime), null, tint = p.textSecondary)
        }
        Column {
            Text(a.name, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
            Text(
                failed ?: Formatter.formatShortFileSize(context, a.size), style = MaterialTheme.typography.labelSmall,
                color = if (failed == null) p.textSecondary else p.danger,
            )
        }
    }
    if (playing && src != null) VideoPlayer(src, a, onOtherApp = { open() }) { playing = false }
    page?.let { HtmlPageDialog(it) { page = null } }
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
    var page by remember { mutableStateOf<File?>(null) }
    val viewer = LocalImageViewer.current
    LazyRow(horizontalArrangement = Arrangement.spacedBy(Space.s)) {
        items(paths, key = { it }) { path ->
            val error = failed[path]
            Row(
                Modifier.minimumInteractiveComponentSize().clip(CircleShape).background(p.card)
                    .clickable(enabled = loading == null) {
                        loading = path
                        failed = failed - path
                        scope.launch {
                            runCatching {
                                val a = Files.fetch(src, path)
                                when {
                                    a.mime.startsWith("image/") -> viewer?.invoke(listOf(a), 0) ?: run { viewing = a }
                                    a.mime.startsWith("video/") -> playing = a
                                    isHtml(a.mime, a.name) -> page = Files.file(src, a)
                                    else -> openFile(context, Files.file(src, a), a.mime)
                                }
                            }.onFailure { failed = failed + (path to (it.message ?: "打不开")) }
                            loading = null
                        }
                    }
                    .padding(horizontal = Space.l, vertical = Space.s),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s),
            ) {
                if (loading == path) {
                    CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = p.textSecondary)
                } else {
                    val ext = path.substringAfterLast('.', "").lowercase()
                    val mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext) ?: ""
                    Icon(fileIcon(mime), null, tint = if (error == null) p.textSecondary else p.danger, modifier = Modifier.size(16.dp))
                }
                Text(
                    error ?: "查看 ${path.substringAfterLast('/').substringAfterLast('\\')}", style = MaterialTheme.typography.labelMedium,
                    color = if (error == null) p.textSecondary else p.danger, maxLines = 1,
                )
            }
        }
    }
    viewing?.let { ImageViewer(src, listOf(it), 0) { viewing = null } }
    page?.let { HtmlPageDialog(it) { page = null } }
    playing?.let { v ->
        VideoPlayer(src, v, onOtherApp = { scope.launch { runCatching { openFile(context, Files.file(src, v), v.mime) } } }) { playing = null }
    }
}
