package app.bonfire.shell

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ActivityForegroundTest {
    @Test fun oldActivityStoppingDoesNotBackgroundItsReplacement() {
        val changes = mutableListOf<Boolean>()
        val state = ActivityForeground { changes += it }
        val oldActivity = Any()
        val newActivity = Any()
        assertFalse(state.foreground)

        state.setStarted(oldActivity, true)
        state.setStarted(newActivity, true)
        state.setStarted(oldActivity, false)
        assertTrue("The replacement activity is still started", state.foreground)
        assertEquals(listOf(true), changes)

        state.setStarted(newActivity, false)
        assertFalse(state.foreground)
        assertEquals(listOf(true, false), changes)
    }

    @Test fun repeatedCallbacksOnlyPublishActualTransitions() {
        val changes = mutableListOf<Boolean>()
        val state = ActivityForeground { changes += it }
        val activity = Any()

        state.setStarted(activity, false)
        state.setStarted(activity, true)
        state.setStarted(activity, true)
        state.setStarted(Any(), false)
        assertTrue(state.foreground)
        state.setStarted(activity, false)
        state.setStarted(activity, false)
        assertFalse(state.foreground)
        assertEquals(listOf(true, false), changes)

        state.setStarted(activity, true)
        assertTrue(state.foreground)
        assertEquals(listOf(true, false, true), changes)
    }
}
