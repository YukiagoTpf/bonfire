package app.bonfire.shell

import android.annotation.SuppressLint
import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Bitmap
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.ViewGroup
import android.webkit.GeolocationPermissions
import android.webkit.PermissionRequest
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import android.widget.ImageButton
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.TextView
import androidx.webkit.WebSettingsCompat
import androidx.webkit.WebViewFeature
import app.bonfire.R
import app.bonfire.net.HubError
import app.bonfire.net.HubProtocol
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import java.io.IOException
import kotlin.math.roundToInt

@SuppressLint("SetJavaScriptEnabled")
internal abstract class ShellBrowserPage(
    context: Context,
    private val fallbackTitle: String,
    private val dismiss: () -> Unit,
) : LinearLayout(context) {
    protected val web = WebView(context)
    protected val content = FrameLayout(context)
    private val toolbar = LinearLayout(context).apply { gravity = Gravity.CENTER_VERTICAL }
    private val title = TextView(context).apply {
        setTextAppearance(android.R.style.TextAppearance_Material_Title)
        maxLines = 1
        ellipsize = TextUtils.TruncateAt.END
        text = fallbackTitle
    }
    private val progress = ProgressBar(context, null, android.R.attr.progressBarStyleHorizontal).apply {
        max = 100
        visibility = INVISIBLE
        contentDescription = "网页加载进度"
    }
    private val buttons = mutableListOf<ImageButton>()

    init {
        orientation = VERTICAL
        addView(toolbar, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))
        button(R.drawable.ic_shell_close, "关闭页面", dismiss)
        toolbar.addView(title, LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))
        addView(progress, LayoutParams(LayoutParams.MATCH_PARENT, dp(2)))
        addView(content, LayoutParams(LayoutParams.MATCH_PARENT, 0, 1f))
        content.addView(web, FrameLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        configureWeb()
        web.webChromeClient = object : WebChromeClient() {
            override fun onReceivedTitle(view: WebView, value: String?) {
                title.text = pageTitle(value).ifEmpty { fallbackTitle }
            }

            override fun onProgressChanged(view: WebView, value: Int) {
                progress.progress = value
                progress.visibility = if (value in 1..99) VISIBLE else INVISIBLE
            }

            override fun onPermissionRequest(request: PermissionRequest) = request.deny()

            override fun onGeolocationPermissionsShowPrompt(origin: String, callback: GeolocationPermissions.Callback) =
                callback.invoke(origin, false, false)
        }
        applyBrowserTheme()
    }

    @Suppress("DEPRECATION")
    private fun configureWeb() = with(web.settings) {
        javaScriptEnabled = true
        domStorageEnabled = true
        allowFileAccess = false
        allowContentAccess = false
        allowFileAccessFromFileURLs = false
        allowUniversalAccessFromFileURLs = false
        javaScriptCanOpenWindowsAutomatically = false
        setSupportMultipleWindows(false)
        mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
        setGeolocationEnabled(false)
        if (WebViewFeature.isFeatureSupported(WebViewFeature.ALGORITHMIC_DARKENING)) {
            WebSettingsCompat.setAlgorithmicDarkeningAllowed(this, true)
        }
    }

    protected fun button(icon: Int, label: String, action: () -> Unit): ImageButton =
        ImageButton(context).apply {
            setImageResource(icon)
            scaleType = android.widget.ImageView.ScaleType.CENTER
            contentDescription = label
            tooltipText = label
            val background = TypedValue()
            context.theme.resolveAttribute(android.R.attr.selectableItemBackgroundBorderless, background, true)
            setBackgroundResource(background.resourceId)
            setOnClickListener { action() }
            imageTintList = ColorStateList.valueOf(title.currentTextColor)
            toolbar.addView(this, LayoutParams(dp(48), dp(48)))
            buttons += this
        }

    open fun applyTheme() = applyBrowserTheme()

    private fun applyBrowserTheme() {
        val background = context.getColor(R.color.shell_background)
        setBackgroundColor(background)
        web.setBackgroundColor(background)
        title.setTextAppearance(android.R.style.TextAppearance_Material_Title)
        buttons.forEach { it.imageTintList = ColorStateList.valueOf(title.currentTextColor) }
    }

    fun back() {
        if (web.canGoBack()) web.goBack() else dismiss()
    }

    fun resume() = web.onResume()
    fun pause() = web.onPause()

    open fun destroy() {
        web.stopLoading()
        (web.parent as? ViewGroup)?.removeView(web)
        web.destroy()
    }

    protected fun dp(value: Int) = (value * resources.displayMetrics.density).roundToInt()
    protected abstract fun pageTitle(value: String?): String

    protected open inner class PageClient : WebViewClient() {
        override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
            dismiss()
            return true
        }
    }
}

