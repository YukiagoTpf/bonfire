package app.bonfire.data

import android.content.Context
import app.bonfire.net.LinkStatus
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import java.net.URI
import java.net.URLDecoder
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/** How the active link reaches a space (docs/spaces.md §2.3, §3.2). */
sealed interface SpaceTransport {
    data object Direct : SpaceTransport

    data class Relay(val viaHubId: String, val viaHubName: String) : SpaceTransport {
        /** Accessibility label for the relay mark: 「经<P 名>中转」. */
        val contentDescription: String
            get() {
                val clean = viaHubName.trim()
                return if (clean.isEmpty()) "经中转连接" else "经${clean}中转"
            }
    }

    val isRelayed: Boolean get() = this is Relay
}

/** Proxy connection details for reaching a space through an online relaying hub (docs/spaces.md §2.2–2.3). */
data class RelayRoute(
    val viaHubId: String,
    val viaHubName: String,
    val proxyHost: String,
    val proxyPort: Int,
    val proxyPin: String?,
    val proxyDeviceId: String,
    val proxyToken: String,
)

/**
 * Per-space isolation and switching (docs/spaces.md §5 S4): Android is
 * transitional, so it keeps the paired hub list, isolates every tab/list/
 * badge to the active space, and exposes a minimal switcher + notification
 * routing without cross-space mixing.
 */

interface ActiveHubStore {
    fun load(): String?
    fun save(hubId: String?)
}

class PrefsActiveHubStore(context: Context) : ActiveHubStore {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)

    override fun load(): String? = prefs.getString(KEY, null)?.trim()?.ifEmpty { null }

    override fun save(hubId: String?) {
        val e = prefs.edit()
        if (hubId.isNullOrBlank()) e.remove(KEY) else e.putString(KEY, hubId)
        e.apply()
    }

    private companion object {
        const val PREFS = "spaces"
        const val KEY = "activeHubId"
    }
}

/** Tracks and persists the active hub id, defaulting to the first paired hub. */
class ActiveSpace(private val store: ActiveHubStore) {
    var current: String? = store.load()?.trim()?.ifEmpty { null }
        private set

    fun resolve(states: List<HubState>): String? = Spaces.resolveActiveHubId(current, states)

    fun select(hubId: String) {
        val clean = hubId.trim().ifEmpty { null }
        current = clean
        store.save(clean)
    }

    /** Reconciles the stored active hub id against [states], persisting a fallback when needed. */
    fun reconcile(states: List<HubState>): String? {
        val next = resolve(states)
        if (next != current) {
            current = next
            store.save(next)
        }
        return next
    }

    /**
     * Updates the active hub after [removedHubId] is removed, given the hub
     * order prior to removal. Removing the active hub falls back to the next
     * hub in order (wrapping to the first remaining hub when the last was removed).
     */
    fun onRemove(removedHubId: String, orderBeforeRemoval: List<String>): String? {
        val remaining = orderBeforeRemoval.filter { it != removedHubId }
        val next = if (current == removedHubId) {
            val idx = orderBeforeRemoval.indexOf(removedHubId)
            when {
                idx in 0 until remaining.size -> remaining[idx]
                else -> remaining.firstOrNull()
            }
        } else {
            current?.takeIf { it in remaining } ?: remaining.firstOrNull()
        }
        if (next != current || next == null) {
            current = next
            store.save(next)
        }
        return next
    }
}

/** One entry in the space switcher row. */
data class SwitcherSpace(
    val hubId: String,
    val name: String,
    val active: Boolean,
    val hasWaiting: Boolean,
    val relayDescription: String? = null,
)

/** Parsed destination from a notification tap or deep-link intent. */
data class NotificationRoute(
    val hubId: String? = null,
    /** "hubId|machine/env/session" for session opening. */
    val warp: String? = null,
    val project: String? = null,
    val homeTab: Boolean = false,
    val homeNeedsYou: Boolean = false,
    val spaceOnly: Boolean = false,
    val pairRequest: String? = null,
    val approveLink: ApproveLink? = null,
)

/** Content-free waiting notice for another space (`kind = "space_waiting"`, docs/protocol.md §11.7). */
data class SpaceWaitingNotification(
    val hubId: String,
    val title: String,
    val text: String,
    val link: String,
)

object Spaces {
    fun spaceName(h: HubState): String = h.account.hubName.ifBlank { h.account.hubId }

    fun resolveActiveHubId(savedId: String?, states: List<HubState>): String? {
        if (states.isEmpty()) return null
        if (!savedId.isNullOrBlank() && states.any { it.account.hubId == savedId }) return savedId
        return states.first().account.hubId
    }

    /** Returns only the single active hub state so nothing downstream can mix spaces. */
    fun scope(states: List<HubState>, activeHubId: String?): List<HubState> {
        val id = resolveActiveHubId(activeHubId, states) ?: return emptyList()
        return states.filter { it.account.hubId == id }
    }

