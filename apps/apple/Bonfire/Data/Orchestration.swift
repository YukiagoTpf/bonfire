import Foundation

// SessionModel keeps the typed notices on Turn, including unknown outcomes.
extension Turn {
    var launchedWorkerKeys: [String] { launchedWorkers.map(\.key) }
    var wakeWorkerKeys: [String] { workerNotices.filter(\.hasWorker).map(\.worker.key) }
}

extension HubTask {
    var leaderKeys: [String] {
        if !leaderSessionIds.isEmpty { return leaderSessionIds }
        return leaderSessionID.isEmpty ? [] : [leaderSessionID]
    }
}

extension Hub {
    var hasTaskGroups: Bool {
        guard account.role == "owner" else { return false }
        #if DEBUG
        if demo {
            if ProcessInfo.processInfo.environment["BONFIRE_DEMO_NO_TASK_GROUPS"] == "1" { return false }
            return demoTeams && !debugOffline
        }
        #endif
        guard case .online(let welcome) = link.status else { return false }
        return welcome.capabilities.contains("task_groups")
    }

    func startLeader(in taskID: String, request: Bonfire_V1_StartSession) async throws -> Bonfire_V1_SessionSummary {
        #if DEBUG
        if demo {
            guard hasUserLeaders && hasTaskGroups else { throw HubError(code: "unsupported", message: "task_groups") }
            guard !taskID.isEmpty, request.resumeAgentSessionID.isEmpty else {
                throw HubError(code: "invalid", message: "task_id")
            }
            return demoStartLeader(in: taskID, request: request)
        }
        #endif
        return try await Self.startLeader(in: taskID, request: request, supported: hasUserLeaders && hasTaskGroups) { [link] body, timeout in
            try await link.call(body, timeout: timeout)
        }
    }

    static func startLeader(
        in taskID: String, request: Bonfire_V1_StartSession, supported: Bool,
        send: (Envelope, Duration) async throws -> Envelope
    ) async throws -> Bonfire_V1_SessionSummary {
        guard supported else { throw HubError(code: "unsupported", message: "task_groups") }
        guard !taskID.isEmpty, request.resumeAgentSessionID.isEmpty else {
            throw HubError(code: "invalid", message: "task_id")
        }
        var start = request
        start.role = .leader
        start.taskID = taskID
        start.parentSessionID = ""
        start.parentPaneID = ""
        start.deferFirstMessage = false
        start.effectID = ""
        if start.requestID.isEmpty { start.requestID = UUID().uuidString }
        let reply = try await send(.with { $0.startSession = start }, start.hasWorktree ? .seconds(150) : .seconds(60))
        guard case .sessionSummary(let summary) = reply.body else {
            throw HubError(code: "internal", message: "session_summary", inFlight: true)
        }
        return summary
    }

    func finish(_ request: Bonfire_V1_Finish) async throws -> [SessionRef] {
        #if DEBUG
        if demo {
            guard hasTaskGroups else { throw HubError(code: "unsupported", message: "task_groups") }
            guard request.hasSession == request.taskID.isEmpty, !request.requestID.isEmpty else {
                throw HubError(code: "invalid", message: "finish")
            }
            return demoFinish(request)
        }
        #endif
        return try await Self.finish(request, supported: hasTaskGroups) { [link] body, timeout in
            try await link.call(body, timeout: timeout)
        }
    }

    static func finish(
        _ request: Bonfire_V1_Finish, supported: Bool,
        send: (Envelope, Duration) async throws -> Envelope
    ) async throws -> [SessionRef] {
        guard supported else { throw HubError(code: "unsupported", message: "task_groups") }
        guard request.hasSession == request.taskID.isEmpty, !request.requestID.isEmpty else {
            throw HubError(code: "invalid", message: "finish")
        }
        let reply = try await send(.with { $0.finish = request }, .seconds(60))
        guard case .finishResult(let result) = reply.body else {
            throw HubError(code: "internal", message: "finish_result", inFlight: true)
        }
        return result.running
    }
}
