import Foundation
import Testing
@testable import Bonfire

struct EnvCapsTests {
    private func env(_ id: String, host: String = "", caps: [String] = []) -> Bonfire_V1_Env {
        .with { $0.machineID = "my-mac"; $0.envID = id; $0.hostKind = host; $0.caps = caps }
    }

    @Test func herdrAndOlderDaemonsDoEverything() {
        #expect(EnvCaps(env("native", host: "herdr")) == .all)
        #expect(EnvCaps(env("wsl:Ubuntu")) == .all)
        #expect(EnvCaps(nil) == .all)
    }

    @Test func aPluginDoesWhatItSays() {
        let c = EnvCaps(env("plugin:echo", host: "echo", caps: ["start", "send", "interrupt"]))
        #expect(c.start && c.send && c.interrupt)
        #expect(!(c.herdr || c.end || c.terminal || c.options || c.files || c.commands || c.focus))
        // Asleep, or saying nothing: only to read.
        let asleep = EnvCaps(env("plugin:echo", host: "plugin"))
        #expect(!(asleep.start || asleep.send || asleep.interrupt))
    }

    @Test func aPluginsClaudeHasOnlyTheActionsItSays() {
        let s = SessionSummary.with {
            $0.ref = .with { $0.machineID = "my-mac"; $0.envID = "plugin:acme"; $0.sessionID = "acme:c1" }
            $0.agent = "claude"
        }
        var herdr = s
        herdr.ref.envID = "native"
        var f = Fleet()
        f.envs["my-mac/plugin:acme"] = env("plugin:acme", host: "acme", caps: ["send"])
        f.envs["my-mac/native"] = env("native", host: "herdr")
        #expect(f.actions(s).isEmpty)
        #expect(f.actions(herdr).contains("rewind"))
        #expect(f.caps(s).send && !f.caps(s).terminal)
        #expect(f.caps(herdr).terminal)
        f.envs["my-mac/plugin:acme"]?.agents = [.with { $0.kind = "claude"; $0.actions = ["queue.withdraw"] }]
        #expect(f.actions(s) == ["queue.withdraw"])
    }
}
