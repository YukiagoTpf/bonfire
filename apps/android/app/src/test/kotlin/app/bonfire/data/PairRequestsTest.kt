package app.bonfire.data

import app.bonfire.net.HubProtocol
import app.bonfire.net.Pairing
import bonfire.v1.PairRequest
import bonfire.v1.PairRequestsUpdate
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class PairRequestsTest {
    private val samplePin = "sha256:" + "ab".repeat(32)

    @Test
    fun clientHelloAnnouncesPairRequestsCapability() {
        assertTrue(PAIR_REQUESTS_CAP in HubProtocol.CLIENT_CAPABILITIES)
    }

    @Test
    fun parseApproveLinkHandlesValidAndInvalidInputs() {
        val parsed = parseApproveLink("  bonfire://approve?hub=https://hub.example.com:8443/&req=req-42&code=0427  ")
        assertEquals(ApproveLink("https://hub.example.com:8443", "req-42", "0427", ""), parsed)

        val withEncodedHubAndPin = parseApproveLink(
            "bonfire://approve?hub=https%3A%2F%2Fhub.example.com%2F&req=r2&code=9981&pin=SHA256%3A${"AB".repeat(32)}",
        )
        assertEquals(ApproveLink("https://hub.example.com", "r2", "9981", samplePin), withEncodedHubAndPin)

        // Empty optional pin is ignored rather than treated as invalid.
        assertEquals(
            ApproveLink("https://hub.example.com", "r3", "1234", ""),
            parseApproveLink("bonfire://approve?hub=https://hub.example.com&req=r3&code=1234&pin="),
        )

        // Kindle links keep parsing separately on the JVM and do not parse as approve links.
        assertNull(parseApproveLink("bonfire://kindle?hub=https://hub.example.com&code=abc"))
        assertEquals("abc", Pairing.parse("bonfire://kindle?hub=https://hub.example.com&code=abc")?.code)
        assertNull(Pairing.parse("bonfire://approve?hub=https://hub.example.com&req=r1&code=1234"))

        // Reject malformed approve links.
        assertNull(parseApproveLink(""))
        assertNull(parseApproveLink("https://approve?hub=https://hub.example.com&req=r1&code=1234"))
        assertNull(parseApproveLink("bonfire://approve/extra?hub=https://hub.example.com&req=r1&code=1234"))
        assertNull(parseApproveLink("bonfire://approve?req=r1&code=1234"))
        assertNull(parseApproveLink("bonfire://approve?hub=ftp://hub.example.com&req=r1&code=1234"))
        assertNull(parseApproveLink("bonfire://approve?hub=https://hub.example.com&code=1234"))
        assertNull(parseApproveLink("bonfire://approve?hub=https://hub.example.com&req=r1&code=123"))
        assertNull(parseApproveLink("bonfire://approve?hub=https://hub.example.com&req=r1&code=12ab"))
        assertNull(parseApproveLink("bonfire://approve?hub=https://hub.example.com&req=r1&code=1234&pin=sha256:short"))
    }

    @Test
    fun normalizeHubAddressKeepsPortsAndPaths() {
        assertEquals("https://hub.example.com:443", normalizeHubAddress("HTTPS://HUB.EXAMPLE.COM:443/"))
        assertEquals("https://hub.example.com:8443/firelink", normalizeHubAddress("wss://hub.example.com:8443/firelink/"))
    }

    @Test
    fun fleetUpdateOnlyKeepsIdentifiedRequestsForOwners() {
        val r1 = PairRequest(request_id = "r1")
        val r2 = PairRequest(request_id = "r2")
        val update = PairRequestsUpdate(listOf(r1, PairRequest(), r2, r1))
        assertEquals(listOf(r1, r2), applyPairRequestsUpdate(update, isOwner = true))
        assertTrue(applyPairRequestsUpdate(update, isOwner = false).isEmpty())
        assertTrue(applyPairRequestsUpdate(PairRequestsUpdate(), isOwner = true).isEmpty())
    }
}
