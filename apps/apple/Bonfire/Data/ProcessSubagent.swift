import Foundation

/// An Agent call and its own lifecycle, which can continue past the parent's turn.
struct ProcessSubagent: Equatable {
    enum State: Equatable { case running, done, failed }

    let kind: String
    let task: String
    let children: [ProcessCall]
    let report: String
    let state: State
    let background: Bool
    let progress: String
    let toolUses: UInt32
    let totalTokens: UInt64
    let startedAtMs: Int64?
    let endedAtMs: Int64?

    var canExpand: Bool { !children.isEmpty || !report.trimmed.isEmpty }
    var time: String { processTime(processDuration(from: startedAtMs, to: endedAtMs)) }

    init(call: ProcessCall, task updates: [BackgroundTask] = [], children: [ProcessCall] = []) {
        let latest = updates.last
        let title = updates.reversed().lazy.map { $0.agentType.isEmpty ? $0.agentName : $0.agentType }
            .first(where: { !$0.isEmpty }) ?? "子 agent"
        let description = Self.inputDescription(call.input)
        kind = title
        task = description.isEmpty ? (call.summary == title ? "" : call.summary) : description
        self.children = children
        // Older records can still carry a launch receipt as the Agent result.
        let receipt = latest?.foreground == false && !call.failed && call.output.trimmed.hasPrefix("Async agent launched")
        let output = receipt ? "" : call.output
        let fallbackState: State = call.failed ? .failed : call.running ? .running : .done
        if call.failed || !output.trimmed.isEmpty {
            state = fallbackState
        } else {
            state = switch latest?.state {
            case "running": .running
            case "completed": .done
            case "failed", "stopped": .failed
            default: fallbackState
            }
        }
        report = output.trimmed.isEmpty && state != .running
            ? updates.last(where: { !$0.report.trimmed.isEmpty })?.report ?? ""
            : output
        background = latest?.foreground == false
        progress = state == .running && latest?.state == "running" ? latest?.progress.trimmed ?? "" : ""
        toolUses = updates.last(where: { $0.toolUses > 0 })?.toolUses ?? 0
        totalTokens = updates.last(where: { $0.totalTokens > 0 })?.totalTokens ?? 0
        startedAtMs = updates.last(where: { $0.startedAtMs > 0 })?.startedAtMs ?? call.startedAtMs
        endedAtMs = state == .running ? nil : updates.last(where: { $0.endedAtMs > 0 })?.endedAtMs ?? (receipt ? nil : call.endedAtMs)
    }

    private static func inputDescription(_ input: String) -> String {
        guard input.first == "{", let fields = try? JSONSerialization.jsonObject(with: Data(input.utf8)) as? [String: Any] else {
            return ""
        }
        let text = (fields["description"] as? String) ?? (fields["prompt"] as? String) ?? ""
        return text.prefix(while: { !$0.isNewline }).trimmingCharacters(in: .whitespaces)
    }
}
