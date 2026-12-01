package app.bonfire.net

import app.bonfire.data.PAIR_REQUESTS_CAP
import app.bonfire.data.SPACES_CAP
import bonfire.v1.Error

/** An error reply from the hub (docs/protocol.md §10). */
class HubError(val code: String, message: String, val detail: Error? = null, val sent: Boolean = false) : Exception(message) {
    val inFlight: Boolean get() = sent || detail?.in_flight == true
}

/** Close codes (docs/protocol.md §3.3). */
object CloseCode {
    const val VERSION = 4400
    const val AUTH = 4401
    const val REPLACED = 4409
    const val REVOKED = 4410
}

internal object HubProtocol {
    const val PROTOCOL_VERSION = 1
    val CLIENT_CAPABILITIES = listOf("terminal", "hub_update", SPACES_CAP, "fire_keeper_swap", PAIR_REQUESTS_CAP)
    const val CALL_TIMEOUT = 40_000L
    const val DISCONNECTED = "没连上 Firelink"
}
