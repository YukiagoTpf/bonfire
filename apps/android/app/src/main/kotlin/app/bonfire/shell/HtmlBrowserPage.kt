package app.bonfire.shell

import android.content.ActivityNotFoundException
import android.content.Context
import android.webkit.CookieManager
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebStorage
import android.webkit.WebView
import androidx.webkit.WebStorageCompat
import androidx.webkit.WebViewFeature
import app.bonfire.R
import java.io.ByteArrayInputStream
import java.io.File
import java.io.IOException
import java.net.URI

internal const val HTML_HOST = "file.bonfire.invalid"
internal const val HTML_URL = "https://$HTML_HOST/"

internal fun isHtml(mime: String?, name: String): Boolean =
    mime?.substringBefore(';')?.trim().equals("text/html", ignoreCase = true) ||
        name.endsWith(".html", ignoreCase = true) || name.endsWith(".htm", ignoreCase = true)

internal enum class HtmlNav { Allow, Browser, Block }
internal enum class HtmlLoad { Page, Network, Block }

internal fun htmlNavigation(url: String, mainFrame: Boolean, userGesture: Boolean): HtmlNav {
    val uri = ShellPolicy.uri(url) ?: return HtmlNav.Block
    return when {
        uri.host.equals(HTML_HOST, ignoreCase = true) ->
            if (mainFrame && isThisFile(uri) && uri.rawFragment != null) HtmlNav.Allow else HtmlNav.Block
        uri.scheme.equals("http", true) || uri.scheme.equals("https", true) -> when {
            !mainFrame -> HtmlNav.Allow
            userGesture -> HtmlNav.Browser
            else -> HtmlNav.Block
        }
        uri.scheme.equals("about", true) && !mainFrame -> HtmlNav.Allow
        else -> HtmlNav.Block
    }
}

internal fun htmlRequest(url: String, mainFrame: Boolean, method: String = "GET"): HtmlLoad {
    val uri = ShellPolicy.uri(url) ?: return HtmlLoad.Block
    return when {
        mainFrame -> if (method == "GET" && isThisFile(uri)) HtmlLoad.Page else HtmlLoad.Block
        uri.host.equals(HTML_HOST, ignoreCase = true) -> HtmlLoad.Block
        uri.scheme.equals("http", true) || uri.scheme.equals("https", true) -> HtmlLoad.Network
        else -> HtmlLoad.Block
    }
}

private fun isThisFile(uri: URI) = uri.scheme.equals("https", true) &&
    uri.rawAuthority.equals(HTML_HOST, true) && uri.rawPath.orEmpty().let { it.isEmpty() || it == "/" } && uri.rawQuery == null

internal fun htmlTitle(title: String?, name: String): String {
    val trimmed = title.orEmpty().trim()
    return if (trimmed.isEmpty() || trimmed.startsWith(HTML_HOST) || trimmed.startsWith("https://") ||
        trimmed.startsWith("http://") || trimmed.startsWith("about:")) name else trimmed
}

internal class HtmlBrowserPage(
    context: Context,
    private val file: File,
    private val openExternal: (String) -> Unit,
    share: () -> Unit,
    dismiss: () -> Unit,
) : ShellBrowserPage(context, file.name, dismiss) {
    init {
        button(R.drawable.ic_shell_share, "分享这个文件", share)
        web.settings.cacheMode = WebSettings.LOAD_NO_CACHE
        CookieManager.getInstance().setAcceptThirdPartyCookies(web, false)
        web.webViewClient = object : PageClient() {
            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean =
                when (htmlNavigation(request.url.toString(), request.isForMainFrame, request.hasGesture())) {
                    HtmlNav.Allow -> false
                    HtmlNav.Browser -> {
                        try {
                            openExternal(request.url.toString())
                        } catch (_: ActivityNotFoundException) {
                        } catch (_: BridgeFailure) {
                        }
                        true
                    }
                    HtmlNav.Block -> true
                }

            override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? =
                when (htmlRequest(request.url.toString(), request.isForMainFrame, request.method)) {
                    HtmlLoad.Page -> try {
                        // The attachment declares its own encoding.
                        WebResourceResponse("text/html", null, 200, "OK",
                            mapOf("Cache-Control" to "no-store"), file.inputStream())
                    } catch (_: IOException) {
                        blocked()
                    }
                    HtmlLoad.Network -> null
                    HtmlLoad.Block -> blocked()
                }
        }
    }

    fun start() = web.loadUrl(HTML_URL)

    override fun pageTitle(value: String?) = htmlTitle(value, file.name)

    override fun destroy() {
        super.destroy()
        val storage = WebStorage.getInstance()
        if (WebViewFeature.isFeatureSupported(WebViewFeature.DELETE_BROWSING_DATA)) {
            WebStorageCompat.deleteBrowsingDataForSite(storage, HTML_HOST) {}
        } else {
            storage.deleteOrigin(HTML_URL.removeSuffix("/"))
            val cookies = CookieManager.getInstance()
            cookies.getCookie(HTML_URL)?.split(';')?.forEach {
                val name = it.substringBefore('=').trim()
                if (name.isNotEmpty()) cookies.setCookie(HTML_URL, "$name=; Max-Age=0")
            }
            cookies.flush()
        }
    }

    private fun blocked() = WebResourceResponse(
        "text/plain", "UTF-8", 404, "Not Found", emptyMap(), ByteArrayInputStream(ByteArray(0)),
    )
}
