package app.bonfire.shell

import com.google.gson.GsonBuilder
import com.google.gson.JsonObject
import com.google.gson.Strictness
import com.google.gson.stream.JsonReader
import com.google.gson.stream.JsonToken
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.launch
import java.io.StringReader
import java.util.ArrayDeque
import java.util.Base64

internal class BridgeFailure(val code: String, message: String) : Exception(message)

internal enum class BridgeOp(val cast: Boolean = false) {
    bootstrap, pair, scanQr, switchSpace, forget, connect,
    send(true), disconnect(true), uploadStart, uploadChunk, uploadEnd, uploadAbort(true),
    openExternal, openFile, portTitle, openPort, persona, settings, setSetting, notificationSettings(true),
    checkUpdate, installUpdate, ready(true), backResult(true), hello(true),
}

internal class BridgeArgs(private val json: JsonObject) {
    private var decoded: ByteArray? = null

    fun text(key: String, max: Int = 2048, empty: Boolean = false): String {
        val value = json[key]?.takeIf { it.isJsonPrimitive }?.asJsonPrimitive
        if (value == null || !value.isString) invalid()
        return value.asString.takeIf { it.length <= max && (empty || it.isNotBlank()) } ?: invalid()
    }

    fun integer(key: String, min: Long = 0, max: Long = MAX_JS_ID): Long {
        val value = json[key]?.takeIf { it.isJsonPrimitive }?.asJsonPrimitive
        if (value == null || !value.isNumber) invalid()
        return value.asString.toLongOrNull()?.takeIf { it in min..max } ?: invalid()
    }

    fun flag(key: String): Boolean {
        val value = json[key]?.takeIf { it.isJsonPrimitive }?.asJsonPrimitive
        if (value == null || !value.isBoolean) invalid()
        return value.asBoolean
    }

    fun bytes(key: String, max: Int): ByteArray {
        decoded?.let { return it }
        val value = text(key, encodedSize(max))
        if (value.length % 4 != 0) invalid()
        val bytes = runCatching { Base64.getDecoder().decode(value) }.getOrNull() ?: invalid()
        if (bytes.isEmpty() || bytes.size > max) invalid()
        return bytes.also { decoded = it }
    }

    fun has(key: String) = json.has(key)

    fun keys(vararg expected: String) {
        if (json.keySet() != expected.toSet()) invalid()
    }
}

private const val MAX_JS_ID = 9_007_199_254_740_991L
private fun encodedSize(bytes: Int) = (bytes + 2) / 3 * 4
private fun invalid(): Nothing = throw BridgeFailure("invalid", "桥接参数不正确")

