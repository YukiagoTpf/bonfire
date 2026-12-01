package app.bonfire.shell

import app.bonfire.data.HubAccount
import app.bonfire.data.Spaces
import app.bonfire.data.normalizeHubAddress
import app.bonfire.net.CertPin
import app.bonfire.net.Pairing
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import java.net.URI
import java.net.URLDecoder

internal enum class Navigation { PAGE, EXTERNAL, BLOCK }

/** The page receives display fields and the public fingerprint for sign-in approval. */
internal fun HubAccount.bridgeSpace(): Map<String, String> = buildMap {
    put("id", hubId)
    put("label", hubName.ifBlank { hubId })
    put("origin", url)
    put("deviceId", deviceId)
    put("role", if (role == "owner") "owner" else "limited")
    if (CertPin.valid(pin)) put("pin", pin)
}

internal object ShellPolicy {
    const val HOST = "appassets.androidplatform.net"
    const val ORIGIN = "https://$HOST"
    const val PAGE = "$ORIGIN/android.html"
    const val CSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
        "img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self'; object-src 'none'; " +
        "base-uri 'none'; form-action 'none'; frame-src 'none'; frame-ancestors 'none'; worker-src 'none'"
    const val MAX_FRAME = 16 * 1024 * 1024
    const val MAX_CHUNK = 512 * 1024
    const val MAX_MEDIA = 512L * 1024 * 1024
    const val MAX_UPLOAD = 500L * 1024 * 1024
    const val MAX_UPLOAD_REPLY = 64 * 1024
    const val MAX_PERSONA = 512 * 1024
    const val MAX_PERSONA_REPLY = 64 * 1024
    const val UPLOAD_IDLE_MS = 10 * 60_000L
    private val blob = Regex("/v1/blobs/[0-9a-f]{32}")
    private val persona = Regex("/v1/personas/[a-z0-9_]{1,40}")
    private val asset = Regex("/assets/[A-Za-z0-9_-]+\\.[a-z0-9]+")
    private val passive = setOf("image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp",
        "image/bmp", "image/avif", "video/mp4", "video/webm", "video/quicktime", "video/ogg")
    private val queryLimits = mapOf("session" to 602, "env" to 401, "name" to 1024)

    fun bridgeOrigin(origin: String, mainFrame: Boolean) = mainFrame && origin == ORIGIN

    fun shouldHandleLaunchIntent(restoring: Boolean, launchedFromHistory: Boolean) =
        !restoring && !launchedFromHistory

    fun local(url: URI) = url.scheme == "https" && url.rawAuthority == HOST

    fun navigation(raw: String): Navigation {
        if (raw.length > 8192) return Navigation.BLOCK
        val url = uri(raw) ?: return Navigation.BLOCK
        if (local(url)) return if (url.rawPath == "/android.html") Navigation.PAGE else Navigation.BLOCK
        if (url.host.equals(HOST, ignoreCase = true)) return Navigation.BLOCK
        return if (external(raw)) Navigation.EXTERNAL else Navigation.BLOCK
    }

    fun external(raw: String): Boolean {
        if (raw.length > 2048) return false
        val url = uri(raw) ?: return false
        return (url.scheme.equals("https", true) || url.scheme.equals("http", true)) &&
            url.host != null && url.rawUserInfo == null && !url.host.equals(HOST, ignoreCase = true)
    }

    fun asset(path: String) = path == "/android.html" || asset.matches(path)

    fun media(resource: String, method: String): String? {
        if (method != "GET" && method != "HEAD") return null
        val url = uri(resource) ?: return null
        if (url.isAbsolute || url.rawAuthority != null || url.rawFragment != null || (url.rawQuery?.length ?: 0) > 2047) return null
        val path = url.rawPath ?: return null
        return resource.takeIf { blob.matches(path) || persona.matches(path) }
    }

    fun openFile(resource: String): String? = media(resource, "GET")?.takeIf { blob.matches(it.substringBefore('?')) }

    fun personaPath(family: String) = "/v1/personas/$family".takeIf(persona::matches)

