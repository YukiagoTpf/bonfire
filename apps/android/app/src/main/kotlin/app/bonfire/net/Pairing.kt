package app.bonfire.net

import android.net.Uri
import app.bonfire.data.HubAccount
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONObject

/**
 * A pairing link from a QR code: bonfire://kindle?hub=<url>&code=<code>,
 * with &pin=sha256:<hex> for a self-signed hub.
 */
data class KindleLink(val hubUrl: String, val code: String, val pin: String = "")

object Pairing {
    fun parse(text: String): KindleLink? {
        val uri = runCatching { Uri.parse(text.trim()) }.getOrNull() ?: return null
        if (uri.scheme != "bonfire" || uri.host != "kindle") return null
        val hub = normalizeUrl(uri.getQueryParameter("hub") ?: return null) ?: return null
        val code = uri.getQueryParameter("code")?.trim().orEmpty()
        if (code.isEmpty()) return null
        val pin = uri.getQueryParameter("pin").orEmpty()
        if (pin.isNotEmpty() && !CertPin.valid(pin)) return null
        return KindleLink(hub, code, pin)
    }

    /** https://host[:port] without a trailing slash, or null. */
    fun normalizeUrl(s: String): String? {
        val u = runCatching { Uri.parse(s.trim().trimEnd('/')) }.getOrNull() ?: return null
        if ((u.scheme != "https" && u.scheme != "http") || u.host.isNullOrEmpty()) return null
        return u.toString()
    }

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
