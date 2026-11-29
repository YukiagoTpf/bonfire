import Foundation
import Testing
import UserNotifications
@testable import Bonfire

struct PushTests {
    private let card: [String: String] = [
        "kind": "needs_you", "hub": "h1", "session": "my-mac/native/claude:abc", "machine": "my-mac", "agent": "claude",
        "ix": "ix1", "ix_kind": "dialog",
        "options": #"[{"key":"o1","label":"No, exit"},{"key":"o2","label":"Yes (Recommended)"}]"#,
    ]

    @Test func wordsCardsAndTurns() {
        let c = UNMutableNotificationContent()
        PushContent.dress(c, card)
        #expect(c.subtitle == "Claude 等你选择 · my-mac")

        let t = UNMutableNotificationContent()
        PushContent.dress(t, ["kind": "turn_done", "machine": "my-mac", "duration_ms": "257000"])
        #expect(t.subtitle == "做完了，用了 4 分 17 秒 · my-mac")
    }

    @Test func buttonsFromOptions() {
        let cat = PushContent.cardCategory(card)
        #expect(cat?.identifier == "ix:ix1")
        #expect(cat?.actions.map(\.identifier) == ["o:o1", "o:o2"])
        #expect(cat?.actions.map(\.title) == ["No, exit", "Yes（推荐）"])
        #expect(PushContent.label(card, action: "o:o2") == "Yes（推荐）")

        // Permissions have a fixed category; plans have no buttons.
        #expect(PushContent.cardCategory(["ix": "ix2", "ix_kind": "permission"]) == nil)
        #expect(PushContent.options(["ix_kind": "permission"]).map(\.key) == ["allow", "deny"])
        #expect(PushContent.options(["ix_kind": "plan"]).isEmpty)
        let fixed = Dictionary(uniqueKeysWithValues: PushContent.fixedCategories.map { ($0.identifier, $0.actions.map(\.title)) })
        #expect(fixed["permission"] == ["允许", "拒绝"])
    }

    /// A card that cannot be allowed just once has no buttons at all.
    @Test func permissionOpenHasNoButtons() {
        #expect(PushContent.options(["ix_kind": "permission_open"]).isEmpty)
        #expect(PushContent.cardCategory(["ix": "ix4", "ix_kind": "permission_open"]) == nil)
        let c = UNMutableNotificationContent()
        PushContent.dress(c, ["kind": "needs_you", "ix_kind": "permission_open", "agent": "claude", "machine": "my-mac"])
        #expect(c.subtitle == "Claude 请求授权 · my-mac")
    }

    /// What cannot be undone has no allow button on a notification.
    @Test func destructivePermissionOnlyDenies() {
        #expect(PushContent.options(["ix_kind": "permission_destructive"]).map(\.key) == ["deny"])
        #expect(PushContent.cardCategory(["ix": "ix3", "ix_kind": "permission_destructive"]) == nil)
        let fixed = Dictionary(uniqueKeysWithValues: PushContent.fixedCategories.map { ($0.identifier, $0.actions.map(\.identifier)) })
        #expect(fixed["permission_destructive"] == ["o:deny"])
        let c = UNMutableNotificationContent()
        PushContent.dress(c, ["kind": "needs_you", "ix_kind": "permission_destructive", "agent": "claude", "machine": "my-mac"])
        #expect(c.subtitle == "Claude 请求授权，改不回来 · my-mac")
    }
}
