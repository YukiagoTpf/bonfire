package app.bonfire.net

import app.bonfire.data.RelayRoute
import app.bonfire.data.SPACES_CAP
import app.bonfire.data.SpaceTransport
import bonfire.v1.ClientHello
import bonfire.v1.Envelope
import bonfire.v1.Welcome
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import okhttp3.OkHttpClient
import okhttp3.Request
import okio.ByteString
import okio.ByteString.Companion.toByteString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import java.io.BufferedInputStream
import java.io.EOFException
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.nio.file.Files
import java.nio.file.Path
import java.security.KeyStore
import java.security.MessageDigest
import java.security.cert.X509Certificate
import java.util.Base64
import java.util.concurrent.TimeUnit
import javax.net.ssl.KeyManagerFactory
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLException
import javax.net.ssl.SSLServerSocket
import javax.net.ssl.SSLSocket

class RelayClientTest {
    private data class TlsIdentity(
        val context: SSLContext,
        val pin: String,
    )

    private fun generateSelfSignedIdentity(commonName: String): TlsIdentity {
        val dir = Files.createTempDirectory("bonfire-relay-test")
        val keystorePath = dir.resolve("id.p12")
        val password = "changeit".toCharArray()
        val keytool = Path.of(System.getProperty("java.home"), "bin", "keytool").toString()
        val proc = ProcessBuilder(
            keytool, "-genkeypair",
            "-alias", "hub",
            "-keyalg", "EC",
            "-groupname", "secp256r1",
            "-sigalg", "SHA256withECDSA",
            "-dname", "CN=$commonName",
            "-ext", "SAN=DNS:localhost,IP:127.0.0.1",
            "-validity", "2",
            "-storetype", "PKCS12",
            "-keystore", keystorePath.toString(),
            "-storepass", String(password),
            "-keypass", String(password),
        ).redirectErrorStream(true).start()
        val output = proc.inputStream.bufferedReader().readText()
        check(proc.waitFor() == 0) { "keytool failed: $output" }

        val ks = KeyStore.getInstance("PKCS12").apply {
            Files.newInputStream(keystorePath).use { load(it, password) }
        }
        val cert = ks.getCertificate("hub") as X509Certificate
        val kmf = KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm()).apply {
            init(ks, password)
        }
        val ssl = SSLContext.getInstance("TLS").apply { init(kmf.keyManagers, null, null) }
        Files.deleteIfExists(keystorePath)
        Files.deleteIfExists(dir)
        return TlsIdentity(ssl, CertPin.of(cert.encoded))
    }

    private fun readHttpHeaders(input: InputStream): Pair<String, Map<String, String>> {
        val lines = mutableListOf<String>()
        val buf = StringBuilder()
        while (true) {
            val b = input.read()
            if (b < 0) throw EOFException("unexpected EOF reading HTTP headers")
            if (b == '\n'.code) {
                val line = buf.toString().trimEnd('\r')
                buf.clear()
                if (line.isEmpty()) break
                lines += line
            } else {
                buf.append(b.toChar())
            }
        }
        check(lines.isNotEmpty()) { "empty HTTP request" }
        val headers = linkedMapOf<String, String>()
        for (h in lines.drop(1)) {
            val idx = h.indexOf(':')
            if (idx > 0) {
                headers[h.substring(0, idx).trim().lowercase()] = h.substring(idx + 1).trim()
            }
        }
        return lines.first() to headers
    }

    private inner class TlsConnectProxy(
        identity: TlsIdentity,
        private val targetBackendPort: Int,
        private val requireChallengeFirst: Boolean = false,
    ) : AutoCloseable {
        val server = (identity.context.serverSocketFactory.createServerSocket(0, 16, InetAddress.getByName("127.0.0.1")) as SSLServerSocket).apply {
            enabledProtocols = supportedProtocols.filter { it.startsWith("TLSv1.") }.toTypedArray()
        }
        val port: Int get() = server.localPort
        val seenConnectTargets = mutableListOf<String>()
        val seenConnectHeaders = mutableListOf<Map<String, String>>()
        @Volatile var stopped = false

        private val thread = Thread {
            while (!stopped) {
                val client = try {
                    server.accept() as SSLSocket
                } catch (_: Exception) {
                    break
                }
                Thread { handleClient(client) }.apply { isDaemon = true }.start()
            }
        }.apply { isDaemon = true }

        fun start(): TlsConnectProxy {
            thread.start()
            return this
        }

        private fun handleClient(client: SSLSocket) {
            client.use { outer ->
                try {
                    outer.startHandshake()
                } catch (_: Exception) {
                    return
                }
                val input = BufferedInputStream(outer.inputStream)
                val output = outer.outputStream
                var challenged = false
                while (!stopped) {
                    val (requestLine, headers) = try {
                        readHttpHeaders(input)
                    } catch (_: Exception) {
                        return
                    }
                    val parts = requestLine.split(' ')
                    if (parts.size < 2 || parts[0] != "CONNECT") {
                        output.write("HTTP/1.1 405 Method Not Allowed\r\nContent-Length: 0\r\n\r\n".toByteArray())
                        output.flush()
                        return
                    }
                    synchronized(this) {
                        seenConnectTargets += parts[1]
                        seenConnectHeaders += headers
                    }
                    if (requireChallengeFirst && !challenged) {
                        challenged = true
                        output.write(
                            ("HTTP/1.1 407 Proxy Authentication Required\r\n" +
                                "Proxy-Authenticate: Basic realm=\"bonfire-relay\"\r\n" +
                                "Content-Length: 0\r\n\r\n").toByteArray(),
                        )
                        output.flush()
                        continue
                    }
                    output.write("HTTP/1.1 200 Connection Established\r\n\r\n".toByteArray())
                    output.flush()
                    Socket("127.0.0.1", targetBackendPort).use { backend ->
                        val t1 = Thread {
                            relayStream(input, backend.getOutputStream())
                            runCatching { backend.close() }
                        }.apply { isDaemon = true }
                        val t2 = Thread {
                            relayStream(backend.getInputStream(), output)
                            runCatching { outer.close() }
                        }.apply { isDaemon = true }
                        t1.start()
                        t2.start()
                        t1.join(5_000)
                        t2.join(5_000)
                    }
                    return
                }
            }
        }

        private fun relayStream(src: InputStream, dst: OutputStream) {
            val buf = ByteArray(8192)
            try {
                while (true) {
                    val n = src.read(buf)
                    if (n < 0) break
                    dst.write(buf, 0, n)
                    dst.flush()
                }
            } catch (_: Exception) {
            }
        }

        override fun close() {
            stopped = true
            runCatching { server.close() }
        }
    }

    @Test
    fun connectUsesTlsToProxyWithPreemptiveBasicAuthTargetAuthorityAndNoProxyTokenLeakInsideTunnel() {
        val proxyIdentity = generateSelfSignedIdentity("personal.example.com")
        val targetIdentity = generateSelfSignedIdentity("work.internal")

        val innerHeadersDeferred = CompletableDeferred<Map<String, String>>()
        val innerRequestDeferred = CompletableDeferred<String>()

        val innerServer = (targetIdentity.context.serverSocketFactory.createServerSocket(
            0,
            8,
            InetAddress.getByName("127.0.0.1"),
        ) as SSLServerSocket).apply {
            enabledProtocols = supportedProtocols.filter { it.startsWith("TLSv1.") }.toTypedArray()
        }
        Thread {
            try {
                (innerServer.accept() as SSLSocket).use { s ->
                    s.startHandshake()
                    val (line, headers) = readHttpHeaders(BufferedInputStream(s.inputStream))
                    innerRequestDeferred.complete(line)
                    innerHeadersDeferred.complete(headers)
                    s.outputStream.write("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok".toByteArray())
                    s.outputStream.flush()
                }
            } catch (t: Throwable) {
                innerRequestDeferred.completeExceptionally(t)
            }
        }.apply { isDaemon = true }.start()

        try {
            TlsConnectProxy(proxyIdentity, innerServer.localPort).start().use { proxy ->
                val directForTarget = CertPin.client(
                    OkHttpClient.Builder().connectTimeout(5, TimeUnit.SECONDS).build(),
                    targetIdentity.pin,
                )
                val route = RelayRoute(
                    viaHubId = "personal",
                    viaHubName = "个人",
                    proxyHost = "127.0.0.1",
                    proxyPort = proxy.port,
                    proxyPin = proxyIdentity.pin,
                    proxyDeviceId = "dev-personal",
                    proxyToken = "proxy-secret-tok-xyz",
                )
                val relayClient = RelayClient.build(directForTarget, OkHttpClient().hostnameVerifier, route)
                val req = Request.Builder()
                    .url("https://work.internal:${innerServer.localPort}/v1/app/latest?platform=android")
                    .header("Authorization", "Bonfire target-secret-tok-123")
                    .build()

                relayClient.newCall(req).execute().use { resp ->
                    assertEquals(200, resp.code)
                    assertEquals("ok", resp.body.string())
                }

                // Proxy received exact target host:port and preemptive Basic credentials of P.
                assertEquals(listOf("work.internal:${innerServer.localPort}"), proxy.seenConnectTargets)
                val expectedAuth = "Basic " + Base64.getEncoder().encodeToString("dev-personal:proxy-secret-tok-xyz".toByteArray())
                assertEquals(expectedAuth, proxy.seenConnectHeaders.single()["proxy-authorization"])

                // Inner TLS request saw target credentials only; proxy credentials never leaked inside tunnel.
                val innerLine = runBlocking { withTimeout(5_000) { innerRequestDeferred.await() } }
                val innerHeaders = runBlocking { withTimeout(5_000) { innerHeadersDeferred.await() } }
                assertTrue(innerLine.startsWith("GET /v1/app/latest?platform=android HTTP/1.1"))
                assertEquals("Bonfire target-secret-tok-123", innerHeaders["authorization"])
                assertNull(innerHeaders["proxy-authorization"])
                for ((k, v) in innerHeaders) {
                    assertFalse("leaked proxy token in header $k", v.contains("proxy-secret-tok-xyz"))
                    assertFalse("leaked proxy device in header $k", v.contains("dev-personal"))
                }
            }
        } finally {
            runCatching { innerServer.close() }
        }
    }

    @Test
    fun wrongProxyPinRejectsOuterTlsBeforeConnectOrCredentialsLeaveClient() {
        val proxyIdentity = generateSelfSignedIdentity("personal.example.com")
        val targetIdentity = generateSelfSignedIdentity("work.internal")
        val unusedBackend = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1"))
        try {
            TlsConnectProxy(proxyIdentity, unusedBackend.localPort).start().use { proxy ->
                val base = CertPin.client(OkHttpClient(), targetIdentity.pin)
                val route = RelayRoute(
                    viaHubId = "personal",
                    viaHubName = "个人",
                    proxyHost = "127.0.0.1",
                    proxyPort = proxy.port,
                    proxyPin = "sha256:" + "00".repeat(32),
                    proxyDeviceId = "dev-personal",
                    proxyToken = "proxy-secret-tok-xyz",
                )
                val relayClient = RelayClient.build(base, OkHttpClient().hostnameVerifier, route)
                val req = Request.Builder().url("https://work.internal:8443/v1/client").build()
                try {
                    relayClient.newCall(req).execute().use {}
                    fail("expected outer TLS pin mismatch")
                } catch (_: SSLException) {
                    // Expected: outer TLS pin rejected before sending CONNECT.
                }
                assertTrue(proxy.seenConnectTargets.isEmpty())

                // Without a pin, system trust also rejects an untrusted self-signed proxy cert.
                val unpinnedRoute = route.copy(proxyPin = null)
                val unpinnedClient = RelayClient.build(base, OkHttpClient().hostnameVerifier, unpinnedRoute)
                try {
                    unpinnedClient.newCall(req).execute().use {}
                    fail("expected system trust to reject untrusted self-signed proxy")
                } catch (_: SSLException) {
                    // Expected.
                }
                assertTrue(proxy.seenConnectTargets.isEmpty())
            }
        } finally {
            runCatching { unusedBackend.close() }
        }
    }

    @Test
    fun rejectedProxyCredentialsFailClosedAfterOneConnectInsteadOfLooping() {
        val proxyIdentity = generateSelfSignedIdentity("personal.example.com")
        val targetIdentity = generateSelfSignedIdentity("work.internal")
        val unusedBackend = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1"))
        try {
            TlsConnectProxy(proxyIdentity, unusedBackend.localPort, requireChallengeFirst = true).start().use { proxy ->
                val base = CertPin.client(OkHttpClient(), targetIdentity.pin)
                val route = RelayRoute(
                    viaHubId = "personal",
                    viaHubName = "个人",
                    proxyHost = "127.0.0.1",
                    proxyPort = proxy.port,
                    proxyPin = proxyIdentity.pin,
                    proxyDeviceId = "dev-personal",
                    proxyToken = "wrong-token",
                )
                val relayClient = RelayClient.build(base, OkHttpClient().hostnameVerifier, route)
                val req = Request.Builder().url("https://work.internal:8443/v1/client").build()
                try {
                    relayClient.newCall(req).execute().use {}
                    fail("expected 407 failure when proxy rejects preemptive credentials")
                } catch (_: IOException) {
                    // Expected: authenticator returns null once Proxy-Authorization was already tried.
                }
                assertEquals(1, proxy.seenConnectTargets.size)
            }
        } finally {
            runCatching { unusedBackend.close() }
        }
    }

    @Test
    fun hubLinkTriesDirectFirstThenFallsBackToRelayAndAdvertisesSpacesCap() = runBlocking {
        val proxyIdentity = generateSelfSignedIdentity("personal.example.com")
        val targetIdentity = generateSelfSignedIdentity("127.0.0.1")

        // Allocate an unused port so direct connect fails immediately before Welcome.
        val deadDirectPort = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }

        val clientHelloDeferred = CompletableDeferred<ClientHello>()
        val wsSteps = java.util.Collections.synchronizedList(mutableListOf<String>())
        val targetWsServer = (targetIdentity.context.serverSocketFactory.createServerSocket(
            0,
            8,
            InetAddress.getByName("127.0.0.1"),
        ) as SSLServerSocket).apply {
            enabledProtocols = supportedProtocols.filter { it.startsWith("TLSv1.") }.toTypedArray()
        }
        Thread {
            try {
                wsSteps += "accepting"
                (targetWsServer.accept() as SSLSocket).use { ws ->
                    wsSteps += "accepted"
                    ws.startHandshake()
                    wsSteps += "handshook"
                    val input = BufferedInputStream(ws.inputStream)
                    val output = ws.outputStream
                    val (_, headers) = readHttpHeaders(input)
                    wsSteps += "headers=${headers.keys}"
                    assertEquals("Bonfire target-token", headers["authorization"])
                    assertNull(headers["proxy-authorization"])
                    val key = headers["sec-websocket-key"]!!
                    val accept = Base64.getEncoder().encodeToString(
                        MessageDigest.getInstance("SHA-1")
                            .digest((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").toByteArray()),
                    )
                    output.write(
                        ("HTTP/1.1 101 Switching Protocols\r\n" +
                            "Upgrade: websocket\r\n" +
                            "Connection: Upgrade\r\n" +
                            "Sec-WebSocket-Accept: $accept\r\n\r\n").toByteArray(),
                    )
                    output.flush()
                    wsSteps += "sent101"

                    // Read ClientHello WS frame and reply with Welcome.
                    val frameBytes = readMaskedWsBinaryFrame(input)
                    wsSteps += "gotFrame(${frameBytes.size})"
                    val env = Envelope.ADAPTER.decode(frameBytes)
                    val hello = env.client_hello!!
                    clientHelloDeferred.complete(hello)

                    val welcome = Envelope(
                        v = 1,
                        reply_to = env.id,
                        welcome = Welcome(hub_id = "work", hub_name = "公司", capabilities = listOf(SPACES_CAP)),
                    )
                    writeUnmaskedWsBinaryFrame(output, Envelope.ADAPTER.encode(welcome).toByteString())
                    wsSteps += "sentWelcome"
                    Thread.sleep(300)
                }
            } catch (t: Throwable) {
                wsSteps += "err:${t.javaClass.simpleName}:${t.message}"
                clientHelloDeferred.completeExceptionally(t)
            }
        }.apply { isDaemon = true }.start()

        val linkScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        try {
            TlsConnectProxy(proxyIdentity, targetWsServer.localPort).start().use { proxy ->
                val baseHttp = OkHttpClient.Builder().connectTimeout(3, TimeUnit.SECONDS).build()
                val targetClient = CertPin.client(baseHttp, targetIdentity.pin)
                val online = CompletableDeferred<HubLink>()
                val route = RelayRoute(
                    viaHubId = "personal",
                    viaHubName = "个人",
                    proxyHost = "127.0.0.1",
                    proxyPort = proxy.port,
                    proxyPin = proxyIdentity.pin,
                    proxyDeviceId = "dev-personal",
                    proxyToken = "proxy-secret-tok",
                )
                val link = HubLink(
                    url = "https://127.0.0.1:$deadDirectPort",
                    token = "target-token",
                    deviceId = "dev-work",
                    appVersion = "0.1.0-test",
                    client = targetClient,
                    scope = linkScope,
                    relayRoute = { route },
                    relayClient = { r -> RelayClient.build(targetClient, baseHttp.hostnameVerifier, r) },
                ) { l ->
                    online.complete(l)
                }
                link.start()
                try {
                    withTimeout(8_000) {
                        val hello = clientHelloDeferred.await()
                        assertTrue(SPACES_CAP in hello.capabilities)
                        online.await()
                    }
                } catch (t: Throwable) {
                    throw AssertionError(
                        "link failed: wsSteps=$wsSteps status=${link.status.value} transport=${link.transport.value} " +
                            "connectTargets=${proxy.seenConnectTargets}",
                        t,
                    )
                }
                assertTrue(link.status.value is LinkStatus.Online)
                assertEquals(SpaceTransport.Relay("personal", "个人"), link.transport.value)
                assertEquals(listOf("127.0.0.1:$deadDirectPort"), proxy.seenConnectTargets)
                link.stop()
                assertEquals(SpaceTransport.Direct, link.transport.value)
            }
        } finally {
            linkScope.cancel()
            runCatching { targetWsServer.close() }
        }
    }

    private fun readMaskedWsBinaryFrame(input: InputStream): ByteArray {
        val b0 = input.read()
        val b1 = input.read()
        check(b0 >= 0 && b1 >= 0) { "EOF reading WebSocket header" }
        val masked = (b1 and 0x80) != 0
        var len = (b1 and 0x7F).toLong()
        if (len == 126L) {
            len = ((input.read() shl 8) or input.read()).toLong()
        } else if (len == 127L) {
            var v = 0L
            repeat(8) { v = (v shl 8) or input.read().toLong() }
            len = v
        }
        val mask = if (masked) ByteArray(4) { input.read().toByte() } else null
        val payload = ByteArray(len.toInt())
        var off = 0
        while (off < payload.size) {
            val n = input.read(payload, off, payload.size - off)
            check(n >= 0) { "EOF reading WebSocket payload" }
            off += n
        }
        if (mask != null) {
            for (i in payload.indices) {
                payload[i] = (payload[i].toInt() xor mask[i % 4].toInt()).toByte()
            }
        }
        return payload
    }

    private fun writeUnmaskedWsBinaryFrame(output: OutputStream, payload: ByteString) {
        val bytes = payload.toByteArray()
        output.write(0x82) // FIN + binary frame
        when {
            bytes.size <= 125 -> output.write(bytes.size)
            bytes.size <= 65535 -> {
                output.write(126)
                output.write((bytes.size shr 8) and 0xFF)
                output.write(bytes.size and 0xFF)
            }
            else -> error("unexpected frame size ${bytes.size}")
        }
        output.write(bytes)
        output.flush()
    }
}
