package app.bonfire.push

import app.bonfire.data.NotificationRoute
import app.bonfire.data.Spaces
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** Notification buttons and space_waiting payloads (docs/protocol.md §11.7, §13.3). */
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

    @Test
    fun spaceWaitingUsesHubNameVerbatimTextAndSpaceLinkOnly() {
        val payload = mapOf(
            "v" to "1",
            "kind" to "space_waiting",
            "hub" to "work",
            "hub_name" to "公司",
            "title" to "ignored-title",
            "text" to "有 3 件事要你回答",
            "waiting" to "3",
            "link" to "bonfire://space/work",
            // Even if stray session/machine keys are present, space_waiting carries no session content.
            "session" to "m1/native/secret-session",
            "machine" to "secret-box",
        )
        val parsed = Notifier.spaceWaitingContent(payload)!!
        assertEquals("work", parsed.hubId)
        assertEquals("公司", parsed.title)
        assertEquals("有 3 件事要你回答", parsed.text)
        assertEquals("bonfire://space/work", parsed.link)
        assertEquals(NotificationRoute(hubId = "work", spaceOnly = true), Spaces.parseNotificationRoute(parsed.link))

        // Tapping a notification carrying hub_id switches to that space with no warp destination.
        val missingLink = Notifier.spaceWaitingContent(mapOf("kind" to "space_waiting", "hub_id" to "lab", "hub_name" to "实验室", "waiting" to "1", "text" to "有 1 件事要你回答"))!!
        assertEquals("bonfire://space/lab", missingLink.link)
        assertEquals(NotificationRoute(hubId = "lab", spaceOnly = true), Spaces.parseNotificationRoute(missingLink.link))

        // Zero waiting suppresses the notification.
        assertNull(Notifier.spaceWaitingContent(payload + ("waiting" to "0")))
    }
}