    fun personaImageType(raw: String) = raw.toMediaTypeOrNull()?.takeIf { it.type == "image" && '*' !in it.subtype }

    fun portId(id: String) = id.toByteArray().size <= 200 && id.none { it == '/' || it.isISOControl() }

    fun portPath(path: String): Boolean =
        path.startsWith('/') && !path.startsWith("//") && '\\' !in path &&
            uri(path)?.let { !it.isAbsolute && it.rawAuthority == null } == true

    fun mediaType(raw: String?, status: Int): String {
        val type = raw?.substringBefore(';')?.trim()?.lowercase()
        return when {
            type in passive -> checkNotNull(type)
            status >= 400 -> "application/json"
            else -> "application/octet-stream"
        }
    }

    fun uploadQuery(raw: String): Map<String, String>? {
        if (raw.length > 4095 || raw.startsWith('?') || '#' in raw) return null
        val result = linkedMapOf<String, String>()
        for (part in raw.split('&')) {
            val key = decode(part.substringBefore('=')) ?: return null
            val limit = queryLimits[key] ?: return null
            val value = decode(part.substringAfter('=', "")) ?: return null
            if (key in result || value.toByteArray().size > limit || (key != "name" && value.isEmpty())) return null
            result[key] = value
        }
        return result.takeIf { ("session" in it) != ("env" in it) }
    }

    fun uri(raw: String): URI? = runCatching { URI(raw) }.getOrNull()

    private fun decode(raw: String) = runCatching { URLDecoder.decode(raw, "UTF-8") }.getOrNull()
}

internal data class ShellRoute(val hub: String?, val value: Map<String, String>, private val kindleUrl: String? = null) {
    fun pairedKindleHub(accounts: List<HubAccount>): String? {
        val address = kindleUrl?.let(::normalizeHubAddress) ?: return null
        return accounts.firstOrNull { normalizeHubAddress(it.url) == address }?.hubId
    }

    companion object {
        fun parse(raw: String?, extras: Map<String, String> = emptyMap()): ShellRoute? {
            val link = (raw ?: extras["link"])?.takeIf { it.length <= 8192 }
            if (link != null) {
                val uri = ShellPolicy.uri(link.trim()) ?: return null
                if (!uri.scheme.equals("bonfire", true) || uri.rawUserInfo != null || uri.rawFragment != null) return null
                if (uri.host == "home" && uri.rawPath !in setOf("", "/", "/needs_you")) return null
                val kindle = Pairing.parse(link)
                if (kindle != null) return ShellRoute(null, mapOf("kind" to "pair", "link" to link), kindle.hubUrl)
            }
            val route = Spaces.parseNotificationRoute(link, extras) ?: return null
            val value = when {
                route.approveLink != null && link != null -> mapOf("kind" to "approve", "link" to link)
                route.warp != null -> {
                    val key = route.warp.substringAfter('|')
                    if (key.split('/').let { it.size != 3 || it.any(String::isBlank) }) return null
                    mapOf("kind" to "session", "key" to key)
                }
                route.pairRequest != null -> mapOf("kind" to "pair_request", "id" to route.pairRequest)
                route.project != null -> mapOf("kind" to "project", "name" to route.project)
                route.homeTab -> mapOf("kind" to if (route.homeNeedsYou) "needs_you" else "home")
                route.spaceOnly -> mapOf("kind" to "space")
                else -> return null
            }
            return ShellRoute(route.hubId, value)
        }
    }
}

internal class UploadFraming(private val size: Long) {
    private var sent = 0L
    private var closed = false

    init {
        if (size !in 0..ShellPolicy.MAX_UPLOAD) throw BridgeFailure("invalid", "文件超过 500 MiB")
    }

    fun chunk(count: Int) {
        if (closed || count !in 1..ShellPolicy.MAX_CHUNK || sent + count > size) {
            throw BridgeFailure("invalid", "上传数据长度不符")
        }
        sent += count
    }

    fun end() {
        if (closed || sent != size) throw BridgeFailure("invalid", "上传数据长度不符")
        closed = true
    }

    fun abort() {
        closed = true
    }
}
