package app.bonfire.shell

import app.bonfire.data.HubAccount
import okhttp3.Call
import okhttp3.MediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.Response
import okio.BufferedSink
import java.io.ByteArrayInputStream
import java.io.FilterInputStream
import java.io.IOException
import java.io.InputStream
import java.util.concurrent.TimeUnit

/** Each transfer retains its original account. Retiring a space cancels its in-flight work. */
internal class ShellHttp(private val route: (HubAccount) -> OkHttpClient) {
    internal class Space(val account: HubAccount) {
        private val calls = mutableSetOf<Call>()
        @Volatile var retired = false
            private set

        @Synchronized
        fun start(client: OkHttpClient, request: Request): Call {
            if (retired) throw IOException("space closed")
            return client.newCall(request).also { calls += it }
        }

        @Synchronized
        fun done(call: Call) {
            calls -= call
        }

        @Synchronized
        fun retire() {
            retired = true
            calls.forEach(Call::cancel)
            calls.clear()
        }
    }

    @Volatile var current: Space? = null
        private set

    fun activate(account: HubAccount?) {
        current?.retire()
        current = account?.let(::Space)
    }

    fun client(space: Space): OkHttpClient = route(space.account).newBuilder()
        .followRedirects(false).followSslRedirects(false)
        .build()

    fun request(space: Space, resource: String): Request.Builder =
        Request.Builder().url(space.account.url + resource).header("Authorization", "Bonfire ${space.account.token}")

    fun persona(space: Space, family: String, method: String, bytes: ByteArray, type: MediaType?): Map<String, Any> {
        if (space.account.role != "owner") throw BridgeFailure("forbidden", "只有主人设备能修改人设图")
        val path = checkNotNull(ShellPolicy.personaPath(family))
        val body = object : RequestBody() {
            override fun contentType() = type
            override fun contentLength() = bytes.size.toLong()
            override fun isOneShot() = true
            override fun writeTo(sink: BufferedSink) { sink.write(bytes) }
        }
        val client = client(space).newBuilder().retryOnConnectionFailure(false).callTimeout(30, TimeUnit.SECONDS).build()
        val call = space.start(client, request(space, path).method(method, body).build())
        try {
            call.execute().use { response ->
                val source = response.body.source()
                if (source.request(ShellPolicy.MAX_PERSONA_REPLY + 1L)) {
                    throw BridgeFailure("too_large", "Firelink 的回复过大")
                }
                return mapOf("status" to response.code, "body" to source.readUtf8())
            }
        } finally {
            space.done(call)
        }
    }

    fun media(space: Space, path: String, method: String, headers: Map<String, String>): MediaResponse {
        require(ShellPolicy.media(path, method) != null)
        val client = client(space)
        val req = request(space, path).method(method, null)
        for ((name, value) in headers) {
            if (value.length <= 256 && name.lowercase() in requestHeaders) req.header(name, value)
        }
        val response = fetch(space, client, req.build())
        if (response.status != 304) return response
        response.body.close()
        // WebResourceResponse cannot represent 304. Repeat the same request without cache validators.
        for (name in cacheValidators) req.removeHeader(name)
        return fetch(space, client, req.build())
    }

    private fun fetch(space: Space, client: OkHttpClient, req: Request): MediaResponse {
        val call = space.start(client, req)
        var response: Response? = null
        try {
            val received = call.execute()
            response = received
            val status = received.code
            if (status !in 200..299 && status !in 400..599 && status != 304) throw IOException("invalid media status")
            if (received.header("Content-Length")?.toLongOrNull()?.let { it > ShellPolicy.MAX_MEDIA } == true ||
                received.body.contentLength() > ShellPolicy.MAX_MEDIA) throw MediaTooLarge()
            val sourceType = received.header("Content-Type")
            val type = ShellPolicy.mediaType(sourceType, status)
            val headers = mediaHeaders.toMutableMap()
            for (name in responseHeaders) received.header(name)?.let { headers[name] = it }
            if (type == "application/octet-stream") headers["Content-Disposition"] = "attachment"
            val stream = if (req.method == "HEAD" || status in setOf(204, 205, 304)) {
                received.close()
                space.done(call)
                ByteArrayInputStream(ByteArray(0))
            } else {
                BoundedMedia(received.body.byteStream(), space) {
                    received.close()
                    space.done(call)
                }
            }
            return MediaResponse(status, type, headers, stream, sourceType)
        } catch (e: Exception) {
            response?.close()
            space.done(call)
            throw e
        }
    }

    companion object {
        private val cacheValidators = setOf("if-none-match", "if-modified-since", "if-match", "if-unmodified-since")
        private val requestHeaders = cacheValidators + setOf("range", "if-range", "content-type")
        private val responseHeaders = setOf("Accept-Ranges", "Content-Range", "Content-Length", "ETag", "Last-Modified")
        val mediaHeaders = mapOf("Cache-Control" to "no-store", "Content-Security-Policy" to "sandbox; default-src 'none'",
            "X-Content-Type-Options" to "nosniff")
    }
}

internal class MediaTooLarge : IOException("media exceeds 512 MiB")

internal data class MediaResponse(
    val status: Int,
    val type: String,
    val headers: Map<String, String>,
    val body: InputStream,
    val sourceType: String?,
)

private class BoundedMedia(input: InputStream, private val space: ShellHttp.Space, private val done: () -> Unit) :
    FilterInputStream(input) {
    private var total = 0L
    private var closed = false

    override fun read(): Int = if (closed) -1 else checked({ it >= 0 }, { 1L }) { super.read() }

    override fun read(buffer: ByteArray, offset: Int, length: Int): Int =
        if (closed && length != 0) -1 else checked({ it >= 0 }, Int::toLong) { super.read(buffer, offset, length) }

    override fun skip(count: Long): Long = if (closed) 0 else checked({ true }, { it }) { super.skip(count) }

    private inline fun <T> checked(ready: (T) -> Boolean, count: (T) -> Long, read: () -> T): T {
        try {
            if (space.retired) throw IOException("space closed")
            val result = read()
            if (ready(result)) total += count(result)
            if (total > ShellPolicy.MAX_MEDIA) throw MediaTooLarge()
            if (!ready(result)) close()
            return result
        } catch (error: IOException) {
            close()
            throw error
        }
    }

    override fun close() {
        if (closed) return
        closed = true
        try {
            super.close()
        } finally {
            done()
        }
    }
}
