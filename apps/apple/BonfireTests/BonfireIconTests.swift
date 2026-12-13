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
}
