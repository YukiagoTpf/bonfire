package app.bonfire.ui

import android.annotation.SuppressLint
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.webkit.CookieManager
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebStorage
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.Share
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.DialogWindowProvider
import androidx.core.content.FileProvider
import androidx.core.view.WindowCompat
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import java.io.ByteArrayInputStream
import java.io.File
import java.io.FileInputStream
import java.net.URI

/** Whether a file opens in the app's own page rather than another app: HTML, by type or by name. */
fun isHtml(mime: String, name: String): Boolean {
    val type = mime.substringBefore(';').trim().lowercase()
    val n = name.lowercase()
    return type == "text/html" || n.endsWith(".html") || n.endsWith(".htm")
}

/**
 * Where an HTML file is served from inside its page. A reserved name
 * (RFC 2606) that never resolves, so the page has an origin of its own,
 * apart from every real site and from the app's files.
 */
const val HTML_HOST = "file.bonfire.invalid"
const val HTML_URL = "https://$HTML_HOST/"

/** What becomes of a navigation in an HTML file's page. */
enum class HtmlNav { Allow, Browser, Block }

/**
 * A navigation the page starts: anchors within the file go ahead; a link
 * to a site the user taps goes to the browser, the page staying put; frames
 * from sites load; everything else (other schemes, other files, a page
 * sending itself off without a tap) is stopped.
 */
fun htmlNavigation(url: String, mainFrame: Boolean, userGesture: Boolean): HtmlNav {
    val u = runCatching { URI(url) }.getOrNull() ?: return HtmlNav.Block
    val scheme = u.scheme?.lowercase()
    return when {
        u.host?.lowercase() == HTML_HOST -> if (mainFrame && isThisFile(u) && u.rawFragment != null) HtmlNav.Allow else HtmlNav.Block
        scheme == "http" || scheme == "https" -> when {
            !mainFrame -> HtmlNav.Allow
            userGesture -> HtmlNav.Browser
            else -> HtmlNav.Block
        }
        // An empty frame the page fills itself.
        scheme == "about" && !mainFrame -> HtmlNav.Allow
        else -> HtmlNav.Block
    }
}

/** What answers a request from an HTML file's page. */
enum class HtmlLoad { Page, Network, Block }

/** The file itself for the page, sites for what it loads from them (scripts, images), nothing else. */
fun htmlRequest(url: String, mainFrame: Boolean): HtmlLoad {
    val u = runCatching { URI(url) }.getOrNull() ?: return HtmlLoad.Block
    val scheme = u.scheme?.lowercase()
    return when {
        u.host?.lowercase() == HTML_HOST -> if (mainFrame && isThisFile(u)) HtmlLoad.Page else HtmlLoad.Block
        scheme == "http" || scheme == "https" -> HtmlLoad.Network
        else -> HtmlLoad.Block
    }
}

private fun isThisFile(u: URI) =
    u.scheme?.lowercase() == "https" && u.host?.lowercase() == HTML_HOST && u.port == -1 &&
        u.rawPath.orEmpty().let { it.isEmpty() || it == "/" } && u.rawQuery == null

/** The page's <title>; the file's name until it has one (WebView offers the address before that). */
fun htmlTitle(title: String?, name: String): String {
    val t = title.orEmpty().trim()
    return if (t.isEmpty() || t.startsWith(HTML_HOST) || t.startsWith("https://") || t.startsWith("http://") || t.startsWith("about:")) name else t
}

/**
 * An HTML file from a session, with its scripts running (bonfire share
 * sends pages whose tabs need them). The page gets no way into the app:
 * no JavaScript interface, no files but this one, no cookies from other
 * sites; what it stores is cleared when it closes.
 */
