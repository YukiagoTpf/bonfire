import SwiftUI
import Testing
@testable import Bonfire

@MainActor
struct AgentParityTests {
    @Test func rhythmHeightsAndLabelsMatchWebSpec() {
        #expect(RhythmKind.think.height(for: .sm) == 4)
        #expect(RhythmKind.read.height(for: .sm) == 8)
        #expect(RhythmKind.run.height(for: .sm) == 10)
        #expect(RhythmKind.edit.height(for: .sm) == 14)
        #expect(RhythmKind.error.height(for: .sm) == 14)

        #expect(RhythmKind.think.height(for: .lg) == 6)
        #expect(RhythmKind.read.height(for: .lg) == 10)
        #expect(RhythmKind.run.height(for: .lg) == 16)
        #expect(RhythmKind.edit.height(for: .lg) == 20)
        #expect(RhythmKind.error.height(for: .lg) == 20)

        #expect(RhythmKind.think.defaultLabel == "思考")
        #expect(RhythmKind.read.defaultLabel == "读文件")
        #expect(RhythmKind.run.defaultLabel == "跑命令")
        #expect(RhythmKind.edit.defaultLabel == "改文件")
        #expect(RhythmKind.error.defaultLabel == "失败")

        #expect(RhythmBar(id: "b1", kind: .run).displayLabel == "跑命令")
        #expect(RhythmBar(id: "b2", kind: .run, label: "go test").displayLabel == "go test")
        #expect(RhythmBar(id: "b3", kind: .edit, label: "   ").displayLabel == "改文件")
        #expect(RhythmKind.error.fillColor(live: true) == Color.ember)
        #expect(RhythmKind.error.fillColor(live: false) == Color.danger)
    }
}