internal class PortBrowserPage(
    context: Context,
    private val scope: CoroutineScope,
    private val target: PortTarget,
    private val path: String,
    private val ports: () -> ShellPorts,
    dismiss: () -> Unit,
) : ShellBrowserPage(context, ":${target.port}", dismiss) {
    private val back = button(R.drawable.ic_shell_back, "后退一页") { web.goBack() }.apply { visibility = GONE }
    private val reload = button(R.drawable.ic_shell_reload, "刷新页面") {
        if (failure.visibility == VISIBLE || local == null) start() else web.reload()
    }
    private val failure = TextView(context).apply {
        setTextAppearance(android.R.style.TextAppearance_Material_Body1)
        gravity = Gravity.CENTER
        setPadding(dp(24), dp(24), dp(24), dp(24))
        accessibilityLiveRegion = ACCESSIBILITY_LIVE_REGION_POLITE
        visibility = GONE
    }
    private var manager: ShellPorts? = null
    private var local: LocalPort? = null
    private var binding: Job? = null

    init {
        content.addView(failure, FrameLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        web.webViewClient = object : PageClient() {
            override fun shouldOverrideUrlLoading(view: WebView, req: WebResourceRequest): Boolean =
                req.url.scheme !in listOf("http", "https")

            override fun onPageStarted(view: WebView, url: String?, favicon: Bitmap?) {
                hideFailure()
            }

            override fun doUpdateVisitedHistory(view: WebView, url: String?, isReload: Boolean) {
                back.visibility = if (view.canGoBack()) VISIBLE else GONE
            }

            override fun onReceivedError(view: WebView, req: WebResourceRequest, error: WebResourceError) {
                if (req.isForMainFrame) showFailure(local?.failure?.value ?: "连不上电脑上的网页")
            }
        }
    }

    fun start() {
        binding?.cancel()
        binding = scope.launch {
            hideFailure()
            reload.isEnabled = false
            try {
                val current = ports()
                val endpoint = current.open(target)
                local?.close()
                local = endpoint
                manager = current
                web.loadUrl("http://localhost:${endpoint.port}$path")
                reload.isEnabled = true
                endpoint.failure.collect { message ->
                    if (message == HubProtocol.DISCONNECTED) showFailure(message)
                }
            } catch (error: HubError) {
                showFailure(portFailure(error))
            } catch (error: BridgeFailure) {
                showFailure(error.message.orEmpty())
            } catch (_: IOException) {
                showFailure("打不开电脑上的网页")
            } finally {
                reload.isEnabled = true
            }
        }
    }

    private fun showFailure(message: String) {
        web.visibility = INVISIBLE
        failure.text = message
        failure.visibility = VISIBLE
    }

    private fun hideFailure() {
        failure.visibility = GONE
        web.visibility = VISIBLE
    }

    override fun applyTheme() {
        super.applyTheme()
        failure.setTextAppearance(android.R.style.TextAppearance_Material_Body1)
    }

    override fun pageTitle(value: String?): String {
        val title = value.orEmpty().trim().take(256)
        if (title.startsWith("localhost") || title.startsWith("127.0.0.1") || title.startsWith("[::1]") ||
            title.startsWith("http://") || title.startsWith("https://")) return ""
        manager?.remember(target, title)
        return title
    }

    override fun destroy() {
        binding?.cancel()
        local?.close()
        super.destroy()
    }
}
