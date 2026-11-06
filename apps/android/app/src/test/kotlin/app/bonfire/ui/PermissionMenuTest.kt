package app.bonfire.ui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class PermissionMenuTest {
    @Test
    fun theSessionsOwnModeIsListed() {
        // Bypass is not switched to, but a session in it (the team's) shows it, last.
        assertEquals(listOf("default", "acceptEdits", "plan", "auto", "bypassPermissions"), menuPermissionModes("claude", "bypassPermissions"))
        assertEquals(listOf("default", "acceptEdits", "plan", "auto"), menuPermissionModes("claude", "plan"))
        assertEquals(listOf("default", "acceptEdits", "plan", "auto"), menuPermissionModes("claude", ""))
        assertEquals(4, menuPermissionModes("codex", "never:danger-full-access").size)
        // No menu for Pi: nothing to add to.
        assertEquals(emptyList<String>(), menuPermissionModes("pi", "whatever"))
    }

    @Test
    fun theHintNamesWhatOnlyAStartPicks() {
        assertEquals("bypass 只能在开会话时选（新建会话里的权限）", startOnlyHint("claude"))
        assertEquals("full access 只能在开会话时选（新建会话里的权限）", startOnlyHint("codex"))
        assertNull(startOnlyHint("pi"))
    }
}
