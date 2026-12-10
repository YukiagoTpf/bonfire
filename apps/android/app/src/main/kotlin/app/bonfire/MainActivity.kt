package app.bonfire

import android.Manifest
import android.app.Activity
import android.content.ClipData
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.SystemClock
import android.provider.MediaStore
import android.provider.Settings
import android.webkit.GeolocationPermissions
import android.webkit.PermissionRequest
import android.webkit.RenderProcessGoneDetail
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.view.View
import android.widget.FrameLayout
import android.widget.TextView
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.content.FileProvider
import androidx.core.splashscreen.SplashScreen.Companion.installSplashScreen
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.lifecycle.lifecycleScope
import androidx.webkit.WebSettingsCompat
import androidx.webkit.WebViewAssetLoader
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import app.bonfire.net.KindleLink
import app.bonfire.net.LocalNetwork
import app.bonfire.shell.BridgeArgs
import app.bonfire.shell.BridgeDispatcher
import app.bonfire.shell.BridgeFailure
import app.bonfire.shell.BridgeOp
import app.bonfire.shell.HtmlBrowserPage
import app.bonfire.shell.MediaTooLarge
import app.bonfire.shell.Navigation
import app.bonfire.shell.PortBrowserPage
import app.bonfire.shell.PortTarget
import app.bonfire.shell.ShellBrowserPage
import app.bonfire.shell.ShellHttp
import app.bonfire.shell.ShellPolicy
import app.bonfire.shell.ShellRoute
import app.bonfire.shell.isHtml
import app.bonfire.update.UpdateState
import com.google.mlkit.vision.barcode.common.Barcode
import com.google.mlkit.vision.codescanner.GmsBarcodeScannerOptions
import com.google.mlkit.vision.codescanner.GmsBarcodeScanning
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancel
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import java.io.ByteArrayInputStream
import java.io.File
import java.io.IOException
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

class MainActivity : ComponentActivity() {
    private val app get() = application as BonfireApp
    private val shell get() = app.shell
    private lateinit var root: FrameLayout
    private var page: WebView? = null
    private var browser: ShellBrowserPage? = null
    private var bridge: BridgeDispatcher? = null
    private var pageScope: CoroutineScope? = null
    private var ready = false
    private var backId = 0L
    private var backReply: CompletableDeferred<Boolean>? = null
    private var permissionReply: CompletableDeferred<Map<String, Boolean>>? = null
    private var scanRunning = false

    private val permissions = registerForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { grants ->
        val reply = permissionReply
        permissionReply = null
        reply?.complete(grants)
        if (grants[Manifest.permission.POST_NOTIFICATIONS] == true) app.hubs.refreshPush()
    }

    private data class Pick(
        val callback: ValueCallback<Array<Uri>>, val camera: File?, val cameraUri: Uri?, val multiple: Boolean,
    )

