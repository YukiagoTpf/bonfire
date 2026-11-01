package app.bonfire.data

import android.content.Context
import androidx.core.content.edit

/**
 * What is typed in a session's box and not sent yet, by hub and session.
 * Kept on the phone, so leaving the page, losing the hub or the app being
 * killed does not lose it; sending clears it (docs/ui-polish.md §4, F9).
 */
class Drafts(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences("drafts", Context.MODE_PRIVATE)

    fun text(hub: String, session: String): String = prefs.getString("$hub|$session", null) ?: ""

    fun save(text: String, hub: String, session: String) {
        val k = "$hub|$session"
        if ((prefs.getString(k, null) ?: "") == text) return
        prefs.edit { if (text.isEmpty()) remove(k) else putString(k, text) }
    }

    /** Drops a hub's drafts (the hub was removed). */
    fun forget(hub: String) {
        prefs.edit { prefs.all.keys.filter { it.startsWith("$hub|") }.forEach(::remove) }
    }
}
