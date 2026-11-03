package app.bonfire.data

import android.content.Context
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.util.LruCache
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import app.bonfire.net.HubLink
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import okhttp3.Call
import okhttp3.Callback
import okhttp3.Response
import java.io.File
import java.io.IOException
import java.util.concurrent.ConcurrentHashMap
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlin.math.max

/**
 * Repository pictures (docs/protocol.md §5.4): a project's face, found by
 * the session's daemon and fetched like a transcript's image from the hub
 * that shows the session. What a blob id holds never changes: kept on this
 * phone by id, and decoded in memory.
 */
object RepoFaces {
    private lateinit var dir: File
    private val locks = ConcurrentHashMap<String, Mutex>()
    /** Decoded pictures by blob id, by their bytes: projects of one owner share theirs. */
    private val bitmaps = object : LruCache<String, Bitmap>((Runtime.getRuntime().maxMemory() / 32).toInt()) {
        override fun sizeOf(key: String, value: Bitmap) = value.allocationByteCount
    }
    /** When fetching a blob id last failed: not asked again for a while. */
    private val failed = ConcurrentHashMap<String, Long>()

    /** How large a picture is decoded: the largest project tile, on the densest screen. */
    private const val SHOW_PX = 256
    /** How long a failed picture is not asked for again. */
    const val RETRY_MS = 30_000L

    fun init(context: Context) {
        dir = File(context.cacheDir, "repo-faces").apply { mkdirs() }
    }

    /** A blob id fit to be a file's name: the hub's are hex. */
    private fun valid(id: String) = id.isNotEmpty() && id.length <= 64 && id.all { it.isLetterOrDigit() }

    /** A picture already decoded, for a first frame without the folder tile. */
    fun cached(id: String): ImageBitmap? = if (valid(id)) bitmaps.get(id)?.asImageBitmap() else null

    /**
     * A repository's picture: from memory, from this phone, else from the
     * hub (link) that shows session ("machine/env/session"). null when it
     * cannot be had now: no link, the hub or the machine is out of reach,
     * or it failed a moment ago.
     */
    suspend fun image(link: HubLink?, session: String, id: String): ImageBitmap? {
        if (!valid(id)) return null
        cached(id)?.let { return it }
        val f = File(dir, id)
        if (!f.exists()) {
            if (link == null || recentlyFailed(id)) return null
            // One fetch at a time per picture: the rail, the list and the page may all want it.
            val got = locks.getOrPut(id) { Mutex() }.withLock {
                if (f.exists()) return@withLock true
                if (recentlyFailed(id)) return@withLock false
                val ok = try {
                    fetch(link, session, id, f)
                } catch (_: IOException) {
                    false
                }
                if (!ok) failed[id] = System.currentTimeMillis()
                ok
            }
            if (!got) return null
        }
        val bmp = withContext(Dispatchers.IO) { runCatching { decode(f) }.getOrNull() } ?: run {
            // Not a picture after all: fetched again later rather than kept.
            f.delete()
            failed[id] = System.currentTimeMillis()
            return null
        }
        bitmaps.put(id, bmp)
        return bmp.asImageBitmap()
    }

    private fun recentlyFailed(id: String) = System.currentTimeMillis() - (failed[id] ?: 0) < RETRY_MS

    private suspend fun fetch(link: HubLink, session: String, id: String, out: File): Boolean = withContext(Dispatchers.IO) {
        val req = link.httpRequest("/v1/blobs/$id", mapOf("session" to session)).build()
        link.http.newCall(req).await().use { resp ->
            if (!resp.isSuccessful) return@withContext false
            val part = File(dir, "$id.part")
            resp.body.byteStream().use { i -> part.outputStream().use { o -> i.copyTo(o) } }
            if (!part.renameTo(out)) throw IOException("cannot keep $id")
            true
        }
    }

    /** Forgets pictures no session names any more. */
    fun prune(keep: Set<String>) {
        dir.listFiles()?.forEach { f ->
            val id = f.name.removeSuffix(".part")
            if (id !in keep) {
                f.delete()
                bitmaps.remove(id)
            }
        }
    }

    private fun decode(f: File): Bitmap =
        ImageDecoder.decodeBitmap(ImageDecoder.createSource(f)) { d, info, _ ->
            d.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
            val w = info.size.width
            val h = info.size.height
            val longer = max(w, h)
            if (longer > SHOW_PX) d.setTargetSize(max(1, w * SHOW_PX / longer), max(1, h * SHOW_PX / longer))
        }

    private suspend fun Call.await(): Response = suspendCancellableCoroutine { c ->
        c.invokeOnCancellation { cancel() }
        enqueue(object : Callback {
            override fun onResponse(call: Call, response: Response) = c.resume(response)
            override fun onFailure(call: Call, e: IOException) = c.resumeWithException(e)
        })
    }
}
