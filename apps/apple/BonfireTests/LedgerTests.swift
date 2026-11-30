import Foundation
import Testing
@testable import Bonfire

struct LedgerTests {
    private let min: Int64 = 60_000

    private func makeSession(_ id: String, machine: String = "my-mac", workspace: String = "", cwd: String = "",
                             projectId: String = "", role: Bonfire_V1_SessionRole = .unspecified,
                             state: SessionState = .idle, at: Int64 = 1000) -> SessionSummary {
        .with {
            $0.ref = .with { $0.machineID = machine; $0.envID = "native"; $0.sessionID = id }
            $0.workspaceName = workspace
            $0.cwd = cwd
            $0.projectID = projectId
            $0.role = role
            $0.state = state
            $0.hostStatus = state == .offline ? .notRunning : .idle
            $0.updatedAtMs = at
        }
    }

    // MARK: - Fleet updates for projects & tasks

    @Test func fleetAppliesAndDeletesProjectsAndTasks() {
        let p1 = HubProject.with { $0.id = "p1"; $0.name = "bonfire" }
        let t1 = HubTask.with { $0.id = "t1"; $0.projectID = "p1"; $0.goal = "Ship L3"; $0.state = .working }
        let full = Bonfire_V1_FleetUpdate.with {
            $0.rev = 10
            $0.full = true
            $0.projects = [p1]
            $0.tasks = [t1]
        }
        var fleet = Fleet().applying(full)
        #expect(fleet.projects["p1"]?.name == "bonfire")
        #expect(fleet.tasks["t1"]?.goal == "Ship L3")

        // Round-trip through cache update keeps projects and tasks.
        let restored = Fleet().applying(fleet.toUpdate())
        #expect(restored.projects == fleet.projects)
        #expect(restored.tasks == fleet.tasks)

        // Incremental delete removes project and task by key.
        let del = Bonfire_V1_FleetUpdate.with {
            $0.rev = 11
            $0.deleted = [
                .with { $0.kind = "task"; $0.key = "t1" },
                .with { $0.kind = "project"; $0.key = "p1" },
            ]
        }
        fleet = fleet.applying(del)
        #expect(fleet.projects.isEmpty)
        #expect(fleet.tasks.isEmpty)
    }

    // MARK: - Canonical project grouping vs legacy fallback

    @Test func canonicalGroupingUsesProjectIdAndNeverGuessesNames() {
        let proj = HubProject.with {
            $0.id = "p-canon"
            $0.name = "acme-core"
            $0.locations = [
                .with { $0.machineID = "m1"; $0.envID = "native"; $0.dir = "/home/me/acme" },
                .with { $0.machineID = "m2"; $0.envID = "native"; $0.dir = "/home/me/acme" },
            ]
        }
        let emptyProj = HubProject.with {
            $0.id = "p-empty"
            $0.name = "empty-repo"
            $0.locations = [.with { $0.machineID = "m1"; $0.envID = "native"; $0.dir = "/home/me/empty" }]
        }
        let machines: [String: Bonfire_V1_Machine] = [
            "m1": .with { $0.machineID = "m1"; $0.name = "my-mac" },
            "m2": .with { $0.machineID = "m2"; $0.name = "dev-box" },
        ]
        // s1 has project_id matching p-canon even though its workspace is named differently.
        let s1 = HubSession(hubId: "h1", session: makeSession("s1", workspace: "wrong-guess", projectId: "p-canon", at: 20),
                            machine: "my-mac", projectId: "p-canon", canonicalProjectName: "acme-core")
        // s2 has NO project_id despite matching workspace name: must NOT be guessed into acme-core!
        let s2 = HubSession(hubId: "h1", session: makeSession("s2", workspace: "acme-core", projectId: "", at: 30),
                            machine: "my-mac")
        // Legacy hub (hasLedger == false) still groups by workspace/cwd.
        let legacy = HubSession(hubId: "h2", session: makeSession("s3", workspace: "legacy-app", at: 10),
                                machine: "old-pc")

        let grouped = Projects.groupCanonical([
            Projects.HubInput(hubId: "h1", hasLedger: true,
                              projects: ["p-canon": proj, "p-empty": emptyProj],
                              machines: machines, sessions: [s1, s2]),
            Projects.HubInput(hubId: "h2", hasLedger: false,
                              projects: [:], machines: [:], sessions: [legacy]),
        ])

        #expect(grouped.map(\.name) == ["acme-core", "empty-repo", "legacy-app"])
        let canon = grouped[0]
        #expect(canon.isCanonical)
        #expect(canon.projectId == "p-canon")
        #expect(canon.sessions.map(\.session.ref.sessionID) == ["s1"])
        #expect(canon.machines == ["my-mac", "dev-box"])
        // Empty canonical project still appears so its ledger/notes are reachable.
        #expect(grouped[1].sessions.isEmpty)
        #expect(grouped[1].isCanonical)
        // Legacy project falls back cleanly.
        #expect(!grouped[2].isCanonical)
        #expect(grouped[2].sessions.map(\.session.ref.sessionID) == ["s3"])
    }

