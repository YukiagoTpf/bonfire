package app.bonfire.net

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class CertPinTest {
    @Test
    fun pinsByTheCertificateBytes() {
        // The same as firelink and the iPhone app compute.
        assertEquals("sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", CertPin.of("abc".toByteArray()))
    }

    @Test
    fun knowsAPin() {
        assertTrue(CertPin.valid("sha256:" + "ab".repeat(32)))
        assertFalse(CertPin.valid("sha256:12"))
        assertFalse(CertPin.valid("md5:" + "ab".repeat(32)))
        assertFalse(CertPin.valid("sha256:" + "AB".repeat(32)))
    }
}
