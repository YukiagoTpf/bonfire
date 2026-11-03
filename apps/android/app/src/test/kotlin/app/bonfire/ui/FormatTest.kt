package app.bonfire.ui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class FormatTest {
    @Test
    fun stateCountsUseTheStatesWords() {
        // docs/ui-guidelines.md 11.8: the same words as the states, in the same order.
        assertEquals("1 个需要你 · 2 个工作中 · 1 个完成未看", stateCounts(1, 2, 1))
        assertEquals("3 个工作中", stateCounts(0, 3, 0))
        assertEquals("2 个需要你 · 5 个完成未看", stateCounts(2, 0, 5))
        assertEquals("", stateCounts(0, 0, 0))
    }

    @Test
    fun rowsStackTheirTimeAtAccessibilitySizes() {
        // docs/ui-guidelines.md 3.5: from a font scale of 1.5 (Android's 200 % is 2.0).
        assertFalse(stacksRowMeta(1f))
        assertFalse(stacksRowMeta(1.3f))
        assertTrue(stacksRowMeta(1.5f))
        assertTrue(stacksRowMeta(2f))
    }
}
