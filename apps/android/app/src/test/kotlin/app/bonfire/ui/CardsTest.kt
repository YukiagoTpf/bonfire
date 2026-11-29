package app.bonfire.ui

import bonfire.v1.Interaction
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
    fun codexPermissionOffersWhatItSays() {
        // Codex: once, or always for a command prefix (docs/protocol.md §7.3).
        val p = PermissionRequest(
            tool_name = "exec", summary = "npm test",
            scopes = listOf(PermissionScope.PERMISSION_SCOPE_ONCE, PermissionScope.PERMISSION_SCOPE_ALWAYS),
            grants = listOf(PermissionGrant(scope = PermissionScope.PERMISSION_SCOPE_ALWAYS, note = "以 `npm test` 开头的命令以后都不再问")),
        )
        val quick = quickAnswers(Interaction(permission = p))
        assertEquals(listOf("允许", "总是允许", "拒绝"), quick.map { it.label })
        assertEquals(PermissionScope.PERMISSION_SCOPE_ALWAYS, quick[1].resolution.permission!!.scope)
    }

    @Test
    fun claudePermissionKeepsThisSession() {
        val p = PermissionRequest(tool_name = "Bash", scopes = listOf(PermissionScope.PERMISSION_SCOPE_ONCE, PermissionScope.PERMISSION_SCOPE_SESSION))
        assertEquals(listOf("允许", "本会话都允许", "拒绝"), quickAnswers(Interaction(permission = p)).map { it.label })
        assertEquals("", permissionGrants(p).single().note)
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
            assertEquals(listOf("拒绝"), quickAnswers(Interaction(permission = p)).map { it.label })
        }
        assertEquals("这一步改不回来：会递归或强制删除文件", destructiveLine(byRequest))
        assertEquals("这一步改不回来", destructiveLine(byOption))
        assertEquals("会递归或强制删除文件，做了就改不回来。", destructiveConfirm(byRequest))
        assertEquals("「rm x」做了就改不回来。", destructiveConfirm(PermissionRequest(summary = "rm x")))
        assertTrue(cardTitle(Interaction(permission = byRequest), "claude").endsWith("改不回来"))
        assertFalse(isDestructive(PermissionRequest(tool_name = "Bash", summary = "ls")))
    }
}