    private var pendingPick: Pick? = null
    private val picker = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val pick = pendingPick ?: return@registerForActivityResult
        pendingPick = null
        val chosen = if (result.resultCode == Activity.RESULT_OK) {
            val many = result.data?.clipData?.let { clip ->
                (0 until minOf(clip.itemCount, MAX_FILES)).mapNotNull { clip.getItemAt(it).uri }
            }
            (many ?: WebChromeClient.FileChooserParams.parseResult(result.resultCode, result.data)?.asList())
                ?.filter { uri ->
                    uri.scheme == "content" && uri.authority?.substringAfter('@') != "${packageName}.files"
                }
                ?.take(if (pick.multiple) MAX_FILES else 1)
                ?.takeIf { it.isNotEmpty() }
                ?: pick.cameraUri?.takeIf { (pick.camera?.length() ?: 0L) > 0L }?.let(::listOf)
        } else null
        if (pick.cameraUri !in chosen.orEmpty()) pick.camera?.delete()
        pick.callback.onReceiveValue(chosen?.toTypedArray())
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        val start = SystemClock.uptimeMillis()
        val splash = installSplashScreen()
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        window.isNavigationBarContrastEnforced = false
        splash.setKeepOnScreenCondition { !ready && SystemClock.uptimeMillis() - start < 3_000 }
        root = FrameLayout(this)
        ViewCompat.setOnApplyWindowInsetsListener(root) { view, insets ->
            val padding = insets.getInsets(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout() or
                WindowInsetsCompat.Type.ime())
            view.setPadding(padding.left, padding.top, padding.right, padding.bottom)
            WindowInsetsCompat.CONSUMED
        }
        setContentView(root)
        applyTheme()
        createPage()
        ViewCompat.requestApplyInsets(root)
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                browser?.let { it.back(); return }
                if (backReply != null) return
                val reply = CompletableDeferred<Boolean>()
                backReply = reply
                shell.emit("back", mapOf("id" to ++backId))
                lifecycleScope.launch {
                    val handled = withTimeoutOrNull(500) { reply.await() } == true
                    backReply = null
                    if (!handled && browser == null) moveTaskToBack(true)
                }
            }
        })
        consumeIntent(intent?.takeIf {
            ShellPolicy.shouldHandleLaunchIntent(
                restoring = savedInstanceState != null,
                launchedFromHistory = (it.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY) != 0,
            )
        })
        lifecycleScope.launch {
            app.hubs.hubs.collect { askStartupPermissions() }
        }
        lifecycleScope.launch {
            app.hubs.activeHubId.collect { askStartupPermissions() }
        }
    }

    override fun onStart() {
        super.onStart()
        shell.setActivityStarted(this, started = true)
    }

    override fun onResume() {
        super.onResume()
        page?.onResume()
        browser?.resume()
        askStartupPermissions()
    }

    override fun onPause() {
        page?.onPause()
        browser?.pause()
        super.onPause()
    }

    override fun onStop() {
        shell.setActivityStarted(this, started = false)
        super.onStop()
    }

    override fun onDestroy() {
        destroyPage()
        super.onDestroy()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        consumeIntent(intent)
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        theme.rebase()
        applyTheme()
    }

    private fun applyTheme() {
        val light = resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK != Configuration.UI_MODE_NIGHT_YES
        val background = getColor(R.color.shell_background)
        root.setBackgroundColor(background)
        page?.setBackgroundColor(background)
        browser?.applyTheme()
        WindowCompat.getInsetsController(window, root).apply {
            isAppearanceLightStatusBars = light
            isAppearanceLightNavigationBars = light
        }
    }

    private fun consumeIntent(intent: Intent?) {
        try {
            if (intent == null) return
            val extras = listOf("hub_id", "hub", "session", "link", "kind", "request_id", "project_name").mapNotNull { key ->
                intent.getStringExtra(key)?.takeIf { it.length <= 8192 }?.let { key to it }
            }.toMap()
            val route = ShellRoute.parse(intent.dataString, extras) ?: return
            closeBrowser()
            lifecycleScope.launch { shell.route(route) }
        } finally {
            setIntent(Intent(Intent.ACTION_MAIN).setClass(this, MainActivity::class.java).addCategory(Intent.CATEGORY_LAUNCHER))
        }
    }

    private fun createPage() {
        if (!WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) {
            root.addView(TextView(this).apply {
                text = "请更新 Android System WebView，再重新打开 Bonfire"
                setPadding(24, 24, 24, 24)
            })
            ready = true
            return
        }
        val view = WebView(this)
        WebView.setWebContentsDebuggingEnabled(BuildConfig.DEBUG)
        configure(view)
        page = view
        newDispatcher(view, installListener = true)
        view.webViewClient = object : WebViewClient() {
            private var initial = true

            override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse =
                serve(request)

            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                if (!request.isForMainFrame) return true
                return when (ShellPolicy.navigation(request.url.toString())) {
                    Navigation.PAGE -> false
                    Navigation.EXTERNAL -> {
                        runCatching { openExternal(request.url.toString()) }
                        true
                    }
                    Navigation.BLOCK -> true
                }
            }

            override fun onPageStarted(view: WebView, url: String, favicon: android.graphics.Bitmap?) {
                if (ShellPolicy.navigation(url) != Navigation.PAGE) {
                    view.stopLoading()
                } else if (initial) {
                    initial = false
                } else {
                    newDispatcher(view)
                }
            }

            override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
                if (view === page) {
                    destroyPage()
                    createPage()
                }
                return true
            }
        }
        view.webChromeClient = object : WebChromeClient() {
            override fun onPermissionRequest(request: PermissionRequest) = request.deny()
            override fun onGeolocationPermissionsShowPrompt(origin: String, callback: GeolocationPermissions.Callback) =
                callback.invoke(origin, false, false)

            override fun onShowFileChooser(view: WebView, callback: ValueCallback<Array<Uri>>, params: FileChooserParams): Boolean {
                pickFile(callback, params)
                return true
            }
        }
        root.addView(view, FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT))
        applyTheme()
        view.loadUrl(ShellPolicy.PAGE)
    }

    @Suppress("DEPRECATION") // Lock these settings even on older WebView implementations.
    private fun configure(view: WebView) = with(view.settings) {
        javaScriptEnabled = true
        domStorageEnabled = true
        allowFileAccess = false
        allowContentAccess = false
        allowFileAccessFromFileURLs = false
        allowUniversalAccessFromFileURLs = false
        mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
        javaScriptCanOpenWindowsAutomatically = false
        setSupportMultipleWindows(false)
        setGeolocationEnabled(false)
        if (WebViewFeature.isFeatureSupported(WebViewFeature.ALGORITHMIC_DARKENING)) {
            WebSettingsCompat.setAlgorithmicDarkeningAllowed(this, false)
        }
    }

    private fun newDispatcher(view: WebView, installListener: Boolean = false) {
        bridge?.let(shell::detach)
        pageScope?.cancel()
        val scope = CoroutineScope(lifecycleScope.coroutineContext + Job(lifecycleScope.coroutineContext[Job]))
        val dispatcher = BridgeDispatcher(scope, shell::state, ::dispatch)
        pageScope = scope
        bridge = dispatcher
        if (installListener) {
            WebViewCompat.addWebMessageListener(view, "bonfireAndroid", setOf(ShellPolicy.ORIGIN)) { source, message, origin, main, reply ->
                if (source === page && message.type == androidx.webkit.WebMessageCompat.TYPE_STRING) {
                    val receiving = bridge
                    message.data?.let { raw ->
                        receiving?.receive(raw, origin.toString(), main) { result ->
                            if (page === source && bridge === receiving) runCatching { reply.postMessage(result) }
                        }
                    }
                }
            }
        }
        shell.attach(dispatcher)
    }

    private fun destroyPage() {
        closeBrowser()
        pendingPick?.let {
            it.callback.onReceiveValue(null)
            it.camera?.delete()
        }
        pendingPick = null
        bridge?.let(shell::detach)
        bridge = null
        pageScope?.cancel()
        pageScope = null
        page?.let {
            root.removeView(it)
            it.destroy()
        }
        page = null
    }

    private fun showBrowser(view: ShellBrowserPage) {
        closeBrowser()
        browser = view
        page?.importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS
        page?.clearFocus()
        root.addView(view, FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT))
        view.isFocusableInTouchMode = true
        view.requestFocus()
    }

    private fun closeBrowser() {
        val view = browser ?: return
        browser = null
        root.removeView(view)
        view.destroy()
        page?.importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_AUTO
    }

    private val assetsLoader by lazy {
        WebViewAssetLoader.Builder().setDomain(ShellPolicy.HOST)
            .addPathHandler("/", WebViewAssetLoader.PathHandler { path ->
                runCatching {
                    val ext = path.substringAfterLast('.')
                    val mime = when (ext) {
                        "js", "mjs" -> "text/javascript"
                        "html" -> "text/html"
                        else -> android.webkit.MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext) ?: "application/octet-stream"
                    }
                    WebResourceResponse(mime, if (mime.startsWith("text/")) "UTF-8" else null, 200, "OK",
                        mapOf("Content-Security-Policy" to ShellPolicy.CSP, "X-Content-Type-Options" to "nosniff"),
                        assets.open("web/$path"))
                }.getOrNull() ?: emptyResponse(404, "Not Found")
            }).build()
    }

    private fun serve(request: WebResourceRequest): WebResourceResponse {
        val url = ShellPolicy.uri(request.url.toString())
        if (url == null || !ShellPolicy.local(url)) return emptyResponse(404, "Not Found")
        val path = url.rawPath.orEmpty()
        if (request.method == "GET" && ShellPolicy.asset(path)) {
            return assetsLoader.shouldInterceptRequest(request.url) ?: emptyResponse(404, "Not Found")
        }
        if (request.isForMainFrame) return emptyResponse(404, "Not Found")
        val resource = path + (url.rawQuery?.let { "?$it" } ?: "")
        val media = ShellPolicy.media(resource, request.method) ?: return emptyResponse(404, "Not Found")
        val space = shell.http.current ?: return emptyResponse(404, "Not Found")
        return try {
            val result = shell.http.media(space, media, request.method, request.requestHeaders)
            if (result.status == 304) {
                result.body.close()
                emptyResponse(502, "Bad Gateway")
            } else {
                WebResourceResponse(result.type, null, result.status, "Firelink", result.headers, result.body)
            }
        } catch (_: MediaTooLarge) {
            emptyResponse(413, "Content Too Large")
        } catch (_: Exception) {
            emptyResponse(502, "Bad Gateway")
        }
    }

    private fun emptyResponse(status: Int, reason: String) = WebResourceResponse(
        "text/plain", "UTF-8", status, reason, ShellHttp.mediaHeaders, ByteArrayInputStream(ByteArray(0)),
    )

    private suspend fun dispatch(op: BridgeOp, a: BridgeArgs): Any? = when (op) {
        BridgeOp.bootstrap -> shell.state()
        BridgeOp.pair -> shell.pair(a, ::allowPair)
        BridgeOp.scanQr -> scanQr()
        BridgeOp.switchSpace -> shell.switchSpace(a.text("id", 200)).let { closeBrowser(); null }
        BridgeOp.forget -> { closeBrowser(); shell.forget(); null }
        BridgeOp.connect -> shell.connect(a.text("wire", 128))
        BridgeOp.send -> shell.send(a.text("wire", 128), a.bytes("b64", ShellPolicy.MAX_FRAME))
        BridgeOp.disconnect -> shell.disconnect(a.text("wire", 128))
        BridgeOp.uploadStart -> shell.uploadStart(a)
        BridgeOp.uploadChunk -> shell.uploadChunk(a.text("upload", 128), a.bytes("b64", ShellPolicy.MAX_CHUNK)).let { null }
        BridgeOp.uploadEnd -> shell.uploadEnd(a.text("upload", 128))
        BridgeOp.uploadAbort -> shell.uploadAbort(a.text("upload", 128))
        BridgeOp.openExternal -> openExternal(a.text("url")).let { null }
        BridgeOp.openFile -> openFile(a).let { null }
        BridgeOp.portTitle -> shell.portTitle(PortTarget(a))
        BridgeOp.openPort -> openPort(a).let { null }
        BridgeOp.persona -> shell.persona(a)
        BridgeOp.settings -> shell.settings()
        BridgeOp.setSetting -> shell.setSetting(a)
        BridgeOp.notificationSettings -> startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
            .putExtra(Settings.EXTRA_APP_PACKAGE, packageName))
        BridgeOp.checkUpdate -> shell.checkUpdate()
        BridgeOp.installUpdate -> {
            if (app.updater.state.value is UpdateState.NeedsPermission && !packageManager.canRequestPackageInstalls()) {
                startActivity(app.updater.permissionIntent())
            } else {
                app.updater.install()
            }
            shell.update()
        }
        BridgeOp.ready -> if (!ready) {
            ready = true
            root.invalidate()
            reportFullyDrawn()
        } else null
        BridgeOp.backResult -> if (a.integer("id", 1) == backId) backReply?.complete(a.flag("handled")) else null
        BridgeOp.hello -> null
    }

    private fun openExternal(url: String) {
        if (!ShellPolicy.external(url)) throw BridgeFailure("invalid", "链接无效")
        startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)).addCategory(Intent.CATEGORY_BROWSABLE))
    }

    private fun openPort(args: BridgeArgs) {
        val space = shell.http.current ?: throw BridgeFailure("no_space", "还没有连接 Firelink")
        val target = PortTarget(args)
        shell.requireOwner(space)
        val view = PortBrowserPage(this, lifecycleScope, target, args.text("path"),
            ports = { shell.ports(space, target) }, dismiss = ::closeBrowser)
        showBrowser(view)
        view.start()
    }

    private suspend fun openFile(args: BridgeArgs) {
        val path = checkNotNull(ShellPolicy.openFile(args.text("path", 2112)))
        val space = shell.http.current ?: throw BridgeFailure("no_space", "还没有连接 Firelink")
        val leaf = args.text("name", 1024, empty = true).substringAfterLast('/').substringAfterLast('\\')
            .filterNot { it.isISOControl() }
        val name = leaf.trim('.').take(64).ifBlank { "attachment" }
        val hint = args.text("type", 256, empty = true).toMediaTypeOrNull()?.toString()
        val (file, type, html) = withContext(Dispatchers.IO) {
            val response = shell.http.media(space, path, "GET", emptyMap())
            response.body.use { input ->
                if (response.status !in 200..299) throw BridgeFailure("download_failed", "Firelink 返回 ${response.status}")
                val dir = synchronized(space) {
                    if (space.retired) throw IOException("space closed")
                    val cache = shell.fileCache(space.account.hubId).apply { mkdirs() }
                    kotlin.io.path.createTempDirectory(cache.toPath(), "file-").toFile()
                }
                val target = File(dir, name)
                try {
                    target.outputStream().use { output ->
                        val buffer = ByteArray(64 * 1024)
                        while (true) {
                            ensureActive()
                            val count = input.read(buffer)
                            if (count < 0) break
                            output.write(buffer, 0, count)
                        }
                    }
                    val type = if (response.type == "application/octet-stream") hint ?: response.type else response.type
                    Triple(target, type, isHtml(hint, leaf) || isHtml(response.sourceType, leaf))
                } catch (error: Exception) {
                    dir.deleteRecursively()
                    throw error
                }
            }
        }
        if (space.retired) {
            file.parentFile?.deleteRecursively()
            throw BridgeFailure("no_space", "空间已切换")
        }
        val uri = FileProvider.getUriForFile(this, "$packageName.files", file)
        if (html) {
            val view = HtmlBrowserPage(this, file, ::openExternal, share = { shareHtml(file, uri) }, dismiss = ::closeBrowser)
            showBrowser(view)
            view.start()
            return
        }
        val intent = Intent(Intent.ACTION_VIEW).setDataAndType(uri, type).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        startActivity(Intent.createChooser(intent, "打开附件"))
    }

    private fun shareHtml(file: File, uri: Uri) {
        val send = Intent(Intent.ACTION_SEND).setType("text/html").putExtra(Intent.EXTRA_STREAM, uri)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        send.clipData = ClipData.newRawUri(file.name, uri)
        startActivity(Intent.createChooser(send, file.name))
    }

    private fun pickFile(callback: ValueCallback<Array<Uri>>, params: WebChromeClient.FileChooserParams) {
        if (pendingPick != null) {
            callback.onReceiveValue(null)
            return
        }
        val types = params.acceptTypes.flatMap { it.split(',') }.map(String::trim).filter { '/' in it }.distinct()
        val multiple = params.mode == WebChromeClient.FileChooserParams.MODE_OPEN_MULTIPLE
        val pick = Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).apply {
            type = types.singleOrNull() ?: "*/*"
            if (types.size > 1) putExtra(Intent.EXTRA_MIME_TYPES, types.toTypedArray())
            putExtra(Intent.EXTRA_ALLOW_MULTIPLE, multiple)
        }
        var photo: File? = null
        var uri: Uri? = null
        val chooser = Intent.createChooser(pick, "选择文件")
        try {
            if (types.any { it.startsWith("image/") }) {
                val dir = File(cacheDir, "camera").apply { mkdirs() }
                photo = File.createTempFile("photo-", ".jpg", dir)
                uri = FileProvider.getUriForFile(this, "$packageName.files", photo)
                val camera = Intent(MediaStore.ACTION_IMAGE_CAPTURE).putExtra(MediaStore.EXTRA_OUTPUT, uri)
                    .addFlags(Intent.FLAG_GRANT_WRITE_URI_PERMISSION or Intent.FLAG_GRANT_READ_URI_PERMISSION)
                camera.clipData = ClipData.newRawUri("photo", uri)
                chooser.putExtra(Intent.EXTRA_INITIAL_INTENTS, arrayOf(camera))
            }
            pendingPick = Pick(callback, photo, uri, multiple)
            picker.launch(chooser)
        } catch (_: Exception) {
            pendingPick = null
            photo?.delete()
            callback.onReceiveValue(null)
        }
    }

    private fun askStartupPermissions() {
        if (!app.foreground || permissionReply != null) return
        val account = app.hubs.accounts().firstOrNull { it.hubId == app.hubs.activeHubId.value } ?: return
        val ask = mutableListOf<String>()
        if (Build.VERSION.SDK_INT >= 33 && app.push.available && !app.push.asked &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            app.push.asked = true
            ask += Manifest.permission.POST_NOTIFICATIONS
        }
        if (!askedLocal && LocalNetwork.missing(this, account.url, account.pin)) {
            askedLocal = true
            ask += LocalNetwork.PERMISSION
        }
        if (ask.isNotEmpty()) {
            permissionReply = CompletableDeferred()
            permissions.launch(ask.toTypedArray())
        }
    }

    private var askedLocal = false

    private suspend fun allowPair(target: KindleLink): Boolean {
        permissionReply?.await()
        if (!LocalNetwork.missing(this, target.hubUrl, target.pin)) return true
        askedLocal = true
        val request = CompletableDeferred<Map<String, Boolean>>()
        permissionReply = request
        permissions.launch(arrayOf(LocalNetwork.PERMISSION))
        return request.await()[LocalNetwork.PERMISSION] == true
    }

    private suspend fun scanQr(): String? {
        if (scanRunning) throw BridgeFailure("busy", "扫码已经打开")
        scanRunning = true
        val options = GmsBarcodeScannerOptions.Builder().setBarcodeFormats(Barcode.FORMAT_QR_CODE).build()
        return suspendCancellableCoroutine { continuation ->
            GmsBarcodeScanning.getClient(this, options).startScan().addOnCompleteListener { task ->
                scanRunning = false
                if (task.isCanceled || task.isSuccessful) {
                    continuation.resume(if (task.isSuccessful) task.result.rawValue?.take(8192) else null)
                } else {
                    continuation.resumeWithException(BridgeFailure("scan_failed", "扫码失败"))
                }
            }
        }
    }

    private companion object {
        const val MAX_FILES = 32
    }
}
