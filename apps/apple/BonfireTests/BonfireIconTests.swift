import Testing
import UIKit
@testable import Bonfire

struct BonfireIconTests {
    @Test func registeredSymbolsExist() {
        #expect(BonfireIcon.worker.systemName == "hammer")
        for icon in BonfireIcon.allCases {
            #expect(UIImage(systemName: icon.systemName) != nil, "Missing SF Symbol: \(icon.systemName)")
        }
    }

    /// Every agent the web draws a logo for has its image here (design/agent-logos).
    @Test func agentLogosExist() {
        #expect(AgentLogo.ids == ["agy", "claude", "codex", "grok", "pi"])
        for id in AgentLogo.ids {
            #expect(UIImage(named: "agent-" + id) != nil, "Missing agent logo: agent-\(id)")
        }
    }
}