/** Session-local dispatcher. All inputs and event delivery run on the owning UI thread. */
internal class BridgeDispatcher(
    private val scope: CoroutineScope,
    private val state: () -> Any? = { null },
    private val dispatch: suspend (BridgeOp, BridgeArgs) -> Any?,
) {
    private var send: ((String) -> Unit)? = null
    private var incompatible = false
    private var pendingRequests = 0
    private val events = ArrayDeque<String>()

    fun emit(event: String, value: Any?) {
        if (incompatible) return
        val json = gson.toJson(mapOf("t" to "ev", "ev" to event, "v" to value))
        val post = send
        if (post != null) {
            post(json)
        } else {
            if (events.size == 64) events.removeFirst()
            events.addLast(json)
        }
    }

    fun receive(raw: String, origin: String, mainFrame: Boolean, post: (String) -> Unit) {
        if (!ShellPolicy.bridgeOrigin(origin, mainFrame) || incompatible) return
        if (raw.length > encodedSize(ShellPolicy.MAX_FRAME) + 512) {
            // Only correlate a bounded leading request header. Never parse the oversized body.
            requestId(raw)?.let { error(post, it, "too_large", "桥接消息过大") }
            return
        }
        val root = parseBridgeJson(raw) ?: run {
            requestId(raw)?.let { error(post, it, "invalid", "桥接参数不正确") }
            return
        }
        val top = BridgeArgs(root)
        val type = runCatching { top.text("t", 4) }.getOrNull() ?: return
        if (type != "req" && type != "cast") return
        val id = if (type == "req") runCatching { top.integer("id", 1) }.getOrNull() ?: return else null
        try {
            val fields = if (id != null) listOf("t", "id", "op") else listOf("t", "op")
            top.keys(*(fields + if (top.has("a")) listOf("a") else emptyList()).toTypedArray())
            val name = top.text("op", 32)
            val op = BridgeOp.entries.firstOrNull { it.name == name }
                ?: throw BridgeFailure("unknown_op", "不认识这个桥接操作")
            if (op.cast != (id == null)) invalid()
            val json = root["a"]?.let { if (it.isJsonObject) it.asJsonObject else invalid() } ?: JsonObject()
            val args = BridgeArgs(json)
            validate(op, args)
            if (op == BridgeOp.hello) {
                if (send != null) return
                if (args.integer("v") != 1L) {
                    incompatible = true
                    events.clear()
                    post(gson.toJson(mapOf("t" to "ev", "ev" to "state", "v" to state())))
                    return
                }
                send = post
                while (events.isNotEmpty()) post(events.removeFirst())
                return
            }
            if (send == null) throw BridgeFailure("not_ready", "桥接还没有就绪")
            if (id != null && pendingRequests >= 16) throw BridgeFailure("busy", "桥接请求太多")
            if (id != null) pendingRequests++
            scope.launch(start = CoroutineStart.UNDISPATCHED) {
                try {
                    val value = dispatch(op, args)
                    if (id != null) post(gson.toJson(mapOf("t" to "res", "id" to id, "ok" to true, "v" to value)))
                } catch (e: CancellationException) {
                    throw e
                } catch (e: BridgeFailure) {
                    if (id != null) error(post, id, e.code, e.message.orEmpty())
                } catch (_: Exception) {
                    if (id != null) error(post, id, "failed", "操作失败")
                } finally {
                    if (id != null) pendingRequests--
                }
            }
        } catch (e: BridgeFailure) {
            if (id != null) error(post, id, e.code, e.message.orEmpty())
        }
    }

    private fun validate(op: BridgeOp, a: BridgeArgs) {
        when (op) {
            BridgeOp.bootstrap, BridgeOp.scanQr, BridgeOp.forget, BridgeOp.settings,
            BridgeOp.notificationSettings, BridgeOp.checkUpdate, BridgeOp.installUpdate, BridgeOp.ready -> a.keys()
            BridgeOp.hello -> { a.keys("v"); a.integer("v") }
            BridgeOp.switchSpace -> { a.keys("id"); a.text("id", 200) }
            BridgeOp.connect, BridgeOp.disconnect -> { a.keys("wire"); a.text("wire", 128) }
            BridgeOp.send -> {
                a.keys("wire", "b64")
                a.text("wire", 128)
                a.bytes("b64", ShellPolicy.MAX_FRAME)
            }
            BridgeOp.pair -> if (a.has("link")) {
                a.keys("link")
                a.text("link", 8192)
            } else {
                a.keys("address", "code", "pin")
                if (a.text("address").toByteArray().size > 2048) invalid()
                a.text("code", 256)
                a.text("pin", 71, empty = true)
            }
            BridgeOp.uploadStart -> {
                a.keys("query", "size", "type", "name")
                if (ShellPolicy.uploadQuery(a.text("query", 4096)) == null) invalid()
                a.integer("size", max = ShellPolicy.MAX_UPLOAD)
                a.text("type", 256, empty = true)
                a.text("name", 1024, empty = true)
            }
            BridgeOp.uploadChunk -> {
                a.keys("upload", "b64")
                a.text("upload", 128)
                a.bytes("b64", ShellPolicy.MAX_CHUNK)
            }
            BridgeOp.uploadEnd, BridgeOp.uploadAbort -> { a.keys("upload"); a.text("upload", 128) }
            BridgeOp.openExternal -> {
                a.keys("url")
                if (!ShellPolicy.external(a.text("url"))) invalid()
            }
            BridgeOp.openFile -> {
                a.keys("path", "name", "type")
                if (ShellPolicy.openFile(a.text("path", 2112)) == null) invalid()
                a.text("name", 1024, empty = true)
                a.text("type", 256, empty = true)
            }
            BridgeOp.portTitle, BridgeOp.openPort -> {
                val open = op == BridgeOp.openPort
                if (open) a.keys("machine", "env", "port", "path") else a.keys("machine", "env", "port")
                val target = PortTarget(a)
                if (!ShellPolicy.portId(target.machine) || !ShellPolicy.portId(target.env)) invalid()
                if (open && !ShellPolicy.portPath(a.text("path"))) invalid()
            }
            BridgeOp.persona -> {
                when (a.text("method", 6)) {
                    "PUT" -> {
                        a.keys("family", "method", "b64", "type")
                        a.bytes("b64", ShellPolicy.MAX_PERSONA)
                        if (ShellPolicy.personaImageType(a.text("type", 256)) == null) invalid()
                    }
                    "DELETE" -> a.keys("family", "method")
                    else -> invalid()
                }
                if (ShellPolicy.personaPath(a.text("family", 40)) == null) invalid()
            }
            BridgeOp.setSetting -> {
                a.keys("key", "value")
                when (a.text("key", 32)) {
                    "turnDone" -> if (a.text("value", 40) !in turnDoneValues) invalid()
                    "muteNeedsYou", "pushAtComputer", "liveNotification" -> a.flag("value")
                    else -> invalid()
                }
            }
            BridgeOp.backResult -> { a.keys("id", "handled"); a.integer("id", 1); a.flag("handled") }
        }
    }

    private fun error(post: (String) -> Unit, id: Long, code: String, message: String) {
        post(gson.toJson(mapOf("t" to "res", "id" to id, "ok" to false, "err" to code, "msg" to message)))
    }

    private fun requestId(raw: String): Long? = requestPrefix.find(raw.take(128))?.groupValues?.get(1)
        ?.toLongOrNull()?.takeIf { it in 1..MAX_JS_ID }

    companion object {
        internal val gson = GsonBuilder().serializeNulls().create()
        private val requestPrefix = Regex("""^\s*\{\s*"t"\s*:\s*"req"\s*,\s*"id"\s*:\s*(\d{1,16})\s*,""")
        private val turnDoneValues = setOf("TURN_DONE_PUSH_UNSPECIFIED", "TURN_DONE_PUSH_ALWAYS", "TURN_DONE_PUSH_LONG", "TURN_DONE_PUSH_NEVER")
    }
}

