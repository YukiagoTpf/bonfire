import Foundation

extension SessionSummary {
    /// Ended session whose worktree is waiting for the user's keep/delete choice
    /// (docs/protocol.md §5.12).
    var needsWorktreeDecision: Bool {
        hostStatus == .notRunning && hasWorktree && worktree.state == .ask
    }

    /// Ended session whose worktree was kept and can still be deleted from the ⋯ menu.
    var hasKeptWorktree: Bool {
        hostStatus == .notRunning && hasWorktree && worktree.state == .kept
    }
}

/// Pure rules for post-session worktree resolution (`ResolveWorktree`, docs/protocol.md §5.12).
enum WorktreeRules {
    static let needYouQuestion = "worktree 留着还是删？"
    static let cardTitle = "worktree 留着还是删掉？"
    static let keepButtonTitle = "留着"
    static let deleteButtonTitle = "删掉"
    static let menuDeleteTitle = "删掉 worktree"
    static let confirmDeleteTitle = "删掉这个 worktree？"
    static let confirmForceButtonTitle = "仍然删掉"

    /// Shows the in-session keep/delete card when the session ended with `worktree.state == .ask`
    /// on a hub where this owner has `user_leaders`.
    static func canShowAskCard(session: SessionSummary?, hasUserLeaders: Bool) -> Bool {
        guard hasUserLeaders, let session else { return false }
        return session.needsWorktreeDecision
    }

    /// Shows 「删掉 worktree」 in the session's ⋯ menu when the session ended with `worktree.state == .kept`
    /// on a hub where this owner has `user_leaders`.
    static func canShowDeleteMenuItem(session: SessionSummary?, hasUserLeaders: Bool) -> Bool {
        guard hasUserLeaders, let session else { return false }
        return session.hasKeptWorktree
    }

    /// Compact path display for the worktree card: relative to `repoRoot` (prefixed with repo folder name),
    /// else `~`-shortened or trailing path components.
    static func shortPath(_ wt: Bonfire_V1_SessionWorktree, home: String = "") -> String {
        let dir = ProjectRemoval.stripTrailingSeparator(wt.dir)
        guard !dir.isEmpty else { return "" }
        let root = ProjectRemoval.stripTrailingSeparator(wt.repoRoot)
        if !root.isEmpty && ProjectRemoval.isSubpath(dir, root: root) && dir != root {
            let repoName = root.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last.map(String.init) ?? ""
            let dropped = dir.dropFirst(root.count)
            let rel = dropped.hasPrefix("/") || dropped.hasPrefix("\\") ? String(dropped.dropFirst()) : String(dropped)
            if !repoName.isEmpty && !rel.isEmpty {
                return "\(repoName)/\(rel)"
            }
        }
        if !home.isEmpty {
            let tilde = AddProjectDisplay.tildePath(dir, home: home)
            if tilde != dir { return tilde }
        }
        let parts = dir.split(whereSeparator: { $0 == "/" || $0 == "\\" }).map(String.init)
        if parts.count > 4 {
            return "…/" + parts.suffix(4).joined(separator: "/")
        }
        return dir
    }

    /// Builds a `ResolveWorktree` envelope. `force` must only be true after the user
    /// explicitly confirmed loss from a `done == false` `WorktreeResult` (docs/protocol.md §5.12).
    static func resolveEnvelope(
        session: SessionRef,
        action: Bonfire_V1_WorktreeAction,
        force: Bool = false
    ) -> Envelope {
        Envelope.with {
            $0.resolveWorktree = .with {
                $0.session = session
                $0.action = action
                $0.force = action == .delete ? force : false
            }
        }
    }

    /// Exact loss warning message for the confirmation alert when DELETE returns `done == false`.
    static func lossWarning(uncommittedFiles: UInt32, unmergedCommits: UInt32, base: String) -> String {
        let baseName = base.trimmingCharacters(in: .whitespacesAndNewlines)
        let target = baseName.isEmpty ? "原分支" : baseName
        var parts: [String] = []
        if uncommittedFiles > 0 {
            parts.append("有 \(uncommittedFiles) 个文件没提交")
        }
        if unmergedCommits > 0 {
            parts.append(parts.isEmpty ? "有 \(unmergedCommits) 个提交没合进 \(target)" : "\(unmergedCommits) 个提交没合进 \(target)")
        }
        if parts.isEmpty {
            return "这个 worktree 里还有未保存的改动，删掉就没了"
        }
        return parts.joined(separator: "、") + "，删掉就没了"
    }

    static func lossWarning(result: Bonfire_V1_WorktreeResult, base: String) -> String {
        lossWarning(
            uncommittedFiles: result.uncommittedFiles,
            unmergedCommits: result.unmergedCommits,
            base: base
        )
    }

    /// Maps `ResolveWorktree` errors per ui-guidelines 5.4.
    static func errorMessage(_ error: Error, action: Bonfire_V1_WorktreeAction) -> String {
        let prefix = action == .keep ? "没保留成" : "没删掉"
        guard let e = error as? HubError else {
            return "\(prefix)：\(plainReason(error) ?? "再试一次")"
        }
        if e.inFlight || e.code == "timeout" {
            return action == .keep ? "可能已经保留了，请刷新看看" : "可能已经删掉了，请刷新看看"
        }
        switch e.code {
        case "busy":
            return "\(prefix)：会话还在跑，结束后才能处理 worktree"
        case "env_offline":
            return "\(prefix)：这台电脑现在不在线"
        case "forbidden":
            return "\(prefix)：这个目录不是 Bonfire 建的 worktree，或当前设备无权操作"
        case "unsupported":
            return "\(prefix)：Firelink 或这台电脑暂不支持处理 worktree"
        case "disconnected":
            return "\(prefix)：没连上 Firelink"
        default:
            let reason = plainReason(e) ?? (e.message.isEmpty ? e.code : e.message)
            return "\(prefix)：\(reason)"
        }
    }
}
