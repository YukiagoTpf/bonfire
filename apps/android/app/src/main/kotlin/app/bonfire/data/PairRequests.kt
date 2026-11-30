package app.bonfire.data

import app.bonfire.net.CertPin
import app.bonfire.net.HubError
import app.bonfire.net.LinkStatus
import bonfire.v1.PairRequest
import bonfire.v1.PairRequestOrigin
import bonfire.v1.PairRequestsUpdate
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import java.net.URI
import java.net.URLDecoder

/** Capability for sign-in requests and approvals (docs/protocol.md §2.4, §9.8). */
const val PAIR_REQUESTS_CAP = "pair_requests"

/**
 * A sign-in approval link from a desktop QR code (docs/protocol.md §9.8):
 * `bonfire://approve?hub=<url>&req=<request_id>&code=<4-digits>[&pin=sha256:<hex>]`.
 */
data class ApproveLink(
    val hubUrl: String,
    val req: String,
    val code: String,
    val pin: String = "",
)

/** Result of finding the paired space for an [ApproveLink]. */
sealed interface SpaceMatch {
    data class Matched(val hub: HubState) : SpaceMatch
    data class NotOwner(val hub: HubState) : SpaceMatch
    data object NotPaired : SpaceMatch
}

/** Content for a `pair_request` FCM notification (docs/protocol.md §9.8, §13.2). */
data class PairRequestPush(
    val hubId: String,
    val requestId: String,
    val title: String,
    val text: String,
    val subText: String,
    val matchCode: String,
    val link: String,
)

/** Whether this device is an owner on an online hub that announced `pair_requests`. */
fun HubState.supportsPairRequests(): Boolean =
    account.role == "owner" && PAIR_REQUESTS_CAP in (status as? LinkStatus.Online)?.welcome?.capabilities.orEmpty()

/** Whether to offer "扫码登录电脑" on the management tab (owner only, hidden once connected to an older hub). */
fun HubState.canOfferScanApprove(): Boolean =
    account.role == "owner" &&
        status !is LinkStatus.Rejected &&
        (status !is LinkStatus.Online || PAIR_REQUESTS_CAP in status.welcome.capabilities)

/** "macOS", "Windows", "Linux" for a machine or pairing request OS. */
fun osDisplayName(os: String): String = when (os.lowercase()) {
    "darwin", "macos" -> "macOS"
    "linux" -> "Linux"
    "windows" -> "Windows"
    else -> os
}

/** `https://host[:port]` without a trailing slash, or null (JVM-safe). */
fun normalizeHubUrl(raw: String): String? {
    val clean = raw.trim().trimEnd('/')
    if (clean.isEmpty()) return null
    val uri = runCatching { URI.create(clean) }.getOrNull() ?: return null
    val scheme = uri.scheme?.lowercase()
    if ((scheme != "https" && scheme != "http") || uri.host.isNullOrEmpty()) return null
    return uri.toString().trimEnd('/')
}

/** Canonical comparison key for hub URL matching across ports, casing and trailing slashes. */
fun normalizeHubAddress(raw: String): String? {
    val trimmed = raw.trim()
    val http = when {
        trimmed.startsWith("wss://", ignoreCase = true) -> "https://" + trimmed.substring(6)
        trimmed.startsWith("ws://", ignoreCase = true) -> "http://" + trimmed.substring(5)
        else -> trimmed
    }
    val url = http.toHttpUrlOrNull() ?: return null
    if (url.scheme != "https" && url.scheme != "http") return null
    val host = url.host.trim().lowercase()
    if (host.isEmpty()) return null
    val path = url.encodedPath.trimEnd('/')
    return "${url.scheme}://$host:${url.port}$path"
}

/** Decodes query parameters from a raw query string (JVM-safe). */
fun parseQueryParams(rawQuery: String?): Map<String, String> {
    if (rawQuery.isNullOrBlank()) return emptyMap()
    val out = linkedMapOf<String, String>()
    for (pair in rawQuery.split('&')) {
        val idx = pair.indexOf('=')
        if (idx < 0) continue
        val key = runCatching { URLDecoder.decode(pair.substring(0, idx), "UTF-8") }.getOrNull()?.trim().orEmpty()
        if (key.isEmpty()) continue
        val value = runCatching { URLDecoder.decode(pair.substring(idx + 1), "UTF-8") }.getOrNull() ?: continue
        out[key] = value
    }
    return out
}

/** Parses `bonfire://approve?hub=<url>&req=<id>&code=<4-digits>[&pin=sha256:<hex>]`. */
fun parseApproveLink(text: String): ApproveLink? {
    val trimmed = text.trim()
    if (trimmed.isEmpty()) return null
    val uri = runCatching { URI.create(trimmed) }.getOrNull() ?: return null
    if (!uri.scheme.equals("bonfire", ignoreCase = true) || !uri.host.equals("approve", ignoreCase = true)) return null
    if (!uri.rawPath.isNullOrEmpty() && uri.rawPath != "/") return null
    val params = parseQueryParams(uri.rawQuery)
    val hub = normalizeHubUrl(params["hub"] ?: return null) ?: return null
    val req = params["req"]?.trim().orEmpty()
    if (req.isEmpty()) return null
    val code = params["code"]?.trim().orEmpty()
    if (code.length != 4 || !code.all { it in '0'..'9' }) return null
    val pin = params["pin"]?.trim()?.lowercase().orEmpty()
    if (pin.isNotEmpty() && !CertPin.valid(pin)) return null
    return ApproveLink(hubUrl = hub, req = req, code = code, pin = pin)
}

