package app.bonfire.ui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** The control bar's permission menu, as on iOS (PermissionMenuTests.swift). */
class PermissionMenuTest {
    private val switched = listOf("default", "acceptEdits", "plan", "auto")

    @Test
    fun bypassIsListedOnlyWhileTheSessionIsInIt() {
        assertEquals(switched, menuPermissionModes("claude", "plan"))
        assertFalse(startOnly("claude", "plan"))
        assertNull(startOnlyHint("claude", "plan"))
        // A team's session starts in bypass: listed last, ticked, with the line; not to switch to.
        assertEquals(switched + "bypassPermissions", menuPermissionModes("claude", "bypassPermissions"))
        assertTrue(startOnly("claude", "bypassPermissions"))
        assertEquals("bypass 只能在开会话时选（新建会话里的权限）", startOnlyHint("claude", "bypassPermissions"))
        // A mode the app does not switch to but that does not let everything through is not added.
        assertEquals(switched, menuPermissionModes("claude", "dontAsk"))
        assertEquals(switched, menuPermissionModes("claude", ""))
    }

    @Test
    fun codexFullAccessToo() {
        val full = "never:danger-full-access"
        assertEquals(full, menuPermissionModes("codex", full).last())
        assertTrue(startOnly("codex", full))
        assertEquals("full access 只能在开会话时选（新建会话里的权限）", startOnlyHint("codex", full))
        assertFalse(startOnly("codex", "on-request:read-only"))
        assertEquals(emptyList<String>(), menuPermissionModes("pi", ""))
    }
}