    /** Waiting count computed strictly from [h]'s own fleet (boards included). */
    fun waitingCount(h: HubState, now: Long): Int {
        val only = listOf(h)
        return Home.of(placed(only, now), boards = BoardEnv.all(only, now)).waitingCount
    }

    /**
     * Whether [h] has waiting items for the switcher red dot:
     * uses [h]'s own live fleet when online, else matches `hub_id` against
     * `LinkedSpace` advertised by other online hubs (`docs/spaces.md`, S4/relay).
     */
    fun hasWaiting(h: HubState, allStates: List<HubState>, now: Long): Boolean {
        if (h.status is LinkStatus.Online && h.fleet.rev > 0) {
            return waitingCount(h, now) > 0
        }
        val targetId = h.account.hubId
        return allStates.any { other ->
            other.account.hubId != targetId &&
                other.status is LinkStatus.Online &&
                (other.fleet.spaces[targetId]?.waiting ?: 0) > 0
        }
    }

    /**
     * Finds a relay route for [targetHubId]: only an online other hub P whose
     * own transport is direct and whose `fleet.spaces` lists [targetHubId] with
     * `relay = true` over a TLS URL (`https://` / `wss://`). Prefers `reachable`.
     */
    fun relayRoute(targetHubId: String, candidates: List<HubState>, requireOnline: Boolean = true): RelayRoute? {
        if (targetHubId.isBlank()) return null
        val ordered = candidates.sortedByDescending { it.fleet.spaces[targetHubId]?.reachable == true }
        for (c in ordered) {
            if (c.account.hubId == targetHubId) continue
            if (requireOnline && c.status !is LinkStatus.Online) continue
            if (c.transport.isRelayed) continue
            val linked = c.fleet.spaces[targetHubId] ?: continue
            if (!linked.relay) continue
            if (c.account.deviceId.isBlank() || c.account.token.isBlank()) continue
            val (host, port) = parseTlsHostPort(c.account.url) ?: continue
            val pin = c.account.pin.trim().ifEmpty { null }
            return RelayRoute(
                viaHubId = c.account.hubId,
                viaHubName = spaceName(c),
                proxyHost = host,
                proxyPort = port,
                proxyPin = pin,
                proxyDeviceId = c.account.deviceId,
                proxyToken = c.account.token,
            )
        }
        return null
    }

    private fun parseTlsHostPort(rawUrl: String): Pair<String, Int>? {
        val trimmed = rawUrl.trim()
        val normalized = if (trimmed.startsWith("wss://", ignoreCase = true)) {
            "https://" + trimmed.substring(6)
        } else {
            trimmed
        }
        val url = normalized.toHttpUrlOrNull() ?: return null
        if (!url.isHttps) return null
        val host = url.host.trim().ifEmpty { return null }
        val port = url.port
        if (port !in 1..65535) return null
        return host to port
    }

    /**
     * Chips for the top space switcher. Hidden (empty) when at most one hub is
     * paired; only other spaces show a red dot when they have waiting items.
     */
    fun switcher(states: List<HubState>, activeHubId: String?, now: Long): List<SwitcherSpace> {
        if (states.size <= 1) return emptyList()
        val resolved = resolveActiveHubId(activeHubId, states)
        return states.map { h ->
            val isActive = h.account.hubId == resolved
            val relayDesc = if (h.status is LinkStatus.Online) {
                (h.transport as? SpaceTransport.Relay)?.contentDescription
            } else {
                null
            }
            SwitcherSpace(
                hubId = h.account.hubId,
                name = spaceName(h),
                active = isActive,
                hasWaiting = !isActive && hasWaiting(h, states, now),
                relayDescription = relayDesc,
            )
        }
    }

    /**
     * Unreachable notice for the active space (docs/spaces.md §3.2):
     * "连不上 <空间>，显示的是 HH:mm 的缓存" (with date when from an earlier day).
     */
    fun unreachableNotice(h: HubState?, now: Long): String? {
        if (h == null || !h.stale(now) || h.status is LinkStatus.Rejected) return null
        val name = spaceName(h)
        return if (h.heardAt > 0) "连不上 $name，显示的是 ${formatCacheTime(h.heardAt, now)} 的缓存"
        else "连不上 $name，显示的是缓存"
    }

    /** Reads `hub_id` (preferred) or legacy `hub` from a push payload or extras map. */
    fun pushHubId(data: Map<String, String>): String? =
        data["hub_id"]?.trim()?.takeIf { it.isNotEmpty() } ?: data["hub"]?.trim()?.takeIf { it.isNotEmpty() }

