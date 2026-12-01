package app.bonfire.shell

import com.google.gson.JsonElement
import com.google.gson.JsonNull
import com.google.gson.GsonBuilder
import com.google.gson.Strictness
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.Call
import okhttp3.MediaType
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.RequestBody
import okio.BufferedSink
import okio.Pipe
import okio.buffer
import java.io.IOException
import java.util.UUID
import java.util.concurrent.TimeUnit

/** The pipe is bounded to one chunk. An uploadChunk reply is the producer's permission to send another. */
internal class ShellUploads(private val scope: CoroutineScope, private val http: ShellHttp) {
    private class Upload(size: Long, val space: ShellHttp.Space) {
        val framing = UploadFraming(size)
        val pipe = Pipe(ShellPolicy.MAX_CHUNK.toLong())
        val output = pipe.sink.buffer()
        val response = CompletableDeferred<Map<String, Any>>()
        var timer: Job? = null
        var worker: Job? = null
        var writing = false
        var ending = false
        private var call: Call? = null
        private var cancelled = false

        @Synchronized
        fun attachCall(value: Call) {
            if (cancelled) value.cancel() else call = value
        }

        @Synchronized
        fun cancelCall() {
            cancelled = true
            call?.cancel()
        }
    }

    private val active = mutableMapOf<String, Upload>()

    fun start(args: BridgeArgs): Map<String, String> {
        val space = http.current ?: throw BridgeFailure("no_space", "还没有连接 Firelink")
        if (active.size >= 4) throw BridgeFailure("busy", "上传太多，请等一会儿")
        val query = checkNotNull(ShellPolicy.uploadQuery(args.text("query", 4096))).toMutableMap()
        args.text("name", 1024, empty = true).takeIf { it.isNotEmpty() && "name" !in query }?.let {
            if (it.toByteArray().size > 1024) throw BridgeFailure("invalid", "文件名太长")
            query["name"] = it
        }
        val size = args.integer("size", max = ShellPolicy.MAX_UPLOAD)
        val type = args.text("type", 256, empty = true).let {
            if (it.isEmpty()) null else it.toMediaTypeOrNull() ?: throw BridgeFailure("invalid", "文件类型不正确")
        }
        val id = UUID.randomUUID().toString()
        val upload = Upload(size, space)
        active[id] = upload
        restartTimer(id, upload)
        upload.worker = scope.launch {
            try {
                upload.response.complete(withContext(Dispatchers.IO) { transfer(upload, query, size, type) })
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                upload.response.completeExceptionally(BridgeFailure("upload_failed", "Firelink 上传失败"))
            } finally {
                upload.pipe.cancel()
            }
        }
        return mapOf("upload" to id)
    }

    suspend fun chunk(id: String, bytes: ByteArray) {
        val upload = find(id)
        if (upload.writing || upload.ending) throw BridgeFailure("invalid", "上一块还没有处理")
        upload.framing.chunk(bytes.size)
        upload.writing = true
        try {
            withContext(Dispatchers.IO) { upload.output.write(bytes).flush() }
            restartTimer(id, upload)
        } catch (_: IOException) {
            abort(id)
            throw BridgeFailure("upload_failed", "上传已经结束")
        } finally {
            upload.writing = false
        }
    }

    suspend fun end(id: String): Map<String, Any> {
        val upload = find(id)
        if (upload.writing || upload.ending) throw BridgeFailure("invalid", "上传还没有完成")
        upload.framing.end()
        upload.ending = true
        restartTimer(id, upload)
        try {
            // The sink may already be cancelled if Firelink rejected the request early.
            withContext(Dispatchers.IO) { runCatching { upload.output.close() } }
            return upload.response.await()
        } finally {
            abort(id)
        }
    }

    fun abort(id: String) {
        val upload = active.remove(id) ?: return
        upload.framing.abort()
        upload.timer?.cancel()
        upload.response.completeExceptionally(BridgeFailure("aborted", "上传已取消"))
        upload.pipe.cancel()
        upload.worker?.cancel()
        upload.cancelCall()
    }

    fun abortAll() {
        active.keys.toList().forEach(::abort)
    }

    private fun find(id: String) = active[id] ?: throw BridgeFailure("aborted", "上传已经结束")

    private fun restartTimer(id: String, upload: Upload) {
        if (active[id] !== upload) return
        upload.timer?.cancel()
        upload.timer = scope.launch {
            delay(ShellPolicy.UPLOAD_IDLE_MS)
            abort(id)
        }
    }

    private fun transfer(upload: Upload, query: Map<String, String>, size: Long, type: MediaType?): Map<String, Any> {
        val url = (upload.space.account.url + "/v1/uploads").toHttpUrl().newBuilder().apply {
            query.forEach { (name, value) -> addQueryParameter(name, value) }
        }.build()
        val body = object : RequestBody() {
            override fun contentType() = type
            override fun contentLength() = size
            override fun isOneShot() = true
            override fun writeTo(sink: BufferedSink) {
                upload.pipe.source.use { sink.writeAll(it) }
            }
        }
        val request = http.request(upload.space, "/v1/uploads").url(url).post(body).build()
        val client = http.client(upload.space).newBuilder()
            .retryOnConnectionFailure(false)
            .readTimeout(ShellPolicy.UPLOAD_IDLE_MS, TimeUnit.MILLISECONDS)
            .writeTimeout(ShellPolicy.UPLOAD_IDLE_MS, TimeUnit.MILLISECONDS)
            .build()
        val call = upload.space.start(client, request)
        upload.attachCall(call)
        try {
            call.execute().use { response ->
                if (response.code !in 200..299 && response.code !in 400..599) throw IOException("invalid upload status")
                val source = response.body.source()
                if (source.request(ShellPolicy.MAX_UPLOAD_REPLY + 1L)) throw IOException("upload reply too large")
                val raw = source.readUtf8()
                val json = if (raw.isBlank()) JsonNull.INSTANCE else uploadJson.fromJson(raw, JsonElement::class.java) ?: JsonNull.INSTANCE
                return mapOf("status" to response.code, "body" to json)
            }
        } finally {
            upload.space.done(call)
        }
    }

    private companion object {
        val uploadJson = GsonBuilder().setStrictness(Strictness.STRICT).create()
    }
}
