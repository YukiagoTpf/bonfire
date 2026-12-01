package app.bonfire.shell

import app.bonfire.net.HubError
import app.bonfire.net.HubProtocol
import bonfire.v1.Envelope
import bonfire.v1.Interaction
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.withTimeoutOrNull

internal fun interface NativeCall {
    suspend fun call(body: Envelope, timeout: Long): Envelope
    suspend fun interaction(id: String): Interaction? = null
}

internal suspend fun NativeCall.call(body: Envelope): Envelope = call(body, HubProtocol.CALL_TIMEOUT)

internal abstract class NativeHubCalls(private val welcomed: (String) -> NativeCall?) {
    suspend fun <T> withLink(hub: String, block: suspend (NativeCall) -> T): T {
        val wire = welcomed(hub)
        return if (wire != null) block(wire) else withShortLink(hub, block)
    }

    protected abstract suspend fun <T> withShortLink(hub: String, block: suspend (NativeCall) -> T): T
}

/** One pending request table per socket. Late native replies never reach the page. */
internal class NativeReplies {
    private var next = FIRST_ID
    private val pending = mutableMapOf<Long, CompletableDeferred<Envelope>>()

    suspend fun call(body: Envelope, timeout: Long, send: (Envelope) -> Boolean): Envelope {
        val id = next++
        val reply = CompletableDeferred<Envelope>()
        pending[id] = reply
        try {
            if (!send(body.copy(v = HubProtocol.PROTOCOL_VERSION, id = id))) throw disconnected()
            val result = withTimeoutOrNull(timeout) { reply.await() }
                ?: throw HubError("timeout", "Firelink 没有回应", sent = true)
            result.error?.let { throw HubError(it.code, it.message, it) }
            return result
        } finally {
            pending.remove(id)
        }
    }

    fun receive(frame: Envelope, onTunnel: (Envelope) -> Unit = {}): Boolean {
        if (reserved(frame.reply_to)) {
            pending.remove(frame.reply_to)?.complete(frame)
            return true
        }
        if (frame.tunnelEventId()?.startsWith(NATIVE_TUNNEL_PREFIX) != true) return false
        onTunnel(frame)
        return true
    }

    fun close() {
        pending.values.forEach { it.completeExceptionally(disconnected(sent = true)) }
        pending.clear()
    }

    companion object {
        const val FIRST_ID = 1L shl 62
        fun reserved(id: Long) = id < 0 || id >= FIRST_ID
        fun disconnected(sent: Boolean = false) = HubError("disconnected", HubProtocol.DISCONNECTED, sent = sent)
    }
}