    // MARK: - LedgerState paging, dedupe, buffering, merged_into, refetch

    @Test func ledgerStatePagesDeduplicatesBuffersAndHandlesMergeAndRefetch() {
        func entry(_ id: String, at: Int64) -> LedgerEntry {
            .with { $0.id = id; $0.projectID = "p1"; $0.atMs = at; $0.source = .user; $0.text = "entry \(id)" }
        }
        var state = LedgerState(projectId: "p1")
        state.applyInitialPage(.with {
            $0.entries = [entry("e3", at: 300), entry("e2", at: 200), entry("e2", at: 200)]
            $0.moreBefore = true
        })
        #expect(state.entries.map(\.id) == ["e3", "e2"])
        #expect(state.moreBefore == true)
        #expect(state.oldestEntryId == "e2")

        // Paging appends older entries without duplicating existing ones.
        state.appendEarlierPage(.with {
            $0.entries = [entry("e2", at: 200), entry("e1", at: 100)]
            $0.moreBefore = false
        })
        #expect(state.entries.map(\.id) == ["e3", "e2", "e1"])
        #expect(state.moreBefore == false)

        // Live update while scrolling buffers new entries and deduplicates existing ids (ui-guidelines 7.10).
        let eff1 = state.applyUpdate(.with {
            $0.projectID = "p1"
            $0.entries = [entry("e3", at: 300), entry("e4", at: 400)]
        }, holdingLive: true)
        #expect(eff1 == .none)
        #expect(state.entries.map(\.id) == ["e3", "e2", "e1"])
        #expect(state.bufferedEntries.map(\.id) == ["e4"])

        state.flushBuffered()
        #expect(state.entries.map(\.id) == ["e4", "e3", "e2", "e1"])
        #expect(state.bufferedEntries.isEmpty)

        // Note updates upsert and delete.
        let n1 = LedgerNote.with { $0.id = "n1"; $0.kind = .decision; $0.title = "T1"; $0.reviewed = false; $0.rev = 1 }
        _ = state.applyUpdate(.with { $0.projectID = "p1"; $0.notes = [n1] })
        #expect(state.unreviewedNoteCount == 1)
        var n1Del = n1
        n1Del.deleted = true
        _ = state.applyUpdate(.with { $0.projectID = "p1"; $0.notes = [n1Del] })
        #expect(state.notes.isEmpty)

        // merged_into and refetch return explicit effects.
        #expect(state.applyUpdate(.with { $0.projectID = "p1"; $0.mergedInto = "p2" }) == .mergedInto("p2"))
        #expect(state.applyUpdate(.with { $0.projectID = "p1"; $0.refetch = true }) == .refetch)
    }

    // MARK: - NoteEditorState optimistic lock conflict handling (ui-guidelines 5.12)

    @Test func noteEditorConflictPreservesDraftUpdatesRevAndHandlesRemoteDelete() {
        let original = LedgerNote.with {
            $0.id = "n1"; $0.kind = .convention; $0.title = "Old title"; $0.body = "Old body"; $0.rev = 2; $0.reviewed = false
        }
        var editor = NoteEditorState.edit(original)
        editor.title = "My unsaved title"
        editor.body = "My unsaved body"

        // Validation rules.
        #expect(editor.validate() == nil)
        var bad = editor
        bad.title = "   "
        #expect(bad.validate() != nil)
        bad.title = String(repeating: "a", count: 129)
        #expect(bad.validate() != nil)

        // Built payload always sets reviewed = true.
        let built = editor.buildNote(projectId: "p1")
        #expect(built.reviewed == true)
        #expect(built.rev == 2)

        // Conflict when server updated rev to 5: keep user draft, bump baseRev to 5, expose remote copy.
        let remote = LedgerNote.with {
            $0.id = "n1"; $0.kind = .pitfall; $0.title = "Remote title"; $0.body = "Remote body"; $0.rev = 5; $0.reviewed = true
        }
        editor.applyConflict(latestNotes: [remote])
        #expect(editor.title == "My unsaved title")
        #expect(editor.body == "My unsaved body")
        #expect(editor.baseRev == 5)
        #expect(editor.conflictRemote == remote)
        #expect(editor.conflictDeleted == false)

        // Conflict when note was deleted remotely: mark deleted and allow saving as a brand-new note.
        editor.applyConflict(latestNotes: [])
        #expect(editor.conflictDeleted == true)
        #expect(editor.conflictRemote == nil)
        #expect(editor.title == "My unsaved title")
        editor.prepareSaveAsNew()
        #expect(editor.isCreating)
        #expect(editor.baseRev == 0)
        #expect(editor.buildNote(projectId: "p1").id.isEmpty)
    }

