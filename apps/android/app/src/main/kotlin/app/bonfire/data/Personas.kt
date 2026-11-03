package app.bonfire.data

import android.content.Context
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.net.Uri
import android.os.Build
import android.util.LruCache
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import app.bonfire.net.HubLink
import bonfire.v1.Persona
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import okhttp3.Call
import okhttp3.Callback
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.util.concurrent.ConcurrentHashMap
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlin.math.max

/** Why a persona image did not go or come. */
class PersonaError(message: String) : Exception(message)

/**
 * Persona images (docs/protocol.md §5.3): each hub's picture for a family
 * of models. Fetched once and kept on this phone by image id, which
 * changes with the picture; imported and deleted by owner devices.
 */
object Personas {
    private lateinit var dir: File
    private val locks = ConcurrentHashMap<String, Mutex>()
    /** Decoded pictures by image id. Avatars are small: a few hundred kilobytes in all. */
    private val bitmaps = LruCache<String, Bitmap>(64)
    /** When fetching an image id last failed: not asked again for a while. */
    private val failed = ConcurrentHashMap<String, Long>()

    /** How large a picture is decoded: the largest avatar, on the densest screen. */
    private const val SHOW_PX = 256
    /** How large an imported picture goes to the hub (docs/protocol.md §5.3). */
    private const val IMPORT_PX = 512
    private const val MAX_BYTES = 512 * 1024
    private const val RETRY_MS = 30_000L

    fun init(context: Context) {
        dir = File(context.cacheDir, "personas").apply { mkdirs() }
    }

    /** A picture already decoded, for a first frame without a blank. */
    fun cached(imageId: String): ImageBitmap? = bitmaps.get(imageId)?.asImageBitmap()

    /**
     * A persona's picture: from memory, from this phone, else from its hub
     * (link). null when it cannot be had now: the hub is out of reach, or
     * has no picture for the family any more.
     */
    suspend fun image(link: HubLink?, p: Persona): ImageBitmap? {
        if (p.image_id.isEmpty()) return null
        cached(p.image_id)?.let { return it }
        var f = File(dir, p.image_id)
        if (!f.exists()) {
            if (link == null) return null
            if (System.currentTimeMillis() - (failed[p.image_id] ?: 0) < RETRY_MS) return null
            f = locks.getOrPut(p.image_id) { Mutex() }.withLock {
                if (f.exists()) f else try { fetch(link, p) } catch (_: IOException) { null }
            } ?: run {
                failed[p.image_id] = System.currentTimeMillis()
                return null
            }
        }
        val bmp = withContext(Dispatchers.IO) { runCatching { decode(ImageDecoder.createSource(f), SHOW_PX) }.getOrNull() } ?: return null
        bitmaps.put(f.name, bmp)
        return bmp.asImageBitmap()
    }

    /** Fetches a family's picture; kept under the id the hub says it has, which is newer if the fleet has not caught up. */
    private suspend fun fetch(link: HubLink, p: Persona): File? = withContext(Dispatchers.IO) {
        val req = link.httpRequest("/v1/personas/${p.family}").build()
        link.http.newCall(req).await().use { resp ->
            if (!resp.isSuccessful) return@withContext null
            val id = resp.header("ETag")?.trim('"', ' ')?.takeIf { it.isNotEmpty() && '/' !in it && '.' !in it } ?: p.image_id
            val out = File(dir, id)
            val part = File(dir, "$id.part")
            resp.body.byteStream().use { i -> part.outputStream().use { o -> i.copyTo(o) } }
            if (!part.renameTo(out)) throw IOException("cannot keep $id")
            out
        }
    }

    /**
     * Imports a picked picture as a family's persona on a hub: upright, at
     * most 512 pixels on its longer side, without its metadata, as WebP
     * (keeps a cut-out's transparency). Returns what the hub keeps.
     */
    suspend fun upload(context: Context, link: HubLink, family: String, uri: Uri): Persona = withContext(Dispatchers.IO) {
        val bmp = runCatching { decode(ImageDecoder.createSource(context.contentResolver, uri), IMPORT_PX) }
            .getOrElse { throw PersonaError("读不了这张图") }
        val bytes = encode(bmp)
        val req = link.httpRequest("/v1/personas/$family").put(bytes.toRequestBody("image/webp".toMediaType())).build()
        val resp = try {
            link.http.newCall(req).await()
        } catch (e: IOException) {
            throw PersonaError("没连上 Firelink")
        }
        resp.use {
            check(it)
            val o = JSONObject(it.body.string())
            val p = Persona(
                family = o.optString("family", family), image_id = o.getString("image_id"), mime = o.optString("mime"),
                size = o.optLong("size"), updated_at_ms = o.optLong("updated_at_ms"),
            )
            // The phone has it already: no need to fetch it back.
            File(dir, p.image_id).writeBytes(bytes)
            p
        }
    }

    /** Deletes a family's persona on a hub; one already gone counts as deleted. */
    suspend fun delete(link: HubLink, family: String) = withContext(Dispatchers.IO) {
        val req = link.httpRequest("/v1/personas/$family").delete().build()
        val resp = try {
            link.http.newCall(req).await()
        } catch (e: IOException) {
            throw PersonaError("没连上 Firelink")
        }
        resp.use { if (it.code != 404) check(it) }
    }

    /** Forgets pictures no hub names any more. */
    fun prune(keep: Set<String>) {
        dir.listFiles()?.forEach { f ->
            val id = f.name.removeSuffix(".part")
            if (id !in keep) {
                f.delete()
                bitmaps.remove(id)
            }
        }
    }

    private fun decode(source: ImageDecoder.Source, px: Int): Bitmap =
        ImageDecoder.decodeBitmap(source) { d, info, _ ->
            d.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
            val w = info.size.width
            val h = info.size.height
            val longer = max(w, h)
            if (longer > px) d.setTargetSize(max(1, w * px / longer), max(1, h * px / longer))
        }

    /** WebP under the hub's limit: lower quality until it fits. */
    private fun encode(bmp: Bitmap): ByteArray {
        @Suppress("DEPRECATION")
        val format = if (Build.VERSION.SDK_INT >= 30) Bitmap.CompressFormat.WEBP_LOSSY else Bitmap.CompressFormat.WEBP
        for (q in listOf(90, 80, 65, 50)) {
            val out = ByteArrayOutputStream()
            bmp.compress(format, q, out)
            if (out.size() <= MAX_BYTES) return out.toByteArray()
        }
        throw PersonaError("图太大了，换一张小一点的")
    }

    private fun check(resp: Response) {
        if (resp.isSuccessful) return
        val said = runCatching { JSONObject(resp.body.string()).optString("error") }.getOrNull()
        throw PersonaError(
            when (resp.code) {
                401 -> "Firelink 不认这台设备了，请重新配对"
                403 -> "只有 owner 设备能换人设图"
                400 -> "家族名不对：小写字母或数字开头，最长 32 个字符"
                415 -> "只能用 PNG、JPEG、WebP 图片"
                413 -> "图太大了，最大 512 KB"
                409 -> "这个 Firelink 上的人设图满了，最多 64 个家族，先删除几个"
                else -> said?.takeIf { it.isNotBlank() } ?: "没传成（${resp.code}）"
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
}
