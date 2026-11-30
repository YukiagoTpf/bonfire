package app.bonfire.net

import app.bonfire.data.ApproveLink
import app.bonfire.data.HubAccount
import app.bonfire.data.normalizeHubUrl
import app.bonfire.data.parseApproveLink
import app.bonfire.data.parseQueryParams
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONObject
import java.net.URI

/**
 * A pairing link from a QR code: bonfire://kindle?hub=<url>&code=<code>,
 * with &pin=sha256:<hex> for a self-signed hub.
 */
data class KindleLink(val hubUrl: String, val code: String, val pin: String = "")

object Pairing {
    fun parse(text: String): KindleLink? {
        val uri = runCatching { URI.create(text.trim()) }.getOrNull() ?: return null
        if (!uri.scheme.equals("bonfire", ignoreCase = true) || !uri.host.equals("kindle", ignoreCase = true)) return null
        val params = parseQueryParams(uri.rawQuery)
        val hub = normalizeUrl(params["hub"] ?: return null) ?: return null
        val code = params["code"]?.trim().orEmpty()
        if (code.isEmpty()) return null
        val pin = params["pin"]?.trim()?.lowercase().orEmpty()
        if (pin.isNotEmpty() && !CertPin.valid(pin)) return null
        return KindleLink(hub, code, pin)
    }

    /** Parses `bonfire://approve?hub=<url>&req=<id>&code=<4-digits>[&pin=sha256:<hex>]`. */
    fun parseApprove(text: String): ApproveLink? = parseApproveLink(text)

    /** https://host[:port] without a trailing slash, or null. */
    fun normalizeUrl(s: String): String? = normalizeHubUrl(s)

    /** Trades a one-time code for this device's token (docs/protocol.md §3.4). */
    suspend fun redeem(client: OkHttpClient, link: KindleLink): HubAccount = withContext(Dispatchers.IO) {
        val body = JSONObject().put("code", link.code).put("platform", "android").toString()
            .toRequestBody("application/json".toMediaType())
        val req = Request.Builder().url(link.hubUrl + "/v1/pair").post(body).build()
        client.newCall(req).execute().use { resp ->
            when (resp.code) {
                200 -> {}
                401 -> throw PairingError("配对码不对、过期了或者已经用过，请重新生成一个")
                429 -> throw PairingError("失败次数太多，请 10 分钟后再试")
                else -> throw PairingError("Firelink 返回 ${resp.code}")
            }
            val o = JSONObject(resp.body.string())
            HubAccount(
                url = link.hubUrl, hubId = o.getString("hub_id"), hubName = o.optString("hub_name"),
                deviceId = o.getString("device_id"), role = o.optString("role"), token = o.getString("token"),
                pin = link.pin,
            )
        }
    }
}

class PairingError(message: String) : Exception(message)
