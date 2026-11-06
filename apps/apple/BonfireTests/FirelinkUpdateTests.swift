import Foundation
import Testing
@testable import Bonfire

/// A newer firelink on a hub (docs/protocol.md §3.6).
struct FirelinkUpdateTests {
    private func update(_ version: String, _ build: Int64) -> Bonfire_V1_HubUpdate {
        .with { $0.version = version; $0.build = build }
    }

    @Test func anOwnerSeesANewerBuild() {
        let u = FirelinkUpdate.shown(update("v0.3.0-12-gabc1234", 512), role: "owner")
        #expect(u == FirelinkUpdate(update("v0.3.0-12-gabc1234", 512)))
        #expect(u?.build == 512)
    }

    @Test func buildZeroIsNone() {
        // An event after the hub was updated: nothing newer any more.
        #expect(FirelinkUpdate.shown(update("", 0), role: "owner") == nil)
        // A hello without the field.
        #expect(FirelinkUpdate.shown(nil, role: "owner") == nil)
    }

    @Test func onlyOwnersSeeIt() {
        #expect(FirelinkUpdate.shown(update("v0.3.0", 512), role: "limited") == nil)
        #expect(FirelinkUpdate.shown(update("v0.3.0", 512), role: "") == nil)
    }

    @Test func theWelcomeCarriesIt() throws {
        let w = Bonfire_V1_Welcome.with { $0.hubName = "home"; $0.update = update("v0.3.0", 512) }
        let back = try Bonfire_V1_Welcome(serializedBytes: try w.serializedBytes() as Data)
        #expect(back.hasUpdate)
        #expect(FirelinkUpdate.shown(back.hasUpdate ? back.update : nil, role: "owner")?.build == 512)
        #expect(!Bonfire_V1_Welcome().hasUpdate)
    }

    @Test func theEventComesAsItsOwnBody() throws {
        let ev = Bonfire_V1_Envelope.with { $0.hubUpdate = update("v0.3.0", 512) }
        let back = try Bonfire_V1_Envelope(serializedBytes: try ev.serializedBytes() as Data)
        guard case .hubUpdate(let u) = back.body else {
            Issue.record("not a hub update: \(String(describing: back.body))")
            return
        }
        #expect(u.build == 512)
    }

    @Test func theLineNamesTheHubOnlyWhenThereAreSeveral() throws {
        let u = try #require(FirelinkUpdate(update("v0.3.0-12-gabc1234", 512)))
        #expect(u.line() == "v0.3.0-12-gabc1234（build 512）")
        #expect(u.line(hub: "home") == "home · v0.3.0-12-gabc1234（build 512）")
        // A release without a version name still says its build.
        let bare = try #require(FirelinkUpdate(update("", 513)))
        #expect(bare.line() == "build 513")
    }
}
