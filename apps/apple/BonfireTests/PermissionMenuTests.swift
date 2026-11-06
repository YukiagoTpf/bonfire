import Testing
@testable import Bonfire

/// The control bar's permission menu (docs/features.md §3.10).
struct PermissionMenuTests {
    @Test func bypassIsListedOnlyWhileTheSessionIsInIt() {
        let switched = ["default", "acceptEdits", "plan", "auto"]
        #expect(permissionMenu("claude", current: "plan") == switched)
        #expect(!startOnly("claude", "plan"))
        // A team's session starts in bypass: ticked, with the note, not to switch to.
        #expect(permissionMenu("claude", current: "bypassPermissions") == switched + ["bypassPermissions"])
        #expect(startOnly("claude", "bypassPermissions"))
        // A mode the app does not know is not added.
        #expect(permissionMenu("claude", current: "dontAsk") == switched)
    }

    @Test func codexFullAccessToo() {
        let full = "never:danger-full-access"
        #expect(permissionMenu("codex", current: full).last == full)
        #expect(startOnly("codex", full))
        #expect(!startOnly("codex", "on-request:read-only"))
        #expect(permissionMenu("pi", current: "") == [])
    }
}
