package app.bonfire.ui.theme

import org.junit.Assert.assertEquals
import org.junit.Test

class MeterTest {
    @Test
    fun meterWarnsFrom80AndAlarmsFrom95() {
        // docs/ui-guidelines.md 4.1: plain below 80 %, warning from 80 %, danger from 95 %.
        assertEquals(MeterLevel.NORMAL, meterLevel(0f))
        assertEquals(MeterLevel.NORMAL, meterLevel(0.79f))
        assertEquals(MeterLevel.WARNING, meterLevel(0.80f))
        assertEquals(MeterLevel.WARNING, meterLevel(0.94f))
        assertEquals(MeterLevel.DANGER, meterLevel(0.95f))
        assertEquals(MeterLevel.DANGER, meterLevel(1f))
    }
}
