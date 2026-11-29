package app.bonfire.ui

import bonfire.v1.Interaction
import bonfire.v1.InteractionVia
import bonfire.v1.PermissionGrant
import bonfire.v1.PermissionOption
import bonfire.v1.PermissionRequest
import bonfire.v1.PermissionScope
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class CardsTest {
    @Test
    fun codexPermissionOffersOnceAwayAndGrantsOnSessionPage() {
        // Codex: once away from the session page; wider grants with notes on the session page (docs/ui-guidelines.md 6.4).
        val p = PermissionRequest(
            tool_name = "exec", summary = "npm test",
            scopes = listOf(PermissionScope.PERMISSION_SCOPE_ONCE, PermissionScope.PERMISSION_SCOPE_ALWAYS),
            grants = listOf(PermissionGrant(scope = PermissionScope.PERMISSION_SCOPE_ALWAYS, note = "以 `npm test` 开头的命令以后都不再问")),
        )
        val ix = Interaction(permission = p)
        assertTrue(allowsOnceAway(ix))
        assertEquals(listOf("允许", "拒绝"), quickAnswers(ix).map { it.label })
        val choices = permissionChoices(ix)
        assertEquals(listOf("允许这一次", "以后都允许"), choices.map { it.label })
        assertEquals(PermissionScope.PERMISSION_SCOPE_ALWAYS, choices[1].scope)
        assertEquals("以 `npm test` 开头的命令以后都不再问", choices[1].detail)
    }

    @Test
    fun claudePermissionKeepsThisSessionOnSessionPage() {
        val p = PermissionRequest(tool_name = "Bash", scopes = listOf(PermissionScope.PERMISSION_SCOPE_ONCE, PermissionScope.PERMISSION_SCOPE_SESSION))
        val ix = Interaction(permission = p)
        assertTrue(allowsOnceAway(ix))
        assertEquals(listOf("允许", "拒绝"), quickAnswers(ix).map { it.label })
        assertEquals("", permissionGrants(p).single().note)
        assertEquals(listOf("允许这一次", "这个会话里都允许"), permissionChoices(ix).map { it.label })
    }

    @Test
    fun destructivePermissionIsNeverOneTap() {
        // The daemon's verdict for the request, or an option the agent marks (docs/ui-guidelines.md 6.4).
        val byRequest = PermissionRequest(
            tool_name = "Bash", summary = "rm -rf build", destructive = true, destructive_reason = "会递归或强制删除文件",
            scopes = listOf(PermissionScope.PERMISSION_SCOPE_ONCE, PermissionScope.PERMISSION_SCOPE_SESSION),
        )
        val byOption = PermissionRequest(tool_name = "run_command", options = listOf(PermissionOption(id = "a", kind = "allow_once", destructive = true)))
        for (p in listOf(byRequest, byOption)) {
            assertTrue(isDestructive(p))
            assertFalse(allowsOnceAway(Interaction(permission = p)))
            assertEquals(listOf("拒绝"), quickAnswers(Interaction(permission = p)).map { it.label })
            assertEquals(listOf("允许这一次"), permissionChoices(Interaction(permission = p)).map { it.label })
        }
        assertEquals("这一步改不回来：会递归或强制删除文件", destructiveLine(byRequest))
        assertEquals("这一步改不回来", destructiveLine(byOption))
        assertEquals("会递归或强制删除文件，做了就改不回来。", destructiveConfirm(byRequest))
        assertEquals("「rm x」做了就改不回来。", destructiveConfirm(PermissionRequest(summary = "rm x")))
        assertTrue(cardTitle(Interaction(permission = byRequest), "claude").endsWith("改不回来"))
        assertFalse(isDestructive(PermissionRequest(tool_name = "Bash", summary = "ls")))
    }

    @Test
    fun offersOnceRulesMatchDaemonAndIos() {
        // Hook or screen cards: by scopes; empty scopes default to once.
        assertTrue(offersOnce(PermissionRequest(scopes = listOf(PermissionScope.PERMISSION_SCOPE_ONCE, PermissionScope.PERMISSION_SCOPE_SESSION))))
        assertTrue(offersOnce(PermissionRequest()))
        assertFalse(offersOnce(PermissionRequest(scopes = listOf(PermissionScope.PERMISSION_SCOPE_SESSION))))
        // Runtime cards: by options (none without options).
        assertTrue(offersOnce(PermissionRequest(options = listOf(PermissionOption(kind = "allow_once"), PermissionOption(kind = "allow_always")))))
        assertFalse(offersOnce(PermissionRequest(scopes = listOf(PermissionScope.PERMISSION_SCOPE_ONCE), options = listOf(PermissionOption(kind = "allow_session")))))
        assertFalse(offersOnce(PermissionRequest(), via = InteractionVia.INTERACTION_VIA_RUNTIME))
        assertTrue(offersOnce(PermissionRequest(), via = InteractionVia.INTERACTION_VIA_HOOK))
    }

    @Test
    fun runtimePermissionWithoutOnceHidesQuickAllowAndExtractsOptionGrants() {
        // Codex network approval: allow_always + deny only, no allow_once.
        val network = PermissionRequest(
            tool_name = "network",
            summary = "example.com",
            scopes = listOf(PermissionScope.PERMISSION_SCOPE_ALWAYS),
            options = listOf(
                PermissionOption(id = "host", label = "Allow host", kind = "allow_always", scope_note = "以后允许访问 example.com"),
                PermissionOption(id = "deny", label = "Deny", kind = "deny_once"),
            ),
        )
        val ix = Interaction(via = InteractionVia.INTERACTION_VIA_RUNTIME, permission = network)
        assertFalse(offersOnce(network, ix.via))
        assertFalse(allowsOnceAway(ix))
        assertEquals(emptyList<QuickAnswer>(), quickAnswers(ix))
        val grants = permissionGrants(network)
        assertEquals(1, grants.size)
        assertEquals(PermissionScope.PERMISSION_SCOPE_ALWAYS, grants[0].scope)
        assertEquals("以后允许访问 example.com", grants[0].note)
        assertEquals("host", grants[0].option_id)
        // Session page offers the grant with its note and option id, never "允许" (once).
        val choices = permissionChoices(ix)
        assertEquals(listOf(PermissionChoice("以后都允许", "以后允许访问 example.com", PermissionScope.PERMISSION_SCOPE_ALWAYS, "host")), choices)

        // Runtime card with no options offers nothing to allow anywhere.
        val noOptions = Interaction(
            via = InteractionVia.INTERACTION_VIA_RUNTIME,
            permission = PermissionRequest(tool_name = "run_command", summary = "ls"),
        )
        assertFalse(allowsOnceAway(noOptions))
        assertEquals(emptyList<QuickAnswer>(), quickAnswers(noOptions))
        assertEquals(emptyList<PermissionChoice>(), permissionChoices(noOptions))

        // Destructive card without allow_once offers no allow choices at all.
        val destructiveNoOnce = Interaction(
            via = InteractionVia.INTERACTION_VIA_RUNTIME,
            permission = network.copy(destructive = true),
        )
        assertEquals(listOf("拒绝"), quickAnswers(destructiveNoOnce).map { it.label })
        assertEquals(emptyList<PermissionChoice>(), permissionChoices(destructiveNoOnce))
    }
}
