package app.bonfire.data

import android.content.Context
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.net.Uri
import android.provider.OpenableColumns
import android.util.LruCache
import android.webkit.MimeTypeMap
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import app.bonfire.net.HubError
import app.bonfire.net.HubLink
import bonfire.v1.Attachment
import bonfire.v1.Envelope
import bonfire.v1.FetchFile
import bonfire.v1.Image
import bonfire.v1.SessionRef
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import okhttp3.Call
import okhttp3.Callback
import okhttp3.MediaType
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.RequestBody
import okhttp3.Response
import okio.BufferedSink
import okio.source
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlin.math.max

/** Where a session's files come from: the hub, fetching from the session's machine the first time (docs/protocol.md §3.4). */
data class BlobSource(val link: HubLink, val session: String)

val Attachment.isImage get() = mime.startsWith("image/")

/** An image from the transcript. */
fun Image.toAttachment() = Attachment(blob_id = blob_id, mime = mime, size = size, width = width, height = height)

private val namedFile = Regex("""[A-Za-z0-9_\-./~\\:]+\.(?:png|jpe?g|gif|webp|heic|mp4|mov|m4v|webm|pdf)\b""", RegexOption.IGNORE_CASE)

/** The images, videos and PDFs an answer names by path, at most a few. */
fun namedFiles(text: String): List<String> {
    if ('.' !in text) return emptyList()
    val out = mutableListOf<String>()
    for (m in namedFile.findAll(text)) {
        val path = m.value.trim(':', '.')
        // Web addresses are not files on the computer.
        if ("//" in path || text.substring(0, m.range.first).endsWith("//")) continue
        if (path !in out) out += path
        if (out.size == 5) break
    }
    return out
}

/** Why a file did not go or come. */
class FileError(message: String) : Exception(message)

/** A file picked to send: uploads as soon as it is picked, so that sending takes no longer than a message (docs/features.md §4.2). */
@Stable
class OutgoingFile(val file: File, val name: String, val mime: String, val thumb: ImageBitmap?) {
    val id: String = UUID.randomUUID().toString()
    val size: Long = file.length()
    var progress by mutableFloatStateOf(0f)
    var sent by mutableStateOf<Attachment?>(null)
    var error by mutableStateOf<String?>(null)
    var job: Job? = null
}

/**
 * Files between the phone and agents (docs/features.md §4): uploads, and a
 * cache of what was fetched. Files never change under their id, so the
 * cache is kept by id.
 */
object Files {
    private lateinit var dir: File
    private lateinit var outgoing: File
    private val locks = ConcurrentHashMap<String, Mutex>()
    /** Files answers name, by session and path, once fetched. */
    private val named = ConcurrentHashMap<String, Attachment>()
    private val thumbs = object : LruCache<String, Bitmap>((Runtime.getRuntime().maxMemory() / 16).toInt()) {
        override fun sizeOf(key: String, value: Bitmap) = value.allocationByteCount
    }

    fun init(context: Context) {
        dir = File(context.cacheDir, "blobs").apply { mkdirs() }
        outgoing = File(context.cacheDir, "outgoing").apply { mkdirs() }
    }

    /** Where photos taken for a message go, shared with the camera app. */
    fun cameraFile(context: Context): File =
        File(File(context.cacheDir, "camera").apply { mkdirs() }, "photo-${stamp()}.jpg")

    fun stamp(): String = SimpleDateFormat("yyyyMMdd-HHmmss", Locale.US).format(Date())

    /** The largest file of a type the hub takes (docs/features.md §4.3). */
    fun limit(mime: String): Long = when {
        mime.startsWith("image/") -> 20L shl 20
        mime.startsWith("video/") -> 500L shl 20
        else -> 100L shl 20
    }

    fun ext(mime: String): String = MimeTypeMap.getSingleton().getExtensionFromMimeType(mime)?.let { ".$it" }.orEmpty()

    fun mimeOf(path: String): String =
        MimeTypeMap.getSingleton().getMimeTypeFromExtension(path.substringAfterLast('.', "").lowercase()).orEmpty()

