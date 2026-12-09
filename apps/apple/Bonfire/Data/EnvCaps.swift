import Foundation

/// What the phone may ask of an environment (docs/protocol.md §11.11). herdr
/// does everything, and so does an environment that does not say what its
/// host is (an older daemon). Any other host, a plugin's, does only what it
/// lists in Env.caps; none listed, its sessions are only to read. Answering
/// cards is not among these: a card waiting can be answered.
struct EnvCaps: Equatable {
    /// Sessions run in herdr: a pane, a terminal, the agent's own resume command.
    var herdr = true
    var start = true
    var send = true
    var interrupt = true
    var end = true
    var terminal = true
    var options = true
    var files = true
    var commands = true
    var focus = true
    /// Opt-in environment capability `worktrees` (docs/protocol.md §2.3, §5.12).
    /// Never assumed true even for herdr or legacy daemons.
    var worktrees = false

    static let all = EnvCaps()

    init() {}

    init(_ e: Bonfire_V1_Env?) {
        worktrees = e?.caps.contains("worktrees") == true
        guard let e, !e.hostKind.isEmpty, e.hostKind != "herdr" else { return }
        let c = Set(e.caps)
        herdr = false
        start = c.contains("start")
        send = c.contains("send")
        interrupt = c.contains("interrupt")
        end = c.contains("end")
        terminal = c.contains("terminal")
        options = c.contains("options")
        files = c.contains("files")
        commands = c.contains("commands")
        focus = c.contains("focus")
    }
}

extension Fleet {
    /// What the phone may ask of where a session runs (docs/protocol.md §11.11).
    func caps(_ s: SessionSummary) -> EnvCaps {
        var caps = EnvCaps(envs[s.ref.machineID + "/" + s.ref.envID])
        if caps.herdr && s.agent == "agy" {
            caps.options = false
            caps.commands = false
        }
        return caps
    }
}
