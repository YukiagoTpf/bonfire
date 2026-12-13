import Foundation
import SwiftUI
import Testing
@testable import Bonfire

private final class AgentParityFixtureBundle {}

@MainActor
struct AgentParityTests {
    private func repoRootURL() -> URL {
        URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent() // BonfireTests
            .deletingLastPathComponent() // apple
            .deletingLastPathComponent() // apps
            .deletingLastPathComponent() // repo root
    }

    private func loadAgentUIFixture(resource: String, repoRelativePath: String) throws -> Data {
        let bundle = Bundle(for: AgentParityFixtureBundle.self)
        if let url = bundle.url(forResource: resource, withExtension: "json", subdirectory: "agent-ui") {
            return try Data(contentsOf: url)
        }
        return try Data(contentsOf: repoRootURL().appendingPathComponent(repoRelativePath))
    }

    private func toolKind(from wire: String) -> ToolKind {
        switch wire {
        case "run": .run
        case "read": .read
        case "search": .search
        case "web": .web
        case "edit": .edit
        case "agent": .agent
        case "tasks": .tasks
        default: .other
        }
    }

    private func decodeCalls(_ raw: [[String: Any]]) -> [ProcessCall] {
        raw.map { obj in
            ProcessCall(
                id: (obj["id"] as? String) ?? "",
                kind: toolKind(from: (obj["kind"] as? String) ?? "other"),
                summary: (obj["summary"] as? String) ?? "",
                added: (obj["added"] as? Int) ?? 0,
                removed: (obj["removed"] as? Int) ?? 0,
                failed: (obj["failed"] as? Bool) ?? false,
                startedAtMs: (obj["startedAt"] as? NSNumber)?.int64Value,
                endedAtMs: (obj["endedAt"] as? NSNumber)?.int64Value
            )
        }
    }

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

    @Test func sharedTurnVectors() throws {
        let data = try loadAgentUIFixture(resource: "turn-vectors", repoRelativePath: "testdata/agent-ui/turn-vectors.json")
        let vectors = try #require(JSONSerialization.jsonObject(with: data) as? [[String: Any]])
        #expect(vectors.count >= 5)

        for vector in vectors {
            let name = try #require(vector["name"] as? String)
            let durationMs = (vector["durationMs"] as? NSNumber)?.int64Value ?? 0
            let rawBlocks = try #require(vector["blocks"] as? [[String: Any]])
            let expected = try #require(vector["expected"] as? NSDictionary)

            let blocks: [ProcessBlock] = rawBlocks.compactMap { b in
                let kind = (b["kind"] as? String) ?? ""
                let id = (b["id"] as? String) ?? ""
                switch kind {
                case "thinking":
                    let seconds = (b["seconds"] as? NSNumber)?.int64Value ?? 0
                    return ProcessBlock(id: id, content: .thinking(.with {
                        $0.kind = .thinking
                        $0.startedAtMs = 1000
                        $0.endedAtMs = 1000 + seconds * 1000
                    }))
                case "tools":
                    let calls = decodeCalls((b["calls"] as? [[String: Any]]) ?? [])
                    return ProcessBlock(id: id, content: .tools(calls))
                case "subagent":
                    let subName = (b["name"] as? String) ?? ""
                    let stateStr = (b["state"] as? String) ?? "done"
                    let calls = decodeCalls((b["calls"] as? [[String: Any]]) ?? [])
                    let parent = ProcessCall(
                        id: id,
                        kind: .agent,
                        summary: subName,
                        failed: stateStr == "failed",
                        running: stateStr == "running"
                    )
                    let taskUpdates: [Bonfire_V1_BackgroundTask] = subName.isEmpty ? [] : [.with { $0.agentType = subName }]
                    return ProcessBlock(id: id, content: .subagent(ProcessSubagent(call: parent, task: taskUpdates, children: calls)))
                default:
                    return nil
                }
            }

            let summary = ProcessSummary(blocks: blocks, turnDurationMs: durationMs)
            let chipsJSON: [[String: Any]] = summary.chips.map { chip in
                var obj: [String: Any] = [
                    "kind": chip.kindKey,
                    "count": chip.count,
                    "label": chip.label,
                ]
                if chip.kind == .edit {
                    obj["added"] = chip.added
                    obj["removed"] = chip.removed
                }
                return obj
            }
            let rhythmJSON: [[String: Any]] = summary.rhythm.map { bar in
                var obj: [String: Any] = [
                    "id": bar.id,
                    "kind": bar.kind.rawValue,
                ]
                if let label = bar.label {
                    obj["label"] = label
                }
                return obj
            }
            let actual: NSDictionary = [
                "header": summary.header,
                "parts": summary.parts,
                "chips": chipsJSON,
                "rhythm": rhythmJSON,
                "failed": summary.failed,
                "ms": summary.durationMs,
            ]
            #expect(actual == expected, "\(name): \(actual)")
        }
    }

    @Test func toolSummaryFallbackBuildsChipsAndRhythm() {
        let step = Step.with {
            $0.kind = .tools
            $0.startedAtMs = 1000
            $0.endedAtMs = 5000
            $0.tools = [
                .with { $0.kind = .read; $0.count = 2 },
                .with { $0.kind = .edit; $0.count = 1 },
                .with { $0.kind = .run; $0.count = 2 },
            ]
        }
        let summary = ProcessSummary(blocks: [ProcessBlock(id: "s1", content: .toolSummary([step]))])
        #expect(summary.header == "已处理 4 秒")
        #expect(summary.chips.map(\.symbol) == [.readFile, .editFile, .terminal])
        #expect(summary.chips.map(\.count) == [2, 1, 2])
        #expect(summary.rhythm.map(\.kind) == [.read, .read, .edit, .run, .run])
    }
}