    /** A named file already fetched. */
    fun named(session: String, path: String): Attachment? = named["$session|$path"]

    /** The file on this phone, fetched once. Named as sent, so that other apps know what it is. */
    suspend fun file(src: BlobSource, a: Attachment): File = withContext(Dispatchers.IO) {
        val out = File(File(dir, a.blob_id), a.name.ifBlank { "file" + ext(a.mime) })
        if (out.exists()) return@withContext out
        locks.getOrPut(a.blob_id) { Mutex() }.withLock {
            if (out.exists()) return@withLock out
            val req = src.link.httpRequest("/v1/blobs/${a.blob_id}", mapOf("session" to src.session)).build()
            src.link.http.newCall(req).await().use { resp ->
                check(resp)
                out.parentFile?.mkdirs()
                val part = File(out.path + ".part")
                resp.body.byteStream().use { i -> part.outputStream().use { o -> i.copyTo(o) } }
                if (!part.renameTo(out)) throw IOException("cannot keep ${out.name}")
            }
            out
        }
    }

    /** A file an answer names, fetched from the session's machine to look at (docs/features.md §4.4); asked once per run of the app. */
    suspend fun fetch(src: BlobSource, path: String): Attachment {
        val key = "${src.session}|$path"
        named[key]?.let { return it }
        return locks.getOrPut(key) { Mutex() }.withLock {
            named[key] ?: ask(src, path).also { named[key] = it }
        }
    }

    private suspend fun ask(src: BlobSource, path: String): Attachment {
        val p = src.session.split("/", limit = 3)
        val ref = SessionRef(machine_id = p[0], env_id = p.getOrElse(1) { "" }, session_id = p.getOrElse(2) { "" })
        val r = try {
            src.link.call(Envelope(fetch_file = FetchFile(session = ref, path = path)))
        } catch (e: HubError) {
            throw FileError(
                when (e.code) {
                    "forbidden" -> "只能看对话里提到的图片、视频、PDF"
                    "not_found" -> "电脑上没有这个文件"
                    "env_offline" -> "那台电脑离线了"
                    else -> e.message ?: e.code
                },
            )
        }
        return r.attachment ?: throw FileError("没取到")
    }

    /** A small image to show, at most px pixels on its longer side. */
    suspend fun thumbnail(src: BlobSource, a: Attachment, px: Int): ImageBitmap {
        val key = "${a.blob_id}@$px"
        thumbs.get(key)?.let { return it.asImageBitmap() }
        val f = file(src, a)
        val bmp = withContext(Dispatchers.IO) { decode(f, px) }
        thumbs.put(key, bmp)
        return bmp.asImageBitmap()
    }

    /** Decodes an image file to at most px pixels on its longer side, upright. */
    fun decode(f: File, px: Int): Bitmap = decode(ImageDecoder.createSource(f), px)

    private fun decode(source: ImageDecoder.Source, px: Int): Bitmap =
        ImageDecoder.decodeBitmap(source) { d, info, _ ->
            d.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
            val w = info.size.width
            val h = info.size.height
            val longer = max(w, h)
            if (longer > px) d.setTargetSize(w * px / longer, h * px / longer)
        }

    /** Sends a file to the hub for a session; the hub puts it on the session's machine before it answers. */
    suspend fun upload(link: HubLink, session: String, f: OutgoingFile, progress: (Float) -> Unit): Attachment =
        upload(link, "session" to session, f, progress)

    /**
     * Sends a file for the first message of a session not started yet, to
     * its machine and environment, "<machine>/<env>" (docs/protocol.md §3.4).
     */
    suspend fun uploadForNew(link: HubLink, env: String, f: OutgoingFile, progress: (Float) -> Unit): Attachment =
        upload(link, "env" to env, f, progress)

