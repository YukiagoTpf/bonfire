package app.bonfire.shell

import app.bonfire.data.AccountStore
import app.bonfire.data.HubAccount
import bonfire.v1.Envelope
import bonfire.v1.Ok
import bonfire.v1.TunnelClose
import bonfire.v1.TunnelData
import kotlinx.coroutines.test.runTest
import org.junit.Assert.*
import org.junit.Test
import java.io.File
import javax.crypto.spec.SecretKeySpec

class ShellContractTest {
    @Test fun bridgeRejectsInvalidMessagesAndOrigins() = runTest {
        val outputs = mutableListOf<String>()
        val bridge = BridgeDispatcher(this) { _, _ -> true }
        val receive = { raw: String -> bridge.receive(raw, ShellPolicy.ORIGIN, true, outputs::add) }
        bridge.emit("route", mapOf("kind" to "home"))
        bridge.receive("""{"t":"cast","op":"hello","a":{"v":1}}""", "https://hub.example.com", true, outputs::add)
        assertTrue(outputs.isEmpty())
        receive("""{"t":"cast","op":"hello","a":{"v":1}}""")
        assertTrue(outputs.single().contains("\"ev\":\"route\""))
        receive("""{"t":"req","id":1,"op":"unknown"}""")
        receive("""{"t":"req","id":2,"op":"connect","a":{"wire":42}}""")
        receive("""{"t":"req","id":3,"op":"connect","a":{"wire":"one","extra":true}}""")
        receive("""{"t":"req","id":4,"op":"connect","a":{"wire":"one","wire":"two"}}""")
        receive("""{"t":"req","id":5,"op":"openExternal","a":{"url":"https://example.com/${"x".repeat(2048)}"}}""")
        receive("""{"t":"req","id":6,"op":"uploadChunk","a":{"upload":"one","b64":"????"}}""")
        receive("""{"t":"req","id":7,"op":"settings","a":null}""")
        assertEquals(7, outputs.count { it.contains("\"ok\":false") })
        assertFalse(ShellPolicy.bridgeOrigin(ShellPolicy.ORIGIN, false))
        assertFalse(ShellPolicy.bridgeOrigin(ShellPolicy.ORIGIN + ":443", true))
    }

    @Test fun mediaAndNavigationUseExactPaths() {
        val blob = "/v1/blobs/" + "a".repeat(32)
        assertEquals(blob + "?session=m%2Fe%2Fs", ShellPolicy.media(blob + "?session=m%2Fe%2Fs", "GET"))
        assertEquals(blob + "?session=m%2Fe%2Fs", ShellPolicy.openFile(blob + "?session=m%2Fe%2Fs"))
        assertNull(ShellPolicy.media(blob, "POST"))
        assertEquals("/v1/personas/claude?v=abc", ShellPolicy.media("/v1/personas/claude?v=abc", "GET"))
        assertEquals("/v1/personas/fire_keeper", ShellPolicy.media("/v1/personas/fire_keeper", "HEAD"))
        assertNull(ShellPolicy.media("/v1/personas/Claude", "GET"))
        assertNull(ShellPolicy.media("/v1/personas/" + "a".repeat(41), "GET"))
        assertNull(ShellPolicy.media("/v1/personas/claude", "PUT"))
        assertNull(ShellPolicy.openFile("/v1/personas/fire_keeper"))
        assertNull(ShellPolicy.openFile("//hub.example.com$blob"))
        assertNull(ShellPolicy.openFile(blob + "#fragment"))
        assertEquals("application/octet-stream", ShellPolicy.mediaType("image/svg+xml", 200))
        assertEquals(Navigation.PAGE, ShellPolicy.navigation(ShellPolicy.PAGE + "#home"))
        assertEquals(Navigation.BLOCK, ShellPolicy.navigation(ShellPolicy.ORIGIN + blob))
        assertEquals(Navigation.EXTERNAL, ShellPolicy.navigation("https://example.com/"))
        assertEquals(Navigation.BLOCK, ShellPolicy.navigation("intent://example.com"))
    }

    @Test fun uploadQueryAndFramingAreBounded() {
        assertEquals("m/e/s", ShellPolicy.uploadQuery("session=m%2Fe%2Fs")?.get("session"))
        assertNull(ShellPolicy.uploadQuery("?session=m/e/s"))
        assertNull(ShellPolicy.uploadQuery("env=m/e&session=m/e/s"))
        assertNull(ShellPolicy.uploadQuery("env=m/e&env=m/f"))
        assertNull(ShellPolicy.uploadQuery("env=%GG"))
        assertNull(ShellPolicy.uploadQuery("name=file"))
        val framing = UploadFraming(2)
        framing.chunk(1)
        assertThrows(BridgeFailure::class.java) { framing.end() }
        framing.chunk(1)
        assertThrows(BridgeFailure::class.java) { framing.chunk(1) }
        framing.end()
        assertThrows(BridgeFailure::class.java) { framing.chunk(0) }
        val aborted = UploadFraming(10)
        aborted.abort()
        assertThrows(BridgeFailure::class.java) { aborted.chunk(1) }
        assertThrows(BridgeFailure::class.java) { UploadFraming(ShellPolicy.MAX_UPLOAD + 1) }
    }

