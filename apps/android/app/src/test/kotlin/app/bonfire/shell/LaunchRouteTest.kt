package app.bonfire.shell

import app.bonfire.data.HubAccount
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class LaunchRouteTest {
    @Test fun onlyFreshLaunchConsumesTheInitialIntent() {
        assertTrue(ShellPolicy.shouldHandleLaunchIntent(restoring = false, launchedFromHistory = false))
        assertFalse(ShellPolicy.shouldHandleLaunchIntent(restoring = true, launchedFromHistory = false))
        assertFalse(ShellPolicy.shouldHandleLaunchIntent(restoring = false, launchedFromHistory = true))
        assertFalse(ShellPolicy.shouldHandleLaunchIntent(restoring = true, launchedFromHistory = true))
    }

    @Test fun kindleForAlreadyPairedAddressSelectsTheExistingSpace() {
        val paired = HubAccount("https://hub.example.com", "existing", "Hub", "device", "owner", "test-token")
        val other = paired.copy(url = "https://hub.example.com:8443", hubId = "other")
        val link = "bonfire://kindle?hub=https%3A%2F%2FHUB.EXAMPLE.COM%3A443%2F&code=used-code"
        val route = checkNotNull(ShellRoute.parse(link))
        assertEquals("existing", route.pairedKindleHub(listOf(other, paired)))
        assertNull(route.pairedKindleHub(listOf(other)))
        assertNull(ShellRoute.parse("bonfire://home")?.pairedKindleHub(listOf(paired)))
    }
}