    // MARK: - Note grouping & task sorting

    @Test func noteGroupingFollowsFixedOrderHidesEmptyAndPutsUnreviewedFirst() {
        let notes: [LedgerNote] = [
            .with { $0.id = "a"; $0.kind = .pitfall; $0.title = "P"; $0.reviewed = true; $0.updatedAtMs = 500 },
            .with { $0.id = "b"; $0.kind = .decision; $0.title = "D-rev"; $0.reviewed = true; $0.updatedAtMs = 900 },
            .with { $0.id = "c"; $0.kind = .decision; $0.title = "D-unrev"; $0.reviewed = false; $0.updatedAtMs = 100 },
            .with { $0.id = "d"; $0.kind = .open; $0.title = "O-del"; $0.deleted = true; $0.updatedAtMs = 999 },
        ]
        let groups = LedgerNoteGroup.group(notes)
        // Empty kinds (convention, open with only deleted note) are omitted.
        #expect(groups.map(\.title) == ["决定", "踩坑"])
        #expect(groups[0].notes.map(\.id) == ["c", "b"])
    }

    @Test func taskSortingAndSummaryMatchSpec() {
        func t(_ id: String, _ state: Bonfire_V1_TaskState, at: Int64) -> HubTask {
            .with { $0.id = id; $0.state = state; $0.updatedAtMs = at; $0.goal = id }
        }
        let split = LedgerTaskGroups.split([
            t("plan", .planning, at: 500),
            t("work", .working, at: 400),
            t("rev", .review, at: 300),
            t("wait", .waiting, at: 100),
            t("done", .done, at: 600),
            t("fail", .failed, at: 700),
        ])
        #expect(split.active.map(\.id) == ["wait", "rev", "work", "plan"])
        #expect(split.finished.map(\.id) == ["fail", "done"])
        #expect(taskStateLabel(.review) == "待验收")
        #expect(taskStateLabel(.failed) == "失败")

        var withAcc = t("a", .review, at: 100)
        withAcc.acceptance = .with {
            $0.criteria = [.with { $0.text = "c1"; $0.met = true }, .with { $0.text = "c2"; $0.met = false }]
            $0.evidence = [.with { $0.reviewed = false }, .with { $0.reviewed = true }]
        }
        #expect(LedgerTaskGroups.summaryLine(withAcc) == "验收 1/2 · 2 份证据 · 1 份未看")
    }

    // MARK: - Fire Keeper places, launcher default, and 4-state protocol handoffs

    @Test func fireKeeperPlacesFilterOnlineLocalRuntimeAndEnvLedgerCap() {
        var fleet = Fleet()
        fleet.machines = [
            "m-local": .with { $0.machineID = "m-local"; $0.name = "my-mac" },
            "m-remote": .with { $0.machineID = "m-remote"; $0.name = "chained-box"; $0.hubID = "other-hub" },
        ]
        fleet.envs = [
            "m-local/native": .with { $0.machineID = "m-local"; $0.envID = "native"; $0.hostKind = "herdr"; $0.status = .online },
            "m-local/runtime": .with { $0.machineID = "m-local"; $0.envID = "runtime"; $0.hostKind = "runtime"; $0.status = .online },
            "m-local/rt2": .with { $0.machineID = "m-local"; $0.envID = "rt2"; $0.hostKind = "runtime"; $0.status = .online; $0.caps = ["ledger"] },
            "m-local/off": .with { $0.machineID = "m-local"; $0.envID = "off"; $0.hostKind = "runtime"; $0.status = .offline },
            "m-remote/runtime": .with { $0.machineID = "m-remote"; $0.envID = "runtime"; $0.hostKind = "runtime"; $0.status = .online },
        ]
        // Capability gate: non-ledger or non-owner gets empty places.
        #expect(eligibleFireKeeperPlaces(hubId: "h", isOnline: true, role: "limited", hasLedger: true, fleet: fleet).isEmpty)
        #expect(eligibleFireKeeperPlaces(hubId: "h", isOnline: true, role: "owner", hasLedger: false, fleet: fleet).isEmpty)

        let places = eligibleFireKeeperPlaces(hubId: "h", isOnline: true, role: "owner", hasLedger: true, fleet: fleet)
        #expect(places.map(\.envId) == ["rt2", "runtime"])
        #expect(places[0].hasLedgerCap == true)
        #expect(places[1].hasLedgerCap == false)

        // Default launcher picks Claude first, else first launcher.
        let launchers: [Bonfire_V1_Launcher] = [
            .with { $0.name = "codex"; $0.agent = "codex" },
            .with { $0.name = "claude-main"; $0.agent = "claude" },
        ]
        #expect(defaultFireKeeperLauncher(launchers) == "claude-main")
        #expect(defaultFireKeeperLauncher([launchers[0]]) == "codex")
    }

