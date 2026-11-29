package app.bonfire.push

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** Notification buttons (docs/protocol.md §13.3). */
class NotifierTest {
    @Test
    fun destructivePermissionHasNoAllowButton() {
        assertEquals(listOf("allow", "deny"), Notifier.options("permission", null).map { it.first })
        assertEquals(listOf("deny"), Notifier.options("permission_destructive", null).map { it.first })
        assertEquals(emptyList<String>(), Notifier.options("permission_open", null).map { it.first })
        assertNull(CardAnswer("h", "s", "ix", "permission_open", "allow", "允许", "", "t").resolution(null))
        val a = CardAnswer("h", "m/native/claude:a", "ix1", "permission_destructive", "allow", "允许", "", "t")
        assertNull(a.resolution(null))
        assertEquals(false, a.copy(key = "deny").resolution(null)?.permission?.allow)
        assertEquals(true, a.copy(kind = "permission").resolution(null)?.permission?.allow)
    }
}
