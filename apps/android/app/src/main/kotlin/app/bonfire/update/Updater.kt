package app.bonfire.update

import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.edit
import app.bonfire.BuildConfig
import app.bonfire.data.HubAccount
import app.bonfire.data.Hubs
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import okhttp3.Request
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.security.MessageDigest

/** A build of the app on a hub (docs/protocol.md §3.4). */
data class AppRelease(
    val hubId: String,
    val build: Long,
    val version: String,
    val commit: String,
    val notes: String,
    val size: Long,
    val sha256: String,
) {
    val label get() = "$version（$build）"

    fun toJson(): JSONObject = JSONObject().put("hub_id", hubId).put("build", build).put("version", version)
        .put("commit", commit).put("notes", notes).put("size", size).put("sha256", sha256)

    companion object {
        fun parse(hubId: String, o: JSONObject) = AppRelease(
            hubId = hubId, build = o.getLong("build"), version = o.optString("version"), commit = o.optString("commit"),
            notes = o.optString("notes"), size = o.getLong("size"), sha256 = o.getString("sha256").lowercase(),
        )
    }
}

sealed interface UpdateState {
    /** Nothing newer is known. */
    data object Current : UpdateState
    data class Available(val release: AppRelease) : UpdateState
    data class Downloading(val release: AppRelease, val done: Long) : UpdateState
    /** Downloaded, but Android has to let Bonfire install apps first. */
    data class NeedsPermission(val release: AppRelease) : UpdateState
    /** Handed to the system installer. */
    data class Installing(val release: AppRelease) : UpdateState
    data class Failed(val release: AppRelease, val message: String) : UpdateState
}

/** The release a state is about, if any. */
val UpdateState.release: AppRelease?
    get() = when (this) {
        UpdateState.Current -> null
        is UpdateState.Available -> release
        is UpdateState.Downloading -> release
        is UpdateState.NeedsPermission -> release
        is UpdateState.Installing -> release
        is UpdateState.Failed -> release
    }

/**
 * Updates the app from the hub (docs/architecture.md §14.3): asks the
 * paired hubs for the newest build, downloads it (resuming a broken
 * download), checks its SHA-256 and hands it to the system installer.
 */
class Updater(context: Context, private val scope: CoroutineScope, private val hubs: Hubs) {
    private val context = context.applicationContext
    private val prefs = context.getSharedPreferences("updates", Context.MODE_PRIVATE)
    private val dir = File(context.cacheDir, "updates")

    private val _state = MutableStateFlow<UpdateState>(UpdateState.Current)
    val state: StateFlow<UpdateState> = _state
    private val _checking = MutableStateFlow(false)
    val checking: StateFlow<Boolean> = _checking
    /** Why the last check found nothing, for the update dialog. */
    private val _note = MutableStateFlow("")
    val note: StateFlow<String> = _note
    /** The build the home page has hinted at; it hints once per build. */
    private val _hinted = MutableStateFlow(prefs.getLong(HINTED, 0))
    val hinted: StateFlow<Long> = _hinted

    private var job: Job? = null

    val current = "${BuildConfig.VERSION_NAME}（${BuildConfig.VERSION_CODE} · ${BuildConfig.COMMIT}）"

    init {
        val cached = prefs.getString(LATEST, null)?.let { s ->
            runCatching { JSONObject(s).let { AppRelease.parse(it.getString("hub_id"), it) } }.getOrNull()
        }
        if (cached != null && cached.build > BuildConfig.VERSION_CODE) {
            _state.value = UpdateState.Available(cached)
        } else {
            // Updated (or never was): the download is done with.
            prefs.edit { remove(LATEST) }
            dir.deleteRecursively()
        }
    }

    /** Back in the foreground: carry on after the settings page, or check (hourly). */
    fun onForeground() {
        val s = _state.value
        if (s is UpdateState.NeedsPermission && context.packageManager.canRequestPackageInstalls()) {
            install()
            return
        }
        check()
    }

    fun markHinted(build: Long) {
        _hinted.value = build
        prefs.edit { putLong(HINTED, build) }
    }

    /** Asks every paired hub for its newest build; at most hourly unless [force]. */
    fun check(force: Boolean = false) {
        if (_checking.value || job?.isActive == true) return
        val now = System.currentTimeMillis()
        if (!force && now - prefs.getLong(CHECKED_AT, 0) < CHECK_EVERY) return
        val accounts = hubs.accounts()
        if (accounts.isEmpty()) return
        _checking.value = true
        scope.launch {
            try {
                val results = withContext(Dispatchers.IO) { accounts.map { a -> runCatching { latest(a) } } }
                val failed = results.mapNotNull { it.exceptionOrNull() }
                if (failed.size == results.size) {
                    _note.value = "检查失败：${failed.first().message ?: "连不上 hub"}"
                    return@launch
                }
                prefs.edit { putLong(CHECKED_AT, now) }
                val newest = results.mapNotNull { it.getOrNull() }.maxByOrNull { it.build }
                if (newest == null || newest.build <= BuildConfig.VERSION_CODE) {
                    _note.value = "已是最新版本"
                    prefs.edit { remove(LATEST) }
                    if (job?.isActive != true) _state.value = UpdateState.Current
                    return@launch
                }
                _note.value = ""
                prefs.edit { putString(LATEST, newest.toJson().toString()) }
                // A newer build replaces what was under way for an older one.
                if (_state.value.release?.build != newest.build) _state.value = UpdateState.Available(newest)
            } finally {
                _checking.value = false
            }
        }
    }

