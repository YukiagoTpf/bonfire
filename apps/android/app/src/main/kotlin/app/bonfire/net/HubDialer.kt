package app.bonfire.net

import app.bonfire.data.RelayRoute
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.WebSocket
import okhttp3.WebSocketListener

/** Authenticated direct and CONNECT transports, shared by the native and WebView clients. */
internal class HubDialer(
    private val url: String,
    private val token: String,
    val direct: OkHttpClient,
    private val relayClient: (RelayRoute) -> OkHttpClient,
) {
    private var cachedRelay: Pair<RelayRoute, OkHttpClient>? = null

    fun client(via: RelayRoute?): OkHttpClient {
        if (via == null) return direct
        cachedRelay?.let { if (it.first == via) return it.second }
        return relayClient(via).also { cachedRelay = via to it }
    }

    fun open(client: OkHttpClient, listener: WebSocketListener): WebSocket =
        client.newWebSocket(request("/v1/client").build(), listener)

    fun request(path: String): Request.Builder =
        Request.Builder().url(url + path).header("Authorization", "Bonfire $token")

    companion object {
        fun rejected(code: Int) = code in setOf(CloseCode.VERSION, CloseCode.AUTH, CloseCode.REPLACED, CloseCode.REVOKED)
    }
}
