package app.bonfire.data

import bonfire.v1.Env

/**
 * What the phone may ask of an environment (docs/protocol.md §11.11). herdr
 * does everything, and so does an environment that does not say what its
 * host is (an older daemon). Any other host, a plugin's, does only what it
 * lists in Env.caps; none listed, its sessions are only to read. Answering
 * cards is not among these: a card waiting can be answered.
 */
data class EnvCaps(
    /** Sessions run in herdr: a pane, a terminal, the agent's own resume command. */
    val herdr: Boolean,
    val start: Boolean,
    val send: Boolean,
    val interrupt: Boolean,
    val end: Boolean,
    val terminal: Boolean,
    val options: Boolean,
    val files: Boolean,
    val commands: Boolean,
    val focus: Boolean,
) {
    companion object {
        val ALL = EnvCaps(true, true, true, true, true, true, true, true, true, true)

        fun of(e: Env?): EnvCaps {
            if (e == null || e.host_kind.isEmpty() || e.host_kind == "herdr") return ALL
            val c = e.caps.toSet()
            return EnvCaps(
                herdr = false, start = "start" in c, send = "send" in c, interrupt = "interrupt" in c, end = "end" in c,
                terminal = "terminal" in c, options = "options" in c, files = "files" in c, commands = "commands" in c,
                focus = "focus" in c,
            )
        }
    }
}
