package app.bonfire.ui

import android.annotation.SuppressLint
import android.graphics.Bitmap
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.webkit.WebChromeClient
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowBack
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.Public
import androidx.compose.material.icons.rounded.PublicOff
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.DialogWindowProvider
import androidx.core.view.WindowCompat
import app.bonfire.data.BlobSource
import app.bonfire.net.PortForwards
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.StatePalette
import app.bonfire.ui.theme.palette
import app.bonfire.ui.theme.text

/** A page an agent serves on its machine, opened through the hub (docs/protocol.md §9.6). */
data class PortPage(val port: Int, val path: String)

private val BlobSource.machine get() = session.substringBefore('/')
private val BlobSource.env get() = session.substringAfter('/').substringBefore('/')

/** Under an answer that names ports on the machine: ":5173 · Vite App", opening the page in the app. Owner devices only. */
@Composable
fun PortChips(ports: List<Pair<Int, String>>) {
    val src = LocalBlobSource.current ?: return
    if (!PortForwards.isOwner(src.link)) return
    val p = palette
    val pages = remember { mutableStateMapOf<Int, PortForwards.Page>() }
    var open by remember { mutableStateOf<PortPage?>(null) }
    var checks by remember { mutableIntStateOf(0) }
    LaunchedEffect(ports, checks) {
        for ((port, _) in ports) pages[port] = PortForwards.page(src.link, src.machine, src.env, port)
    }
    LazyRow(horizontalArrangement = Arrangement.spacedBy(Space.s)) {
        items(ports, key = { it.first }) { (port, path) ->
            val page = pages[port]
            val down = page != null && !page.up
            val tint = if (down) p.textTertiary else p.textSecondary
            Row(
                Modifier.minimumInteractiveComponentSize().clip(CircleShape).background(p.card).clickable { open = PortPage(port, path) }
                    .padding(horizontal = Space.m + Space.xxs, vertical = Space.s),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.s),
            ) {
                Icon(if (down) Icons.Rounded.PublicOff else Icons.Rounded.Public, null, tint = tint, modifier = Modifier.size(16.dp))
                val label = when {
                    page?.up == true && page.title.isNotEmpty() -> ":$port · ${page.title}"
                    down -> ":$port · 没在运行"
                    else -> ":$port"
                }
                Text(label, style = MaterialTheme.typography.labelMedium, color = tint, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }
    open?.let { PortPageDialog(src, it) { open = null; checks++ } }
}

/** The page itself: a browser on the phone's end of the tunnel. */
@SuppressLint("SetJavaScriptEnabled")
@Composable
fun PortPageDialog(src: BlobSource, page: PortPage, onClose: () -> Unit) {
    val p = palette
    val context = LocalContext.current
    val key = PortForwards.key(src.link, src.machine, src.env, page.port)
    var url by remember { mutableStateOf<String?>(null) }
    var failed by remember { mutableStateOf<String?>(null) }
    var title by remember { mutableStateOf("") }
    var progress by remember { mutableIntStateOf(0) }
    var canGoBack by remember { mutableStateOf(false) }
    var attempt by remember { mutableIntStateOf(0) }
    val web = remember {
        WebView(context).apply {
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            webViewClient = object : WebViewClient() {
                override fun onPageStarted(view: WebView, u: String?, favicon: Bitmap?) {
                    canGoBack = view.canGoBack()
                }

                override fun onPageFinished(view: WebView, u: String?) {
                    canGoBack = view.canGoBack()
                }

                override fun onReceivedError(view: WebView, req: WebResourceRequest, err: WebResourceError) {
                    if (req.isForMainFrame) failed = PortForwards.failure(key) ?: err.description.toString()
                }
            }
            webChromeClient = object : WebChromeClient() {
                override fun onReceivedTitle(view: WebView, t: String?) {
                    val s = t.orEmpty()
                    // Before a page has one, WebView offers its address.
                    title = if (s.startsWith("127.0.0.1") || s.startsWith("localhost") || s.startsWith("http")) "" else s
                    if (title.isNotEmpty()) PortForwards.remember(title, key)
                }

                override fun onProgressChanged(view: WebView, newProgress: Int) {
                    progress = newProgress
                }
            }
        }
    }
    DisposableEffect(web) { onDispose { web.destroy() } }
    LaunchedEffect(attempt) {
        failed = null
        runCatching { PortForwards.open(src.link, src.machine, src.env, page.port) }
            .onSuccess { local ->
                url = "http://localhost:$local${page.path}"
                web.loadUrl(url!!)
            }
            .onFailure { failed = it.message ?: "打不开" }
    }
    Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        BackHandler { if (web.canGoBack()) web.goBack() else onClose() }
        // The dialog's own window: dark icons over a light page.
        val view = LocalView.current
        LaunchedEffect(p.dark) {
            (view.parent as? DialogWindowProvider)?.window?.let { w ->
                WindowCompat.getInsetsController(w, view).isAppearanceLightStatusBars = !p.dark
            }
        }
        Column(Modifier.fillMaxSize().background(p.page)) {
            Row(Modifier.fillMaxWidth().statusBarsPadding().padding(horizontal = Space.xs), verticalAlignment = Alignment.CenterVertically) {
                IconButton(onClick = onClose) { Icon(Icons.Rounded.Close, "关闭", tint = p.text) }
                Text(
                    title.ifEmpty { ":${page.port}" }, style = MaterialTheme.typography.titleMedium, color = p.text,
                    maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f),
                )
                if (canGoBack) IconButton(onClick = { web.goBack() }) { Icon(Icons.AutoMirrored.Rounded.ArrowBack, "后退", tint = p.text) }
                IconButton(onClick = { if (failed != null || url == null) attempt++ else web.reload() }) {
                    Icon(Icons.Rounded.Refresh, "刷新", tint = p.text)
                }
            }
            if (progress in 1..99) LinearProgressIndicator(progress = { progress / 100f }, Modifier.fillMaxWidth())
            Box(Modifier.weight(1f).fillMaxWidth().navigationBarsPadding()) {
                AndroidView(factory = { web }, modifier = Modifier.fillMaxSize())
                failed?.let { msg ->
                    Column(
                        Modifier.fillMaxSize().background(p.page).padding(Space.l),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(Space.m, Alignment.CenterVertically),
                    ) {
                        Icon(Icons.Rounded.PublicOff, null, tint = p.danger, modifier = Modifier.size(32.dp))
                        Text("打不开 :${page.port}", style = MaterialTheme.typography.titleMedium, color = p.text)
                        Text(msg, style = MaterialTheme.typography.bodyMedium, color = p.textSecondary)
                        Button(onClick = { attempt++ }) { Text("重试") }
                    }
                }
            }
        }
    }
}
