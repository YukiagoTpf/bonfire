package app.bonfire.data

import android.content.Context
import androidx.core.content.edit

/**
 * What is typed in a session's box and not sent yet, by hub and session,
 * with when it was last edited. Kept on the phone, so leaving the page,
 * losing the hub or the app being killed does not lose it; sending clears
 * it (docs/ui-polish.md §4, F9). The hub keeps a copy for the other
 * devices; the latest edit wins (docs/architecture.md §8.6).
 */
class Drafts(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences("drafts", Context.MODE_PRIVATE)
    /** Unix milliseconds; missing for drafts kept before the hub had them. */
    private val times = context.applicationContext.getSharedPreferences("draft-times", Context.MODE_PRIVATE)

    fun text(hub: String, session: String): String = prefs.getString("$hub|$session", null) ?: ""

    /** When the draft was last edited, here or on another device; 0 if never. */
    fun editedAt(hub: String, session: String): Long = times.getLong("$hub|$session", 0)

    fun save(text: String, at: Long, hub: String, session: String) {
        val k = "$hub|$session"
        prefs.edit { if (text.isEmpty()) remove(k) else putString(k, text) }
        times.edit { putLong(k, at) }
    }

    /** The sessions of a hub that have a draft or a time. */
    fun sessions(hub: String): Set<String> =
        (prefs.all.keys + times.all.keys).filter { it.startsWith("$hub|") }.map { it.removePrefix("$hub|") }.toSet()

    /** Drops a hub's drafts (the hub was removed). */
    fun forget(hub: String) {
        prefs.edit { prefs.all.keys.filter { it.startsWith("$hub|") }.forEach(::remove) }
        times.edit { times.all.keys.filter { it.startsWith("$hub|") }.forEach(::remove) }
    }
}