@SuppressLint("SetJavaScriptEnabled")
@Composable
fun HtmlPageDialog(file: File, onClose: () -> Unit) {
    val p = palette
    val context = LocalContext.current
    var title by remember { mutableStateOf(file.name) }
    var progress by remember { mutableIntStateOf(0) }
    val web = remember {
        WebView(context).apply {
            settings.javaScriptEnabled = true
            // Pages keep their tab or theme in localStorage and break without it; cleared on close.
            settings.domStorageEnabled = true
            settings.allowFileAccess = false
            settings.allowContentAccess = false
            settings.cacheMode = WebSettings.LOAD_NO_CACHE
            settings.setGeolocationEnabled(false)
            CookieManager.getInstance().setAcceptThirdPartyCookies(this, false)
            webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(view: WebView, req: WebResourceRequest): Boolean =
                    when (htmlNavigation(req.url.toString(), req.isForMainFrame, req.hasGesture())) {
                        HtmlNav.Allow -> false
                        HtmlNav.Browser -> { openInBrowser(view.context, req.url); true }
                        HtmlNav.Block -> true
                    }

                override fun shouldInterceptRequest(view: WebView, req: WebResourceRequest): WebResourceResponse? =
                    when (htmlRequest(req.url.toString(), req.isForMainFrame)) {
                        HtmlLoad.Page -> runCatching {
                            // No charset given, so the file's own <meta charset> holds.
                            WebResourceResponse("text/html", null, 200, "OK", mapOf("Cache-Control" to "no-store"), FileInputStream(file))
                        }.getOrElse { blocked() }
                        HtmlLoad.Network -> null
                        HtmlLoad.Block -> blocked()
                    }
            }
            webChromeClient = object : WebChromeClient() {
                override fun onReceivedTitle(view: WebView, t: String?) {
                    title = htmlTitle(t, file.name)
                }

                override fun onProgressChanged(view: WebView, newProgress: Int) {
                    progress = newProgress
                }
            }
            loadUrl(HTML_URL)
        }
    }
    DisposableEffect(web) {
        onDispose {
            web.stopLoading()
            web.clearCache(true)
            web.destroy()
            forgetHtmlSite()
        }
    }
    Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        // Back steps through the page's anchors first (docs/ui-guidelines.md 8.1).
        BackHandler { if (web.canGoBack()) web.goBack() else onClose() }
        // The dialog's own window: dark icons over a light page.
        val view = LocalView.current
        LaunchedEffect(p.dark) {
            (view.parent as? DialogWindowProvider)?.window?.let { w ->
                WindowCompat.getInsetsController(w, view).isAppearanceLightStatusBars = !p.dark
            }
        }
        Column(Modifier.fillMaxSize().background(p.page).windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Horizontal))) {
            Row(Modifier.fillMaxWidth().statusBarsPadding().padding(horizontal = Space.xs), verticalAlignment = Alignment.CenterVertically) {
                // An × like the port page: a page with its own history is not a sheet to swipe away.
                IconButton(onClick = onClose) { Icon(Icons.Rounded.Close, "关闭页面", tint = p.text) }
                Text(
                    title, style = MaterialTheme.typography.titleMedium, color = p.text,
                    maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f),
                )
                IconButton(onClick = { shareFile(context, file, "text/html") }) { Icon(Icons.Rounded.Share, "分享这个文件", tint = p.text) }
            }
            if (progress in 1..99) LinearProgressIndicator(progress = { progress / 100f }, Modifier.fillMaxWidth())
            Box(Modifier.weight(1f).fillMaxWidth().windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Bottom))) {
                AndroidView(factory = { web }, modifier = Modifier.fillMaxSize())
            }
        }
    }
}

private fun blocked() = WebResourceResponse("text/plain", "utf-8", 404, "Not Found", emptyMap(), ByteArrayInputStream(ByteArray(0)))

/** Drops what the page stored: its localStorage and the like, and its cookies (others it could not set). */
private fun forgetHtmlSite() {
    WebStorage.getInstance().deleteOrigin(HTML_URL.removeSuffix("/"))
    val cookies = CookieManager.getInstance()
    cookies.getCookie(HTML_URL)?.split(';')?.forEach { c ->
        val name = c.substringBefore('=').trim()
        if (name.isNotEmpty()) cookies.setCookie(HTML_URL, "$name=; Max-Age=0")
    }
    cookies.flush()
}

private fun openInBrowser(context: Context, url: Uri) {
    try {
        context.startActivity(Intent(Intent.ACTION_VIEW, url).addCategory(Intent.CATEGORY_BROWSABLE))
    } catch (_: ActivityNotFoundException) {
    }
}

/** Hands a fetched file to another app: save it, send it on. */
fun shareFile(context: Context, f: File, mime: String) {
    val uri = FileProvider.getUriForFile(context, context.packageName + ".files", f)
    val send = Intent(Intent.ACTION_SEND).setType(mime).putExtra(Intent.EXTRA_STREAM, uri).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    context.startActivity(Intent.createChooser(send, f.name))
}
