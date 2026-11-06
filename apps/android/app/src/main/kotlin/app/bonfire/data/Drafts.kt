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

/**
 * What stays in the box once [sent] went: what was typed after it, or
 * nothing when the box holds the message as voice typing rewrote it
 * (punctuation, filler words) after the send took it (docs/ui-polish.md §4, F26).
 */
fun leftAfterSend(box: String, sent: String): String = when {
    box.startsWith(sent) -> box.removePrefix(sent)
    sameWords(box, sent) -> ""
    else -> box
}

/** Whether two texts say nearly the same, letters and digits only. */
fun sameWords(a: String, b: String): Boolean {
    val x = a.lowercase().filter { it.isLetterOrDigit() }
    val y = b.lowercase().filter { it.isLetterOrDigit() }
    if (x.isEmpty() || y.isEmpty()) return x.isEmpty() && y.isEmpty()
    if (x.length > 5000 || y.length > 5000 || 5 * minOf(x.length, y.length) < 4 * maxOf(x.length, y.length)) return false
    // Longest common subsequence, two rows.
    var prev = IntArray(y.length + 1)
    var row = IntArray(y.length + 1)
    for (c in x) {
        for (j in 1..y.length) row[j] = if (c == y[j - 1]) prev[j - 1] + 1 else maxOf(prev[j], row[j - 1])
        prev = row.also { row = prev }
    }
    return 10 * 2 * prev[y.length] >= 9 * (x.length + y.length)
}
