import Foundation

// Platform-neutral session model / effort / permission rules aligned with
// apps/web/src/screens/session/ModelPill.tsx, apps/web/src/net/mapping.ts,
// apps/web/src/model/words.ts, and docs/design-system.md §6.

struct SessionAgentOptionsCaps: Equatable {
    let liveModelSwitch: Bool
    let liveEffortSwitch: Bool
    let livePermissionSwitch: Bool
    let permissionModes: [String]

    /// Mirrors `capsOf` / `fromAgentCaps` / `legacyCaps` in `apps/web/src/net/mapping.ts`.
    static func resolve(for session: SessionSummary, in fleet: Fleet, envCaps: EnvCaps) -> Self {
        let env = fleet.envs["\(session.ref.machineID)/\(session.ref.envID)"]
        if let info = env?.agents.first(where: { $0.kind == session.agent }), info.hasCaps {
            let c = info.caps
            return Self(
                liveModelSwitch: c.liveModelSwitch,
                liveEffortSwitch: c.liveEffortSwitch,
                livePermissionSwitch: c.livePermissionSwitch,
                permissionModes: c.permissionModes
            )
        }
        let known = envCaps.options && canChangeOptions(session.agent)
        let modes = envCaps.options ? Bonfire.permissionModes(session.agent) : []
        return Self(
            liveModelSwitch: known,
            liveEffortSwitch: known,
            livePermissionSwitch: !modes.isEmpty,
            permissionModes: modes
        )
    }
}

enum SessionOptionsRules {
    /// Bottom full-width busy-lock note (ModelPill.tsx:16, design-system 6).
    static let busyWaitNote = "这一轮做完再换"

    /// Modes that let everything through and render in warning colour (ui-guidelines 4.1, ModelPill.tsx:19).
    static let dangerousModes: Set<String> = [
        "auto",
        "full access",
        "bypassPermissions",
        "always-approve",
        "never",
        "danger-full-access",
    ]

    private static let modeNameMap: [String: String] = [
        "acceptEdits": "accept edits",
        "accept-edits": "accept edits",
        "dontAsk": "don't ask",
        "bypassPermissions": "bypass permissions",
        "always-approve": "always approve",
        "on-request": "on request",
        "on-failure": "on failure",
    ]

    static func isDangerousPermission(_ mode: String) -> Bool {
        guard !mode.isEmpty else { return false }
        if dangerousModes.contains(mode) { return true }
        return mode.split(separator: ":").contains { part in
            let s = String(part)
            return s == "danger-full-access" || s == "never"
        }
    }

    /// Mirrors `permissionModeName` in `apps/web/src/model/words.ts:118-123`.
    static func permissionModeName(_ id: String) -> String {
        id.split(separator: ":")
            .map { part in
                let s = String(part)
                return modeNameMap[s] ?? s
            }
            .joined(separator: " · ")
    }

    /// What the effort reads as on the model pill: current level, or 「默认」 when choices exist (design-system 6).
    static func effortText(effort: String, availableEfforts: [String]) -> String {
        if !effort.isEmpty { return effort }
        return availableEfforts.isEmpty ? "" : "默认"
    }

    static func modelPillText(
        model: String,
        effort: String,
        availableEfforts: [String],
        emptyModelFallback: String = "模型"
    ) -> String {
        let m = model.isEmpty ? emptyModelFallback : modelName(model)
        let e = effortText(effort: effort, availableEfforts: availableEfforts)
        return e.isEmpty ? m : "\(m) · \(e)"
    }

    /// The agent's own default permission mode: the first the adapter lists (ModelPill.tsx:28-31).
    static func isDefaultPermission(mode: String, capsModes: [String]) -> Bool {
        mode.isEmpty || capsModes.isEmpty || mode == capsModes[0]
    }

    /// Standalone permission pill appears when mode is non-default or locked (ModelPill.tsx:325-331).
    static func showsStandalonePermissionPill(mode: String, caps: SessionAgentOptionsCaps) -> Bool {
        !caps.permissionModes.isEmpty
            && !mode.isEmpty
            && (!isDefaultPermission(mode: mode, capsModes: caps.permissionModes) || !caps.livePermissionSwitch)
    }

    /// Full-width bottom busy note appears while working if model or effort can be changed (ModelPill.tsx:117).
    static func showsBusyNote(working: Bool, canSwitchModel: Bool, showsEffortColumn: Bool) -> Bool {
        working && (canSwitchModel || showsEffortColumn)
    }

    /// Trigger stays enabled while working as long as permission can still be changed (ModelPill.tsx:114).
    static func triggerDisabled(
        working: Bool,
        showsEffortColumn: Bool,
        showsPermissionColumn: Bool
    ) -> Bool {
        working && !showsEffortColumn && !showsPermissionColumn
    }

    static func availableEfforts(for session: SessionSummary) -> [String] {
        if !session.efforts.isEmpty { return session.efforts }
        return session.effort.isEmpty ? [] : effortLevels(session.agent)
    }

    static func effectivePermissionModes(for session: SessionSummary, caps: SessionAgentOptionsCaps) -> [String] {
        guard !caps.permissionModes.isEmpty else { return [] }
        if !session.permissionMode.isEmpty,
           !caps.permissionModes.contains(session.permissionMode),
           isDangerousPermission(session.permissionMode) {
            return caps.permissionModes + [session.permissionMode]
        }
        return caps.permissionModes
    }
}