    @Test func protocolHandoffsMapAllFourStatesAndInterleaveInTimeline() {
        let projects: [String: HubProject] = ["p1": .with { $0.id = "p1"; $0.name = "bonfire" }]
        let smithRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:k" }
        let draft = ProtocolHandoff(.with {
            $0.id = "h1"; $0.projectID = "p1"; $0.text = "do x"; $0.state = .draft; $0.createdAtMs = 1500
        }, projects: projects)
        let sending = ProtocolHandoff(.with {
            $0.id = "h2"; $0.projectID = "p1"; $0.text = "do y"; $0.state = .sending; $0.createdAtMs = 2500
        }, projects: projects)
        let sent = ProtocolHandoff(.with {
            $0.id = "h3"; $0.projectID = "p1"; $0.text = "do z"; $0.state = .sent; $0.createdAtMs = 3500; $0.smith = smithRef
        }, projects: projects)
        let failed = ProtocolHandoff(.with {
            $0.id = "h4"; $0.projectID = "p1"; $0.text = "do w"; $0.state = .failed; $0.error = "offline"; $0.createdAtMs = 4500; $0.smith = smithRef
        }, projects: projects)

        #expect(draft.projectName == "bonfire")
        #expect(draft.canConfirm(isOwner: true) == true)
        #expect(draft.canConfirm(isOwner: false) == false)
        #expect(sending.canConfirm(isOwner: true) == false)
        #expect(sent.smithKey == "my-mac/native/claude:k")
        #expect(failed.showsRetry == false)
        #expect(failed.canCheckSmith == true)

        // SessionSummary.isFireKeeper recognizes protocol role.
        let fk = makeSession("claude:custom-fk", role: .fireKeeper)
        #expect(fk.isFireKeeper)

        // Timeline interleaves protocol handoffs by createdAtMs.
        let turn1 = Turn.with { $0.turnID = "t1"; $0.prompt = "hi"; $0.answer = "ok"; $0.startedAtMs = 1000; $0.endedAtMs = 1200; $0.state = .done }
        let turn2 = Turn.with { $0.turnID = "t2"; $0.prompt = "next"; $0.answer = "done"; $0.startedAtMs = 2000; $0.endedAtMs = 2200; $0.state = .done }
        let items = ChatItems.build([turn1, turn2], handoffs: [failed, draft, sent, sending], now: 5000)
        let phIds = items.compactMap { if case .protocolHandoff(let h) = $0 { h.id } else { nil } }
        #expect(phIds == ["h1", "h2", "h3", "h4"])
        // h1 (at 1500) appears between t1 (1000..1200) and t2 (2000..2200).
        let idxH1 = items.firstIndex { $0.id == "ph-h1" }!
        let idxT2 = items.firstIndex { $0.id == "t2-me" }!
        #expect(idxH1 < idxT2)
    }

    @Test func fireKeeperSwapPrefersAnotherAgentAndBlocksUncertainStart() {
        let current = SessionSummary.with { $0.agent = "agy"; $0.launcher = "agy-local" }
        let launchers: [Bonfire_V1_Launcher] = [
            .with { $0.name = "agy-local"; $0.agent = "agy" },
            .with { $0.name = "agy-other"; $0.agent = "agy" },
            .with { $0.name = "claude"; $0.agent = "claude" },
        ]
        #expect(fireKeeperSwapLaunchers(launchers, current: current, samePlace: true).map(\.name) == ["claude", "agy-other"])
        #expect(fireKeeperSwapLaunchers(launchers, current: current, samePlace: false).map(\.name) == ["claude", "agy-local", "agy-other"])
        let unknown = Bonfire_V1_FireKeeperSwapStatus.with { $0.phase = .unknown }
        #expect(unknown.blocksNewFireKeeper && unknown.displayText?.contains("可能") == true)
        let done = Bonfire_V1_FireKeeperSwapStatus.with { $0.phase = .succeeded; $0.agent = "claude" }
        #expect(!done.blocksNewFireKeeper && done.displayText == "已换成 Claude Code")
    }

    @Test func ledgerTimestampAndGitHashFormatting() {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = TimeZone(identifier: "UTC")!
        let noon: Int64 = 1_795_780_800_000 // 2026-11-27 12:00 UTC
        #expect(ledgerTimestamp(noon - 30 * min, now: noon, calendar: cal) == "11:30")
        #expect(ledgerTimestamp(noon - 25 * 60 * min, now: noon, calendar: cal) == "11/26 11:00")
        #expect(shortGitHash("a8c4e12f9b301d77") == "a8c4e12f")
        #expect(shortGitHash("abc123") == "abc123")
    }
}
