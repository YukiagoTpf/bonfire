package app.bonfire.shell

import app.bonfire.net.HubError
import app.bonfire.net.HubProtocol
import bonfire.v1.DeviceRole
import bonfire.v1.Env
import bonfire.v1.Envelope
import bonfire.v1.TunnelClose
import bonfire.v1.TunnelData
import bonfire.v1.TunnelOpened
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import okio.ByteString.Companion.encodeUtf8
import org.junit.Assert.*
import org.junit.Test
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket

class ShellPortsTest {
    @Test fun localTcpUsesOneTunnelPerConnectionAndAcknowledgesWrittenBytes() = runBlocking {
        withTimeout(8_000) {
            val outbound = Channel<Envelope>(16)
            val opens = Channel<String>(2)
            val replies = NativeReplies()
            lateinit var ports: ShellPorts
            ports = ShellPorts(this, NativeCall { body, timeout ->
                replies.call(body, timeout) { request ->
                    val open = checkNotNull(request.tunnel_open)
                    assertTrue(request.id >= 1L shl 62)
                    assertEquals("machine", open.machine_id)
                    assertEquals("native", open.env_id)
                    assertEquals(5173, open.port)
                    opens.trySend(open.tunnel_id).getOrThrow()
                    assertTrue(replies.receive(data(open.tunnel_id, "early"), ports::receive))
                    assertTrue(replies.receive(Envelope(reply_to = request.id, tunnel_opened = TunnelOpened(tunnel_id = open.tunnel_id))))
                    true
                }
            }, { outbound.trySend(it).isSuccess })
            try {
                val port = ports.open(PortTarget("machine", "native", 5173))
                client(port.port).use { first ->
                    val one = opens.receive()
                    client(port.port).use { second ->
                        val two = opens.receive()
                        assertNotEquals(one, two)
                        assertEquals(setOf(one, two), List(2) {
                            val ack = checkNotNull(outbound.receive().tunnel_ack)
                            assertEquals(5L, ack.received)
                            ack.tunnel_id
                        }.toSet())
                        assertEquals("early", withContext(Dispatchers.IO) { first.getInputStream().readNBytes(5).decodeToString() })
                        assertEquals("early", withContext(Dispatchers.IO) { second.getInputStream().readNBytes(5).decodeToString() })

                        val upload = ByteArray(70_000) { it.toByte() }
                        withContext(Dispatchers.IO) { second.getOutputStream().write(upload) }
                        val forwarded = java.io.ByteArrayOutputStream()
                        while (forwarded.size() < upload.size) {
                            val data = checkNotNull(outbound.receive().tunnel_data)
                            assertEquals(two, data.tunnel_id)
                            assertTrue(data.data_.size in 1..32 * 1024)
                            forwarded.write(data.data_.toByteArray())
                        }
                        assertArrayEquals(upload, forwarded.toByteArray())

                        assertTrue(replies.receive(data(two, "last"), ports::receive))
                        assertTrue(replies.receive(Envelope(tunnel_close = TunnelClose(tunnel_id = two)), ports::receive))
                        assertEquals("last", withContext(Dispatchers.IO) { second.getInputStream().readBytes().decodeToString() })
                        assertEquals(9L, outbound.receive().tunnel_ack?.received)

                        ports.close()
                        assertEquals(HubProtocol.DISCONNECTED, port.failure.value)
                        assertEquals(-1, withContext(Dispatchers.IO) { first.getInputStream().read() })
                        assertFalse(outbound.tryReceive().isSuccess)
                        assertTrue(replies.receive(data(one, "late"), ports::receive))
                    }
                }
            } finally {
                ports.close()
                replies.close()
            }
        }
    }

    @Test fun probesTheRootThroughTheTunnelAndCachesPositiveAndNegativeResults() = runBlocking {
        withTimeout(8_000) {
            val target = PortTarget("machine", "native", 5173)
            var now = 0L
            var opens = 0
            var reachable = true
            lateinit var ports: ShellPorts
            ports = ShellPorts(this, NativeCall { body, _ ->
                val open = checkNotNull(body.tunnel_open)
                opens++
                if (!reachable) throw HubError("not_found", "nothing is listening")
                Envelope(tunnel_opened = TunnelOpened(tunnel_id = open.tunnel_id))
            }, { frame ->
                frame.tunnel_data?.let { request ->
                    assertTrue(request.data_.utf8().startsWith("GET / HTTP/1.1"))
                    val html = "<TITLE> Preview &amp; tools </TITLE>"
                    ports.receive(data(request.tunnel_id, "HTTP/1.1 200 OK\r\nContent-Length: ${html.length}\r\n\r\n$html"))
                    ports.receive(Envelope(tunnel_close = TunnelClose(tunnel_id = request.tunnel_id)))
                }
                true
            }, { now })
            try {
                assertEquals("Preview & tools", ports.title(target))
                assertEquals("Preview & tools", ports.title(target))
                assertEquals(1, opens)
                ports.remember(target, "Navigated title")
                assertEquals("Navigated title", ports.title(target))
                now = 60_001L
                reachable = false
                assertNull(ports.title(target))
                assertNull(ports.title(target))
                assertEquals(2, opens)
            } finally {
                ports.close()
            }
        }
    }

    @Test fun takesTheSameLoopbackPortOrFallsBackWhenItIsOccupied() = runBlocking {
        val ports = ShellPorts(this, NativeCall { _, _ -> error("unexpected tunnel") }, { true })
        try {
            val port = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { used ->
                val fallback = ports.open(PortTarget("machine", "native", used.localPort))
                assertNotEquals(used.localPort, fallback.port)
                fallback.close()
                used.localPort
            }
            val preferred = ports.open(PortTarget("machine", "native", port))
            assertEquals(port, preferred.port)
        } finally {
            ports.close()
        }
    }

    @Test fun validatesPortPathsAndHonorsRoleAndEnvironmentCapabilities() {
        assertTrue(ShellPolicy.portPath("/"))
        assertTrue(ShellPolicy.portPath("/docs?q=value%20one#header"))
        for (path in listOf("docs", "//example.com", "/\\example.com", "https://example.com", "/one two", "/%zz")) {
            assertFalse(path, ShellPolicy.portPath(path))
        }
        assertFalse(ShellPolicy.portId("other/native"))
        assertFalse(ownerSpace("limited", DeviceRole.DEVICE_ROLE_OWNER))
        assertFalse(ownerSpace("owner", DeviceRole.DEVICE_ROLE_LIMITED))
        assertTrue(ownerSpace("owner", DeviceRole.DEVICE_ROLE_OWNER))
        assertTrue(Env(host_kind = "herdr").tunnelCapable())
        assertFalse(Env(host_kind = "plugin").tunnelCapable())
        assertTrue(Env(host_kind = "plugin", caps = listOf("tunnel")).tunnelCapable())
        assertEquals("没在运行", portFailure(HubError("not_found", "nothing is listening")))
    }

    private suspend fun client(port: Int): Socket = withContext(Dispatchers.IO) {
        Socket("127.0.0.1", port).apply { soTimeout = 2_000 }
    }

    private fun data(id: String, text: String) = Envelope(tunnel_data = TunnelData(tunnel_id = id, data_ = text.encodeUtf8()))
}