/** Matches [link] against paired [states] by normalized hub address (and pin when supplied). */
fun matchSpaceForApprove(link: ApproveLink, states: List<HubState>): SpaceMatch {
    val targetAddr = normalizeHubAddress(link.hubUrl) ?: return SpaceMatch.NotPaired
    val matches = states.filter { h ->
        val addrOk = normalizeHubAddress(h.account.url) == targetAddr
        val pinOk = link.pin.isEmpty() || h.account.pin.trim().equals(link.pin, ignoreCase = true)
        addrOk && pinOk
    }
    if (matches.isEmpty()) return SpaceMatch.NotPaired
    val owner = matches.firstOrNull { it.account.role == "owner" }
    return if (owner != null) SpaceMatch.Matched(owner) else SpaceMatch.NotOwner(matches.first())
}

/** Applies a full [PairRequestsUpdate] from the hub, keeping nothing for non-owner accounts. */
fun applyPairRequestsUpdate(
    current: List<PairRequest>,
    update: PairRequestsUpdate,
    isOwner: Boolean,
): List<PairRequest> {
    if (!isOwner) return emptyList()
    if (update.pending.isEmpty()) return emptyList()
    val seen = hashSetOf<String>()
    val out = ArrayList<PairRequest>(update.pending.size)
    for (req in update.pending) {
        if (req.request_id.isNotBlank() && seen.add(req.request_id)) {
            out += req
        }
    }
    return out
}

fun removePairRequest(current: List<PairRequest>, requestId: String): List<PairRequest> =
    if (current.isEmpty()) current else current.filterNot { it.request_id == requestId }

/** Unexpired sign-in requests to show on the home screen for [h] (owners only). */
fun visiblePairRequests(h: HubState, now: Long): List<PairRequest> {
    if (h.account.role != "owner" || h.pairRequests.isEmpty()) return emptyList()
    return h.pairRequests.filter { it.expires_at_ms <= 0L || it.expires_at_ms > now }
}

fun pairRequestOriginText(req: PairRequest): String = when (req.origin) {
    PairRequestOrigin.PAIR_REQUEST_ORIGIN_MACHINE -> {
        val machine = req.machine_name.trim().ifEmpty { req.machine_id.trim() }
        if (machine.isNotEmpty()) "来自已连接的电脑 $machine" else "来自已连接的电脑"
    }
    else -> {
        val ip = req.remote_ip.trim()
        if (ip.isNotEmpty()) "来自 $ip" else "来自网络请求"
    }
}

fun pairRequestPlatformLabel(platform: String): String = when (platform.lowercase()) {
    "desktop" -> "桌面端"
    else -> platform
}

fun pairRequestDeviceSubtitle(req: PairRequest): String = listOf(
    req.os.trim().takeIf { it.isNotEmpty() }?.let(::osDisplayName),
    pairRequestPlatformLabel(req.platform.trim()).takeIf { it.isNotEmpty() },
).filterNotNull().joinToString(" · ")

fun pairRequestErrorText(e: HubError, what: String): String = when (e.code) {
    "not_found" -> "这个登录请求已经过期或已被处理"
    "forbidden" -> "只有 owner 设备能批准登录"
    "unsupported" -> "这个 Firelink 还不支持登录请求"
    "timeout" -> if (e.inFlight) "可能已经处理了，看电脑和待批列表确认" else "Firelink 没回应，再试一次"
    "disconnected" -> if (e.inFlight) "可能已经处理了，看电脑和待批列表确认" else "没连上 Firelink，连上后再试"
    else -> "没能$what" + (e.message?.let { "（$it）" } ?: "")
}

/** Parses FCM payload for `kind = "pair_request"` (docs/protocol.md §9.8, §13.2). */
fun parsePairRequestPush(d: Map<String, String>): PairRequestPush? {
    if (d["kind"] != "pair_request") return null
    val hubId = Spaces.pushHubId(d) ?: return null
    val requestId = d["request_id"]?.trim()?.takeIf { it.isNotEmpty() } ?: return null
    val matchCode = d["match_code"]?.trim()?.takeIf { it.isNotEmpty() } ?: return null
    val machine = d["machine"]?.trim().orEmpty()
    val text = if (machine.isNotEmpty()) {
        "$machine 上的桌面端想登录 · 核对 $matchCode"
    } else {
        "桌面端想登录 · 核对 $matchCode"
    }
    val subText = listOfNotNull(
        d["hub_name"]?.trim()?.takeIf { it.isNotEmpty() },
        d["os"]?.trim()?.takeIf { it.isNotEmpty() }?.let(::osDisplayName),
    ).joinToString(" · ")
    val link = URI("bonfire", "pair-request", "/$hubId/$requestId", null).toASCIIString()
    return PairRequestPush(
        hubId = hubId,
        requestId = requestId,
        title = "登录请求",
        text = text,
        subText = subText,
        matchCode = matchCode,
        link = link,
    )
}