    private fun latest(a: HubAccount): AppRelease? {
        val req = Request.Builder().url("${a.url}/v1/app/latest?platform=android")
            .header("Authorization", "Bonfire ${a.token}").build()
        val client = hubs.link(a.hubId)?.http ?: hubs.httpFor(a.pin)
        client.newCall(req).execute().use { resp ->
            return when (resp.code) {
                200 -> AppRelease.parse(a.hubId, JSONObject(resp.body.string()))
                404 -> null
                else -> throw IOException("${a.hubName.ifBlank { a.hubId }} 返回 ${resp.code}")
            }
        }
    }

    /** Downloads (or resumes), checks and installs the release on offer. */
    fun install() {
        val rel = _state.value.release ?: return
        if (_state.value is UpdateState.Downloading) return
        val account = hubs.accounts().firstOrNull { it.hubId == rel.hubId }
        job?.cancel()
        job = scope.launch {
            try {
                if (account == null) throw IOException("这个 Firelink 已经移除了")
                val apk = download(rel, account)
                if (!context.packageManager.canRequestPackageInstalls()) {
                    _state.value = UpdateState.NeedsPermission(rel)
                    return@launch
                }
                _state.value = UpdateState.Installing(rel)
                withContext(Dispatchers.IO) { commit(rel, apk) }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                _state.value = UpdateState.Failed(rel, e.message ?: "可以再试一次")
            }
        }
    }

    /** Stops a download; what came already is kept for next time. */
    fun cancel() {
        val rel = _state.value.release ?: return
        job?.cancel()
        _state.value = UpdateState.Available(rel)
    }

    /** The system page where Bonfire may be allowed to install apps. */
    fun permissionIntent() = Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${context.packageName}"))
        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)

    private suspend fun download(rel: AppRelease, account: HubAccount): File = withContext(Dispatchers.IO) {
        dir.mkdirs()
        val apk = File(dir, "${rel.build}.apk")
        if (apk.length() == rel.size && sha256(apk) == rel.sha256) return@withContext apk
        val part = File(dir, "${rel.build}.part")
        dir.listFiles()?.filter { it != part }?.forEach { it.delete() }
        if (part.length() > rel.size) part.delete()
        var have = part.length()
        _state.value = UpdateState.Downloading(rel, have)
        if (have < rel.size) {
            val req = Request.Builder().url("${account.url}/v1/app/android/${rel.build}/package")
                .header("Authorization", "Bonfire ${account.token}")
                .apply { if (have > 0) header("Range", "bytes=$have-").header("If-Range", "\"${rel.sha256}\"") }
                .build()
            val client = hubs.link(account.hubId)?.http ?: hubs.httpFor(account.pin)
            client.newCall(req).execute().use { resp ->
                val append = when (resp.code) {
                    206 -> true
                    200 -> false
                    404 -> throw IOException("Firelink 上已经没有这个版本了，请重新检查更新")
                    else -> throw IOException("Firelink 返回 ${resp.code}")
                }
                if (!append) have = 0
                FileOutputStream(part, append).use { out ->
                    val input = resp.body.byteStream()
                    val buf = ByteArray(64 * 1024)
                    var shown = have
                    while (true) {
                        ensureActive()
                        val n = input.read(buf)
                        if (n < 0) break
                        out.write(buf, 0, n)
                        have += n
                        if (have - shown >= PROGRESS_STEP) {
                            shown = have
                            _state.value = UpdateState.Downloading(rel, have)
                        }
                    }
                }
            }
        }
        if (part.length() != rel.size) throw IOException("下载不完整，请重试")
        if (sha256(part) != rel.sha256) {
            part.delete()
            throw IOException("下载的文件校验不对，已经删除，请重试")
        }
        part.renameTo(apk)
        apk
    }

    /**
     * Writes the APK into an installer session. The system asks the user
     * to confirm unless Bonfire installed the app on the phone itself
     * (Android 12 and later); [InstallReceiver] hears how it went.
     */
    private fun commit(rel: AppRelease, apk: File) {
        val installer = context.packageManager.packageInstaller
        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL).apply {
            setAppPackageName(context.packageName)
            setSize(apk.length())
            if (Build.VERSION.SDK_INT >= 31) setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED)
        }
        val id = installer.createSession(params)
        try {
            installer.openSession(id).use { session ->
                apk.inputStream().use { input ->
                    session.openWrite("base.apk", 0, apk.length()).use { out ->
                        input.copyTo(out)
                        session.fsync(out)
                    }
                }
                val i = Intent(context, InstallReceiver::class.java).putExtra(InstallReceiver.EXTRA_BUILD, rel.build)
                // Mutable: the installer adds the status.
                val pending = PendingIntent.getBroadcast(context, id, i, PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_MUTABLE)
                session.commit(pending.intentSender)
            }
        } catch (e: Exception) {
            installer.abandonSession(id)
            throw e
        }
    }

    /** The installer is done with a build: [message] is null on success. */
    internal fun installed(build: Long, message: String?) {
        val rel = _state.value.release?.takeIf { it.build == build } ?: return
        _state.value = if (message == null) UpdateState.Current else UpdateState.Failed(rel, message)
    }

    private fun sha256(f: File): String {
        val md = MessageDigest.getInstance("SHA-256")
        f.inputStream().use { input ->
            val buf = ByteArray(64 * 1024)
            while (true) {
                val n = input.read(buf)
                if (n < 0) break
                md.update(buf, 0, n)
            }
        }
        return md.digest().joinToString("") { "%02x".format(it) }
    }

    private companion object {
        const val CHECK_EVERY = 60 * 60_000L
        const val PROGRESS_STEP = 256 * 1024L
        const val LATEST = "latest"
        const val CHECKED_AT = "checked_at"
        const val HINTED = "hinted"
    }
}