    /**
     * Parses a notification or deep-link tap on the JVM so routing can be
     * verified without Android framework stubs.
     */
    fun parseNotificationRoute(uriString: String?, extras: Map<String, String> = emptyMap()): NotificationRoute? {
        val extraHub = pushHubId(extras)
        val extraSession = extras["session"]?.trim()?.takeIf { it.isNotEmpty() }
        val effectiveUri = uriString?.takeIf { it.isNotBlank() } ?: extras["link"]?.takeIf { it.isNotBlank() }
        if (extras["kind"] == "space_waiting" && extraHub != null && effectiveUri == null) {
            return NotificationRoute(hubId = extraHub, spaceOnly = true)
        }
        if (effectiveUri != null) {
            val uri = runCatching { URI.create(effectiveUri) }.getOrNull()
            if (uri != null && uri.scheme == "bonfire") {
                val seg = uri.path.orEmpty().trim('/').split('/').filter { it.isNotEmpty() }
                when {
                    uri.host == "warp" && seg.size == 4 -> {
                        val hub = seg[0]
                        return NotificationRoute(hubId = hub, warp = "$hub|${seg.drop(1).joinToString("/")}")
                    }
                    uri.host == "space" && seg.size == 1 -> {
                        return NotificationRoute(hubId = seg[0], spaceOnly = true)
                    }
                    uri.host == "project" && seg.size == 2 -> {
                        return NotificationRoute(hubId = seg[0], project = seg[1])
                    }
                    uri.host == "project" && seg.size == 1 -> {
                        val queryHub = queryParam(uri.rawQuery, "hub_id") ?: queryParam(uri.rawQuery, "hub") ?: extraHub
                        return NotificationRoute(hubId = queryHub, project = seg[0])
                    }
                    uri.host == "home" -> {
                        return NotificationRoute(hubId = extraHub, homeTab = true, homeNeedsYou = seg.firstOrNull() == "needs_you")
                    }
                    (uri.host == "pair-request" || uri.rawAuthority == "pair_request") && seg.size == 2 -> {
                        return NotificationRoute(hubId = seg[0], pairRequest = seg[1])
                    }
                    uri.host == "approve" -> {
                        parseApproveLink(effectiveUri)?.let { return NotificationRoute(approveLink = it) }
                    }
                }
            }
        }
        if (extraHub != null) {
            if (extras["kind"] == "pair_request") {
                extras["request_id"]?.trim()?.takeIf { it.isNotEmpty() }?.let { reqId ->
                    return NotificationRoute(hubId = extraHub, pairRequest = reqId)
                }
            }
            if (extraSession != null) {
                return NotificationRoute(hubId = extraHub, warp = "$extraHub|$extraSession")
            }
            extras["project_name"]?.trim()?.takeIf { it.isNotEmpty() }?.let { proj ->
                return NotificationRoute(hubId = extraHub, project = proj)
            }
            return NotificationRoute(hubId = extraHub, spaceOnly = true)
        }
        return null
    }

    /**
     * Parses a relayed `space_waiting` push payload without exposing any session
     * details: title comes from `hub_name`, text stays as sent, and tapping
     * always routes to `bonfire://space/<hub_id>`.
     */
    fun parseSpaceWaiting(d: Map<String, String>): SpaceWaitingNotification? {
        val kind = d["kind"]?.trim()
        if (!kind.isNullOrEmpty() && kind != "space_waiting") return null
        val hubId = pushHubId(d) ?: return null
        val waiting = d["waiting"]?.trim()?.toIntOrNull()
        if (waiting != null && waiting <= 0) return null
        val title = d["hub_name"]?.trim()?.takeIf { it.isNotEmpty() }
            ?: d["title"]?.trim()?.takeIf { it.isNotEmpty() }
            ?: hubId
        val rawText = d["text"].orEmpty()
        val text = rawText.ifBlank { waiting?.let { "有 $it 件事要你回答" } ?: "有待处理事项" }
        val defaultLink = URI("bonfire", "space", "/$hubId", null).toASCIIString()
        val rawLink = d["link"]?.trim()?.takeIf { it.isNotEmpty() }
        val route = rawLink?.let { parseNotificationRoute(it) }
        val link = if (rawLink != null && route?.spaceOnly == true && route.hubId == hubId) rawLink else defaultLink
        return SpaceWaitingNotification(hubId = hubId, title = title, text = text, link = link)
    }

    private fun queryParam(rawQuery: String?, key: String): String? {
        if (rawQuery.isNullOrBlank()) return null
        for (pair in rawQuery.split('&')) {
            val idx = pair.indexOf('=')
            val k = if (idx >= 0) pair.substring(0, idx) else pair
            if (k == key && idx >= 0) {
                val v = runCatching { URLDecoder.decode(pair.substring(idx + 1), "UTF-8") }.getOrNull()?.trim()
                if (!v.isNullOrEmpty()) return v
            }
        }
        return null
    }
}

/** When a cache is from: HH:mm today, else MM/dd HH:mm. */
fun formatCacheTime(ms: Long, now: Long): String {
    val day = SimpleDateFormat("yyyyMMdd", Locale.getDefault())
    val pattern = if (day.format(Date(ms)) == day.format(Date(now))) "HH:mm" else "MM/dd HH:mm"
    return SimpleDateFormat(pattern, Locale.getDefault()).format(Date(ms))
}
