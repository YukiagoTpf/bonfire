package app.bonfire.shell

import app.bonfire.data.HubAccount
import com.google.gson.JsonParser
import com.sun.net.httpserver.HttpServer
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import okhttp3.OkHttpClient
import org.junit.Assert.*
import org.junit.Test
import java.net.InetAddress
import java.net.InetSocketAddress
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

class ShellHttpTest {
    @Test fun mediaPassesRangeAndRetries304WithoutValidators() = withServer { server, http ->
        val path = "/v1/blobs/" + "a".repeat(32)
        val requests = LinkedBlockingQueue<Triple<String?, String?, String?>>()
        server.createContext(path) { exchange ->
            exchange.use {
                val headers = exchange.requestHeaders
                val validator = headers.getFirst("If-None-Match")
                requests.add(Triple(headers.getFirst("Authorization"), headers.getFirst("Range"), validator))
                if (validator != null) {
                    exchange.sendResponseHeaders(304, -1)
                } else {
                    exchange.responseHeaders.set("Content-Type", "image/svg+xml")
                    exchange.responseHeaders.set("Content-Range", "bytes 0-2/9")
                    exchange.sendResponseHeaders(206, 3)
                    exchange.responseBody.write("svg".toByteArray())
                }
            }
        }
        val response = http.media(checkNotNull(http.current), path, "GET", mapOf("Range" to "bytes=0-2", "If-None-Match" to "etag"))
        assertEquals(206, response.status)
        assertEquals("application/octet-stream", response.type)
        assertEquals("attachment", response.headers["Content-Disposition"])
        assertEquals("bytes 0-2/9", response.headers["Content-Range"])
        assertEquals("nosniff", response.headers["X-Content-Type-Options"])
        assertEquals("svg", response.body.use { it.readBytes().decodeToString() })
        assertEquals(Triple("Bonfire test-token", "bytes=0-2", "etag"), requests.poll(1, TimeUnit.SECONDS))
        assertEquals(Triple("Bonfire test-token", "bytes=0-2", null), requests.poll(1, TimeUnit.SECONDS))
    }

    @Test fun htmlContentTypeIsAvailableToOpenFileWhileMediaStaysAnAttachment() = withServer { server, http ->
        val path = "/v1/blobs/" + "b".repeat(32)
        server.createContext(path) { exchange ->
            exchange.use {
                exchange.responseHeaders.set("Content-Type", "text/html; charset=UTF-8")
                exchange.sendResponseHeaders(200, 3)
                exchange.responseBody.write("doc".toByteArray())
            }
        }
        val response = http.media(checkNotNull(http.current), path, "GET", emptyMap())
        assertEquals("application/octet-stream", response.type)
        assertEquals("attachment", response.headers["Content-Disposition"])
        assertTrue(isHtml(response.sourceType, "attachment"))
        assertEquals("doc", response.body.use { it.readBytes().decodeToString() })
    }

    @Test fun uploadStreamsBodyAndSpaceSwitchAbortsOtherTransfers() = withServer { server, http ->
        val requests = LinkedBlockingQueue<Pair<String?, String>>()
        server.createContext("/v1/uploads") { exchange ->
            exchange.use {
                val bytes = exchange.requestBody.readBytes()
                requests.add(exchange.requestURI.query to bytes.decodeToString())
                val json = """{"blob_id":"file"}""".toByteArray()
                exchange.sendResponseHeaders(201, json.size.toLong())
                exchange.responseBody.write(json)
            }
        }
        runBlocking {
            val uploads = ShellUploads(this, http)
            val args = BridgeArgs(JsonParser.parseString("""{"query":"env=m/e","size":4,"type":"text/plain","name":"memo.txt"}""").asJsonObject)
            try {
                withTimeout(5_000) {
                    val id = uploads.start(args).getValue("upload")
                    uploads.chunk(id, "bo".toByteArray())
                    uploads.chunk(id, "nf".toByteArray())
                    val result = uploads.end(id)
                    assertEquals(201, result["status"])
                    assertEquals("""{"blob_id":"file"}""", result["body"].toString())
                    assertEquals("env=m/e&name=memo.txt" to "bonf", requests.poll(1, TimeUnit.SECONDS))
                    val waiting = uploads.start(args).getValue("upload")
                    uploads.abortAll()
                    http.activate(null)
                    try {
                        uploads.chunk(waiting, "bo".toByteArray())
                        fail("retired upload accepted a chunk")
                    } catch (e: BridgeFailure) {
                        assertEquals("aborted", e.code)
                    }
                }
            } finally {
                uploads.abortAll()
            }
        }
    }

    private fun withServer(block: (HttpServer, ShellHttp) -> Unit) {
        val server = HttpServer.create(InetSocketAddress(InetAddress.getLoopbackAddress(), 0), 0)
        val client = OkHttpClient()
        val http = ShellHttp { client }
        http.activate(HubAccount("http://127.0.0.1:${server.address.port}", "hub", "Hub", "device", "owner", "test-token"))
        server.start()
        try {
            block(server, http)
        } finally {
            http.activate(null)
            server.stop(0)
            client.connectionPool.evictAll()
            client.dispatcher.executorService.shutdownNow()
        }
    }
}
