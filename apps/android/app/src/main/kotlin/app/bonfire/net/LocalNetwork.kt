package app.bonfire.net

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build

/**
 * Android 17 asks before an app reaches addresses in the local network,
 * where a company's or a home hub may sit (docs/architecture.md §11.1).
 */
object LocalNetwork {
    const val PERMISSION = Manifest.permission.ACCESS_LOCAL_NETWORK

    /** Whether reaching this hub needs the permission, not granted yet. */
    fun missing(context: Context, url: String, pin: String): Boolean =
        Build.VERSION.SDK_INT >= 37 && context.checkSelfPermission(PERMISSION) != PackageManager.PERMISSION_GRANTED &&
            (pin.isNotEmpty() || private(url))

    /** A self-signed hub is in a private network; so is one at a private address. */
    private fun private(url: String): Boolean {
        val host = Uri.parse(url).host ?: return false
        val p = host.split('.').mapNotNull { it.toIntOrNull() }
        if (p.size == 4) {
            return p[0] == 10 || (p[0] == 172 && p[1] in 16..31) || (p[0] == 192 && p[1] == 168) ||
                (p[0] == 169 && p[1] == 254) || (p[0] == 100 && p[1] in 64..127)
        }
        val h = host.lowercase().trim('[', ']')
        return h.startsWith("fc") || h.startsWith("fd") || h.startsWith("fe80") || h.endsWith(".local") || h.endsWith(".lan")
    }
}