/** The bridge only accepts a top-level object containing two levels of scalar fields. */
private fun parseBridgeJson(raw: String): JsonObject? = runCatching {
    JsonReader(StringReader(raw)).use { reader ->
        reader.strictness = Strictness.STRICT
        var duplicate = false
        fun readObject(depth: Int): JsonObject {
            val obj = JsonObject()
            reader.beginObject()
            var fieldCount = 0
            while (reader.hasNext()) {
                if (++fieldCount > 12) invalid()
                val key = reader.nextName()
                if (obj.has(key)) duplicate = true
                when (reader.peek()) {
                    JsonToken.BEGIN_OBJECT -> if (depth == 0 && key == "a") obj.add(key, readObject(1)) else invalid()
                    JsonToken.STRING -> obj.addProperty(key, reader.nextString())
                    JsonToken.NUMBER -> obj.addProperty(key, reader.nextString().toLongOrNull() ?: invalid())
                    JsonToken.BOOLEAN -> obj.addProperty(key, reader.nextBoolean())
                    else -> invalid()
                }
            }
            reader.endObject()
            return obj
        }
        val obj = readObject(0)
        if (reader.peek() != JsonToken.END_DOCUMENT) invalid()
        if (duplicate) obj.addProperty("_duplicate", true)
        obj
    }
}.getOrNull()
