package app.bonfire.data

import app.bonfire.net.HubError
import app.bonfire.net.HubLink
import app.bonfire.net.LinkStatus
import app.bonfire.net.Pairing
import app.bonfire.ui.PairRequestSheetTarget
import app.bonfire.ui.resolveApproveTarget
import app.bonfire.ui.resolvePushPairRequestTarget
import bonfire.v1.PairRequest
import bonfire.v1.PairRequestOrigin
import bonfire.v1.PairRequestsUpdate
import bonfire.v1.Welcome
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class PairRequestsTest {
    private val samplePin = "sha256:" + "ab".repeat(32)
    private val otherPin = "sha256:" + "cd".repeat(32)

    private fun fakeHub(
        id: String,
        name: String,
        url: String = "https://$id.example.com",
        pin: String = "",
        role: String = "owner",
        caps: List<String> = listOf(PAIR_REQUESTS_CAP),
        status: LinkStatus = LinkStatus.Online(Welcome(hub_name = name, capabilities = caps)),
        requests: List<PairRequest> = emptyList(),
    ) = HubState(
        account = HubAccount(url = url, hubId = id, hubName = name, deviceId = "d1", role = role, token = "tok", pin = pin),
        status = status,
        fleet = Fleet(),
        pairRequests = requests,
    )

    private fun req(
        id: String = "req-1",
        name: String = "my-mac desktop",
        platform: String = "desktop",
        os: String = "darwin",
        origin: PairRequestOrigin = PairRequestOrigin.PAIR_REQUEST_ORIGIN_MACHINE,
        machineName: String = "my-mac",
        remoteIp: String = "192.0.2.10",
        matchCode: String = "0427",
        expiresAtMs: Long = 100_000L,
    ) = PairRequest(
        request_id = id,
        name = name,
        platform = platform,
        os = os,
        origin = origin,
        machine_id = "m1",
        machine_name = machineName,
        remote_ip = remoteIp,
        match_code = matchCode,
        created_at_ms = 10_000L,
        expires_at_ms = expiresAtMs,
    )

    @Test
    fun clientHelloAnnouncesPairRequestsCapability() {
        assertTrue(PAIR_REQUESTS_CAP in HubLink.CLIENT_CAPABILITIES)
    }

    @Test
    fun parseApproveLinkHandlesValidAndInvalidInputs() {
        val parsed = Pairing.parseApprove("  bonfire://approve?hub=https://hub.example.com:8443/&req=req-42&code=0427  ")
        assertEquals(ApproveLink("https://hub.example.com:8443", "req-42", "0427", ""), parsed)

        val withEncodedHubAndPin = Pairing.parseApprove(
            "bonfire://approve?hub=https%3A%2F%2Fhub.example.com%2F&req=r2&code=9981&pin=SHA256%3A${"AB".repeat(32)}",
        )
        assertEquals(ApproveLink("https://hub.example.com", "r2", "9981", samplePin), withEncodedHubAndPin)

        // Empty optional pin is ignored rather than treated as invalid.
        assertEquals(
            ApproveLink("https://hub.example.com", "r3", "1234", ""),
            Pairing.parseApprove("bonfire://approve?hub=https://hub.example.com&req=r3&code=1234&pin="),
        )

        // Kindle links keep parsing separately on the JVM and do not parse as approve links.
        assertNull(Pairing.parseApprove("bonfire://kindle?hub=https://hub.example.com&code=abc"))
        assertEquals("abc", Pairing.parse("bonfire://kindle?hub=https://hub.example.com&code=abc")?.code)
        assertNull(Pairing.parse("bonfire://approve?hub=https://hub.example.com&req=r1&code=1234"))

        // Reject malformed approve links.
        assertNull(Pairing.parseApprove(""))
        assertNull(Pairing.parseApprove("https://approve?hub=https://hub.example.com&req=r1&code=1234"))
        assertNull(Pairing.parseApprove("bonfire://approve/extra?hub=https://hub.example.com&req=r1&code=1234"))
        assertNull(Pairing.parseApprove("bonfire://approve?req=r1&code=1234"))
        assertNull(Pairing.parseApprove("bonfire://approve?hub=ftp://hub.example.com&req=r1&code=1234"))
        assertNull(Pairing.parseApprove("bonfire://approve?hub=https://hub.example.com&code=1234"))
        assertNull(Pairing.parseApprove("bonfire://approve?hub=https://hub.example.com&req=r1&code=123"))
        assertNull(Pairing.parseApprove("bonfire://approve?hub=https://hub.example.com&req=r1&code=12ab"))
        assertNull(Pairing.parseApprove("bonfire://approve?hub=https://hub.example.com&req=r1&code=1234&pin=sha256:short"))
    }

    @Test
    fun matchSpaceMatchesAddressNormalizationPinAndOwnerAcrossSpaces() {
        val personal = fakeHub("personal", "个人", url = "https://hub.example.com", pin = samplePin)
        val work = fakeHub("work", "公司", url = "https://work.example.com:8443", pin = "")
        val all = listOf(personal, work)

        // Normalized case, default :443 port, and trailing slash match paired space with matching pin.
        val matchedPersonal = matchSpaceForApprove(
            ApproveLink("https://HUB.EXAMPLE.COM:443/", "r1", "0427", samplePin),
            all,
        )
        assertEquals(SpaceMatch.Matched(personal), matchedPersonal)

        // Link omitting pin still matches the paired space by hub address.
        assertEquals(
            SpaceMatch.Matched(personal),
            matchSpaceForApprove(ApproveLink("https://hub.example.com", "r1", "0427", ""), all),
        )

        // Matches non-active second space ("work") by explicit port.
        val workLink = ApproveLink("https://work.example.com:8443", "r2", "5566", "")
        assertEquals(SpaceMatch.Matched(work), matchSpaceForApprove(workLink, all))
        assertEquals(
            PairRequestSheetTarget.Lookup("work", "公司", "r2", expectedCode = "5566"),
            resolveApproveTarget(workLink, all),
        )

        // Different port or mismatched pin fails to match -> "这台手机没有连这个 Firelink".
        val wrongPort = ApproveLink("https://work.example.com", "r2", "5566", "")
        assertEquals(SpaceMatch.NotPaired, matchSpaceForApprove(wrongPort, all))
        assertEquals(
            PairRequestSheetTarget.Failed("这台手机没有连这个 Firelink"),
            resolveApproveTarget(wrongPort, all),
        )

        val wrongPin = ApproveLink("https://hub.example.com", "r1", "0427", otherPin)
        assertEquals(SpaceMatch.NotPaired, matchSpaceForApprove(wrongPin, all))
        assertEquals(
            PairRequestSheetTarget.Failed("这台手机没有连这个 Firelink"),
            resolveApproveTarget(wrongPin, all),
        )

        // Non-owner paired space is rejected clearly.
        val limitedHub = fakeHub("limited", "受限", url = "https://limited.example.com", role = "limited")
        val limitedLink = ApproveLink("https://limited.example.com", "r3", "1122")
        assertEquals(SpaceMatch.NotOwner(limitedHub), matchSpaceForApprove(limitedLink, listOf(limitedHub)))
        assertEquals(
            PairRequestSheetTarget.Failed("只有 owner 设备能批准登录"),
            resolveApproveTarget(limitedLink, listOf(limitedHub)),
        )

        // Push notification target resolution verifies hub presence and owner role.
        assertEquals(
            PairRequestSheetTarget.Lookup("work", "公司", "r9", expectedCode = null),
            resolvePushPairRequestTarget("work", "r9", all),
        )
        assertEquals(
            PairRequestSheetTarget.Failed("这台手机没有连这个 Firelink"),
            resolvePushPairRequestTarget("missing", "r9", all),
        )
        assertEquals(
            PairRequestSheetTarget.Failed("只有 owner 设备能批准登录"),
            resolvePushPairRequestTarget("limited", "r9", listOf(limitedHub)),
        )
    }

    @Test
    fun stateHandlingTracksUpdatesExpiryRemovalAndCapabilities() {
        val r1 = req(id = "r1", expiresAtMs = 50_000L)
        val r2 = req(id = "r2", expiresAtMs = 20_000L, origin = PairRequestOrigin.PAIR_REQUEST_ORIGIN_NETWORK, machineName = "")
        val dup = req(id = "r1", expiresAtMs = 50_000L)

        // Updates deduplicate for owners and stay empty for non-owners.
        val applied = applyPairRequestsUpdate(emptyList(), PairRequestsUpdate(listOf(r1, r2, dup)), isOwner = true)
        assertEquals(listOf("r1", "r2"), applied.map { it.request_id })
        assertTrue(applyPairRequestsUpdate(applied, PairRequestsUpdate(listOf(r1)), isOwner = false).isEmpty())

        // Removing a request leaves other pending requests intact.
        assertEquals(listOf("r2"), removePairRequest(applied, "r1").map { it.request_id })

        // Visible requests hide expired items and hide all items for limited accounts.
        val ownerHub = fakeHub("h1", "个人", requests = applied)
        assertEquals(listOf("r1", "r2"), visiblePairRequests(ownerHub, now = 10_000L).map { it.request_id })
        assertEquals(listOf("r1"), visiblePairRequests(ownerHub, now = 20_000L).map { it.request_id })
        assertTrue(visiblePairRequests(ownerHub.copy(account = ownerHub.account.copy(role = "limited")), now = 10_000L).isEmpty())

        // Capability checks for owners vs non-owners and older hubs.
        assertTrue(ownerHub.supportsPairRequests())
        assertTrue(ownerHub.canOfferScanApprove())
        assertFalse(fakeHub("old", "旧", caps = emptyList()).canOfferScanApprove())
        assertTrue(fakeHub("offline", "离线", status = LinkStatus.Offline(0L, "io")).canOfferScanApprove())
        assertFalse(fakeHub("rejected", "拒绝", status = LinkStatus.Rejected(4401)).canOfferScanApprove())
        assertFalse(fakeHub("lim", "受限", role = "limited").supportsPairRequests())
        assertFalse(fakeHub("lim", "受限", role = "limited").canOfferScanApprove())

        // Formatting and errors.
        assertEquals("来自已连接的电脑 my-mac", pairRequestOriginText(r1))
        assertEquals("来自 192.0.2.10", pairRequestOriginText(r2))
        assertEquals("macOS · 桌面端", pairRequestDeviceSubtitle(r1))
        assertEquals("这个登录请求已经过期或已被处理", pairRequestErrorText(HubError("not_found", "gone"), "允许登录"))
        assertEquals("只有 owner 设备能批准登录", pairRequestErrorText(HubError("forbidden", "no"), "允许登录"))
        assertEquals(
            "可能已经处理了，看电脑和待批列表确认",
            pairRequestErrorText(HubError("disconnected", "lost", sent = true), "允许登录"),
        )
        assertEquals(
            "没连上 Firelink，连上后再试",
            pairRequestErrorText(HubError("disconnected", "offline", sent = false), "允许登录"),
        )
    }
}
