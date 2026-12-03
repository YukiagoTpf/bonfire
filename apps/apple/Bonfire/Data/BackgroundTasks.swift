import Foundation

typealias BackgroundTask = Bonfire_V1_BackgroundTask

enum BackgroundTasks {
    static let lingerSeconds: TimeInterval = 5

    static func isRunning(_ task: BackgroundTask, hostStatus: Bonfire_V1_HostStatus) -> Bool {
        hostStatus != .notRunning && task.state == "running"
    }

    static func runningCount(_ tasks: [BackgroundTask], hostStatus: Bonfire_V1_HostStatus) -> Int {
        tasks.count { isRunning($0, hostStatus: hostStatus) }
    }

    static func history(_ tasks: [BackgroundTask], hostStatus: Bonfire_V1_HostStatus)
        -> (running: [BackgroundTask], finished: [BackgroundTask], moreCount: Int)
    {
        let limit = 20
        let running = tasks.filter { isRunning($0, hostStatus: hostStatus) }
        let finished = tasks.reversed()
            .filter { !isRunning($0, hostStatus: hostStatus) }
            .sorted { historyTime($0) > historyTime($1) }
        return (Array(running.reversed()), Array(finished.prefix(limit)), max(0, finished.count - limit))
    }

    static func chipVisible(
        tasks: [BackgroundTask], hostStatus: Bonfire_V1_HostStatus, now: Date, popoverOpen: Bool, lastRunningEnd: Date?
    ) -> Bool {
        if popoverOpen || tasks.contains(where: { isRunning($0, hostStatus: hostStatus) }) { return true }
        guard let lastRunningEnd else { return false }
        let elapsed = now.timeIntervalSince(lastRunningEnd)
        return elapsed >= 0 && elapsed < lingerSeconds
    }

    private static func historyTime(_ task: BackgroundTask) -> Int64 {
        task.endedAtMs > 0 ? task.endedAtMs : task.startedAtMs
    }
}

extension Fleet {
    func supportsBackgroundTasks(_ session: SessionSummary) -> Bool {
        let env = envs[session.ref.machineID + "/" + session.ref.envID]
        guard let agent = env?.agents.first(where: { $0.kind == session.agent }), agent.hasCaps else {
            // Older daemons can report tasks without advertising AgentCaps.
            return true
        }
        return agent.caps.backgroundTasks
    }
}