    private suspend fun upload(link: HubLink, to: Pair<String, String>, f: OutgoingFile, progress: (Float) -> Unit): Attachment {
        if (f.size > limit(f.mime)) throw FileError("文件太大了")
        return withContext(Dispatchers.IO) {
            val body = object : RequestBody() {
                override fun contentType(): MediaType? = f.mime.toMediaTypeOrNull()
                override fun contentLength() = f.file.length()
                override fun writeTo(sink: BufferedSink) {
                    val total = contentLength().coerceAtLeast(1)
                    var sent = 0L
                    f.file.source().use { src ->
                        while (true) {
                            val n = src.read(sink.buffer, 64 * 1024L)
                            if (n == -1L) break
                            sink.emit()
                            sent += n
                            progress(sent.toFloat() / total)
                        }
                    }
                }
            }
            val req = link.httpRequest("/v1/uploads", mapOf(to, "name" to f.name)).post(body).build()
            // The hub answers once the file is on the machine.
            val client = link.http.newBuilder().readTimeout(10, TimeUnit.MINUTES).writeTimeout(10, TimeUnit.MINUTES).build()
            client.newCall(req).await().use { resp ->
                check(resp)
                val o = JSONObject(resp.body.string())
                Attachment(blob_id = o.getString("blob_id"), name = o.getString("name"), mime = o.getString("mime"), size = o.getLong("size"))
            }
        }
    }

    private fun check(resp: Response) {
        if (resp.isSuccessful) return
        val said = runCatching { JSONObject(resp.body.string()).optString("error") }.getOrNull()
        throw FileError(
            when (resp.code) {
                413 -> "文件太大了"
                503 -> "那台电脑离线了"
                507 -> "Firelink 上没地方放了"
                404 -> if (said == "no such session") "会话不在了" else "文件已经不在了"
                else -> said?.takeIf { it.isNotBlank() } ?: "传不上去（${resp.code}）"
            },
        )
    }

    private suspend fun Call.await(): Response = suspendCancellableCoroutine { c ->
        c.invokeOnCancellation { cancel() }
        enqueue(object : Callback {
            override fun onResponse(call: Call, response: Response) = c.resume(response)
            override fun onFailure(call: Call, e: IOException) = c.resumeWithException(e)
        })
    }

    /** What a picked item is called, if it says. */
    fun nameOf(context: Context, uri: Uri): String? =
        context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
            if (c.moveToFirst()) c.getString(0) else null
        }

    /**
     * A copy of a picked image to send: at most 2048 pixels on its longer
     * side, upright, without its metadata (where it was taken). PNG stays
     * PNG (screenshots keep sharp text); anything else becomes JPEG, which
     * every agent reads.
     */
    fun prepareImage(context: Context, uri: Uri, name: String): OutgoingFile {
        val png = context.contentResolver.getType(uri) == "image/png"
        val bmp = decode(ImageDecoder.createSource(context.contentResolver, uri), 2048)
        val final = name.substringBeforeLast('.') + if (png) ".png" else ".jpg"
        val out = File(File(outgoing, UUID.randomUUID().toString()).apply { mkdirs() }, final)
        out.outputStream().use { bmp.compress(if (png) Bitmap.CompressFormat.PNG else Bitmap.CompressFormat.JPEG, 85, it) }
        val thumb = Bitmap.createScaledBitmap(bmp, max(1, bmp.width * 200 / max(bmp.width, bmp.height)), max(1, bmp.height * 200 / max(bmp.width, bmp.height)), true)
        return OutgoingFile(out, final, if (png) "image/png" else "image/jpeg", thumb.asImageBitmap())
    }

    /** A copy of any other picked file, so that it outlives the picker's grant. */
    fun copyToTemp(context: Context, uri: Uri, name: String, mime: String): OutgoingFile {
        val out = File(File(outgoing, UUID.randomUUID().toString()).apply { mkdirs() }, name)
        context.contentResolver.openInputStream(uri)?.use { i -> out.outputStream().use { o -> i.copyTo(o) } }
            ?: throw FileError("读不了 $name")
        return OutgoingFile(out, name, mime, null)
    }
}