    @Test fun nativeRepliesAreConsumedAndPageRepliesPassThrough() = runTest {
        val replies = NativeReplies()
        var id = 0L
        val reply = replies.call(Envelope(), 100) { transmitted ->
            id = transmitted.id
            assertTrue(replies.receive(Envelope(reply_to = id, ok = Ok())))
            true
        }
        assertTrue(id >= (1L shl 62))
        assertNotNull(reply.ok)
        assertTrue(replies.receive(Envelope(reply_to = id)))
        assertFalse(replies.receive(Envelope(reply_to = 42)))
        assertFalse(replies.receive(Envelope()))
    }

    @Test fun nativeCallsReuseWelcomedWireOrOpenOneShortLink() = runTest {
        val short = mutableListOf<String>()
        val online = NativeCall { _, _ -> Envelope(id = 7) }
        val router = object : NativeHubCalls({ if (it == "open") online else null }) {
            override suspend fun <T> withShortLink(hub: String, block: suspend (NativeCall) -> T): T {
                short += hub
                return block(NativeCall { _, _ -> Envelope(id = 8) })
            }
        }
        assertEquals(7L, router.withLink("open") { it.call(Envelope()).id })
        assertEquals(8L, router.withLink("closed") { it.call(Envelope()).id })
        assertEquals(listOf("closed"), short)
    }

    @Test fun nativeTunnelEventsAreConsumedAndPageTunnelEventsPassThrough() {
        val replies = NativeReplies()
        val native = mutableListOf<Envelope>()
        val pageData = Envelope(tunnel_data = TunnelData(tunnel_id = "page-1"))
        val pageClose = Envelope(tunnel_close = TunnelClose(tunnel_id = "page-1"))
        val nativeData = Envelope(tunnel_data = TunnelData(tunnel_id = "android-native:1"))
        val nativeClose = Envelope(tunnel_close = TunnelClose(tunnel_id = "android-native:1"))
        assertFalse(replies.receive(pageData, native::add))
        assertFalse(replies.receive(pageClose, native::add))
        assertTrue(replies.receive(nativeData, native::add))
        assertTrue(replies.receive(nativeClose, native::add))
        assertEquals(listOf(nativeData, nativeClose), native)
        assertTrue(nativeData.usesNativeTunnelId())
        assertTrue(nativeClose.usesNativeTunnelId())
        assertFalse(pageData.usesNativeTunnelId())
        assertFalse(pageClose.usesNativeTunnelId())
    }

    @Test fun linksProduceSpaceAndRoute() {
        val route = ShellRoute.parse("bonfire://warp/hub/machine/env/session")!!
        assertEquals("hub", route.hub)
        assertEquals(mapOf("kind" to "session", "key" to "machine/env/session"), route.value)
        assertEquals("needs_you", ShellRoute.parse("bonfire://home/needs_you")?.value?.get("kind"))
        assertNull(ShellRoute.parse("bonfire://home/unknown"))
        assertEquals("pair", ShellRoute.parse("bonfire://kindle?hub=https%3A%2F%2Fhub.example.com&code=1234")?.value?.get("kind"))
        val approve = "bonfire://approve?hub=https%3A%2F%2Fhub.example.com&req=request&code=1234"
        assertEquals(ShellRoute(null, mapOf("kind" to "approve", "link" to approve)), ShellRoute.parse(approve))
        assertEquals(ShellRoute("other", mapOf("kind" to "pair_request", "id" to "request")),
            ShellRoute.parse("bonfire://pair-request/other/request"))
        assertNull(ShellRoute.parse("https://hub.example.com/"))
    }

    @Test fun spaceExposesOnlyThePublicCertificateFingerprint() {
        val account = HubAccount("https://hub.example.com", "hub", "Hub", "device", "owner", "test-token")
        val pin = "sha256:" + "ab".repeat(32)
        val public = account.copy(pin = pin).bridgeSpace()
        assertEquals(setOf("id", "label", "origin", "deviceId", "role", "pin"), public.keys)
        assertEquals(pin, public["pin"])
        assertFalse("pin" in account.bridgeSpace())
        assertFalse("test-token" in public.values)
    }

    @Test fun existingAccountFormatRoundTripsWithoutMigration() {
        val key = SecretKeySpec(ByteArray(32) { 1 }, "AES")
        val dir = kotlin.io.path.createTempDirectory().toFile()
        try {
            val file = File(dir, "hubs.enc")
            // Write the previous schema and AES-GCM layout independently.
            val oldJson = """[{"url":"https://hub.example.com","hub_id":"hub","device_id":"device","role":"owner","token":"test-token"}]"""
            val cipher = javax.crypto.Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(javax.crypto.Cipher.ENCRYPT_MODE, key)
            file.writeBytes(cipher.iv + cipher.doFinal(oldJson.toByteArray()))
            val store = AccountStore(file) { key }
            val previous = HubAccount("https://hub.example.com", "hub", "", "device", "owner", "test-token")
            assertEquals(listOf(previous), store.load())
            store.save(listOf(previous.copy(hubName = "Firelink")))
            assertEquals(listOf(previous.copy(hubName = "Firelink")), store.load())
        } finally {
            dir.deleteRecursively()
        }
    }
}
