import Foundation
import Testing
@testable import Bonfire

@MainActor
struct HeadlessMoveTests {
    private func makeSession(
        _ id: String = "claude:s1",
        env: String = "native",
        role: SessionRole = .leader,
        state: SessionState = .idle,
        hostStatus: Bonfire_V1_HostStatus = .idle,
        headlessMove: Bonfire_V1_HeadlessMove? = nil
    ) -> SessionSummary {
        .with {
            $0.ref = .with { $0.machineID = "my-mac"; $0.envID = env; $0.sessionID = id }
            $0.role = role
            $0.state = state
            $0.hostStatus = hostStatus
            $0.cwd = "/home/me/bonfire"
            $0.workspaceName = "bonfire"
            if let headlessMove {
                $0.headlessMove = headlessMove
            }
        }
    }

    @Test func clientHelloAnnouncesHeadlessMoveCapability() {
        #expect(HubLink.clientCapabilities.contains("headless_move"))
    }

    @Test func capabilityGateRequiresOnlineOwnerAndWelcomeCap() {
        #expect(HeadlessMoveRules.canMoveHeadless(isOnline: true, role: "owner", capabilities: ["terminal", "headless_move"]))
        #expect(!HeadlessMoveRules.canMoveHeadless(isOnline: false, role: "owner", capabilities: ["headless_move"]))
        #expect(!HeadlessMoveRules.canMoveHeadless(isOnline: true, role: "limited", capabilities: ["headless_move"]))
        #expect(!HeadlessMoveRules.canMoveHeadless(isOnline: true, role: "owner", capabilities: ["terminal"]))
    }

    @Test func offerNoticeShowsOnlyForKeeperAndLeaderWhileMenuShowsForAllRoles() {
        let offer = HeadlessMove.with {
            $0.targetEnvID = "runtime"
            $0.offerMethod = .resume
        }
        for role in [SessionRole.keeper, .leader] {
            let s = makeSession(role: role, headlessMove: offer)
            let spec = HeadlessMoveRules.notice(for: s, canMoveHeadless: true)
            #expect(spec?.kind == .offer)
            #expect(spec?.headline == "这个会话在终端里跑，切到无头更稳")
            #expect(spec?.actions == [.openConfirm])
            #expect(HeadlessMoveRules.canShowMenuItem(for: s, canMoveHeadless: true))
        }

        // Solo and Worker sessions get the menu item only (no quiet header notice before a move starts).
        for role in [SessionRole.unspecified, .worker] {
            let s = makeSession(role: role, headlessMove: offer)
            #expect(HeadlessMoveRules.notice(for: s, canMoveHeadless: true) == nil)
            #expect(HeadlessMoveRules.canShowMenuItem(for: s, canMoveHeadless: true))
        }

        // Non-owner or hub without capability sees nothing actionable.
        let leader = makeSession(role: .leader, headlessMove: offer)
        #expect(HeadlessMoveRules.notice(for: leader, canMoveHeadless: false) == nil)
        #expect(!HeadlessMoveRules.canShowMenuItem(for: leader, canMoveHeadless: false))
    }

    @Test func confirmSheetCopyAndButtonsMatchMethodAndBusyState() {
        let idleResume = HeadlessMoveConfirmSpec.build(offerMethod: .resume, busy: false)
        #expect(idleResume.title == "切到无头")
        #expect(idleResume.lead == "在无头运行时里接着同一段对话，上下文都在。")
        #expect(idleResume.steps == "等这一轮结束 → 结束终端里的会话 → 在无头里接着")
        #expect(idleResume.smallPrint == "接不上时改成先写交接。")
        #expect(idleResume.commonNote == "终端里的窗格会关掉；项目、角色、队伍和名字都保留。没切成时旧会话照旧在跑。")
        #expect(idleResume.buttons == [.moveNow, .cancel])
        #expect(idleResume.buttons.map(\.label) == ["切到无头", "取消"])

        let busyHandoff = HeadlessMoveConfirmSpec.build(offerMethod: .handoff, busy: true)
        #expect(busyHandoff.lead == "它先在工作目录写 handoff.md，再在无头里开一个新会话读它接着做。")
        #expect(busyHandoff.steps == "等这一轮结束 → 写交接 → 结束旧的 → 启动新的")
        #expect(busyHandoff.smallPrint == nil)
        #expect(busyHandoff.buttons == [.waitAndMove, .interruptAndMove, .cancel])
        #expect(busyHandoff.buttons.map(\.label) == ["等这一轮结束再切", "中断后切换", "取消"])
        #expect(busyHandoff.buttons[0].isPrimary)
        #expect(!busyHandoff.buttons[0].sendsInterrupt)
        #expect(!busyHandoff.buttons[1].isPrimary)
        #expect(busyHandoff.buttons[1].sendsInterrupt)
    }

    @Test func busyDetectionCoversHostStatusSessionStateAndRunningTurns() {
        let idle = makeSession(state: .idle, hostStatus: .idle)
        #expect(!HeadlessMoveRules.isSessionBusy(idle))
        #expect(HeadlessMoveRules.isSessionBusy(makeSession(state: .idle, hostStatus: .working)))
        #expect(HeadlessMoveRules.isSessionBusy(makeSession(state: .idle, hostStatus: .blocked)))
        #expect(HeadlessMoveRules.isSessionBusy(makeSession(state: .working, hostStatus: .idle)))

        let runningTurn = Turn.with { $0.turnID = "t1"; $0.state = .running }
        let doneTurn = Turn.with { $0.turnID = "t2"; $0.state = .done }
        #expect(HeadlessMoveRules.isSessionBusy(idle, turns: [doneTurn, runningTurn]))
        #expect(!HeadlessMoveRules.isSessionBusy(idle, turns: [doneTurn]))
    }

    @Test func activePhasesMapCopyStepsAndWaitingActions() {
        // WAITING without interrupt -> both 中断后切换 and 取消; RESUME has 3 steps.
        let waiting = makeSession(role: .unspecified, headlessMove: .with {
            $0.phase = .waiting
            $0.method = .resume
            $0.interrupt = false
        })
        let waitSpec = HeadlessMoveRules.notice(for: waiting, canMoveHeadless: true)
        #expect(waitSpec?.headline == "切到无头 · 等这一轮结束…")
        #expect(waitSpec?.kind == .progress(.waiting, HeadlessMoveStepProgress(current: 1, total: 3)))
        #expect(waitSpec?.actions == [.interrupt, .cancel])
        #expect(!HeadlessMoveRules.canShowMenuItem(for: waiting, canMoveHeadless: true))

        // WAITING with interrupt already requested -> only 取消.
        let waitingInterrupt = makeSession(headlessMove: .with {
            $0.phase = .waiting
            $0.offerMethod = .handoff
            $0.interrupt = true
        })
        let waitIntSpec = HeadlessMoveRules.notice(for: waitingInterrupt, canMoveHeadless: true)
        #expect(waitIntSpec?.kind == .progress(.waiting, HeadlessMoveStepProgress(current: 1, total: 4)))
        #expect(waitIntSpec?.actions == [.cancel])

        // Non-owner in WAITING sees progress but no actions.
        let nonOwnerWait = HeadlessMoveRules.notice(for: waiting, canMoveHeadless: false)
        #expect(nonOwnerWait?.actions.isEmpty == true)

        // HANDOFF -> 2/4
        let handoffSpec = HeadlessMoveRules.notice(for: makeSession(headlessMove: .with {
            $0.phase = .handoff
            $0.method = .handoff
        }), canMoveHeadless: true)
        #expect(handoffSpec?.headline == "切到无头 · 写交接…")
        #expect(handoffSpec?.kind == .progress(.handoff, HeadlessMoveStepProgress(current: 2, total: 4)))
        #expect(handoffSpec?.actions.isEmpty == true)

        // ENDING -> 2/3 for RESUME, 3/4 for HANDOFF
        let endingResume = HeadlessMoveRules.notice(for: makeSession(headlessMove: .with {
            $0.phase = .ending
            $0.method = .resume
        }), canMoveHeadless: true)
        #expect(endingResume?.headline == "切到无头 · 结束旧的…")
        #expect(endingResume?.kind == .progress(.ending, HeadlessMoveStepProgress(current: 2, total: 3)))

        let endingHandoff = HeadlessMoveRules.notice(for: makeSession(headlessMove: .with {
            $0.phase = .ending
            $0.method = .handoff
        }), canMoveHeadless: true)
        #expect(endingHandoff?.kind == .progress(.ending, HeadlessMoveStepProgress(current: 3, total: 4)))

        // STARTING -> 3/3 for RESUME, 4/4 for HANDOFF
        let startingResume = HeadlessMoveRules.notice(for: makeSession(headlessMove: .with {
            $0.phase = .starting
            $0.method = .resume
        }), canMoveHeadless: true)
        #expect(startingResume?.headline == "切到无头 · 启动新的…")
        #expect(startingResume?.kind == .progress(.starting, HeadlessMoveStepProgress(current: 3, total: 3)))

        let startingHandoff = HeadlessMoveRules.notice(for: makeSession(headlessMove: .with {
            $0.phase = .starting
            $0.method = .handoff
        }), canMoveHeadless: true)
        #expect(startingHandoff?.kind == .progress(.starting, HeadlessMoveStepProgress(current: 4, total: 4)))

        // UNKNOWN
        let unknown = HeadlessMoveRules.notice(for: makeSession(headlessMove: .with {
            $0.phase = .unknown
        }), canMoveHeadless: true)
        #expect(unknown?.kind == .unknown)
        #expect(unknown?.headline == "切到无头 · 结果不明，在等电脑报上来")
        #expect(unknown?.actions.isEmpty == true)
    }

    @Test func failedPhaseMapsAllReasonsOldRunningClauseDetailAndRetryGate() {
        let cases: [(String, String)] = [
            ("old_busy", "这一轮 5 分钟还没结束"),
            ("target_unavailable", "无头环境接不了"),
            ("handoff_failed", "它没写好交接"),
            ("end_failed", "没能结束终端里的会话"),
            ("end_unconfirmed", "没能结束终端里的会话"),
            ("start_failed", "无头会话没起来"),
            ("hub_restarted", "Firelink 重启了"),
            ("old_changed", "会话自己结束了"),
            ("something_unexpected", "出错了"),
            ("", "出错了"),
        ]
        for (problem, expected) in cases {
            #expect(HeadlessMoveRules.failureReason(problem) == expected)
        }

        // Failed with old_running == true and target_env_id non-empty -> retry shown for owner.
        let retryable = makeSession(headlessMove: .with {
            $0.phase = .failed
            $0.problem = "target_unavailable"
            $0.detail = "policy denies folder"
            $0.oldRunning = true
            $0.targetEnvID = "runtime"
        })
        let spec = HeadlessMoveRules.notice(for: retryable, canMoveHeadless: true)
        #expect(spec?.headline == "没切成：无头环境接不了。旧会话照旧在跑")
        #expect(spec?.kind == .failed(detail: "policy denies folder", canRetry: true))
        #expect(spec?.actions == [.retry])
        #expect(HeadlessMoveRules.canShowMenuItem(for: retryable, canMoveHeadless: true))

        // Non-owner does not get 再试.
        let nonOwnerFailed = HeadlessMoveRules.notice(for: retryable, canMoveHeadless: false)
        #expect(nonOwnerFailed?.kind == .failed(detail: "policy denies folder", canRetry: false))
        #expect(nonOwnerFailed?.actions.isEmpty == true)

        // Failed with old_running == false and empty target_env_id -> no retry, recoverable clause.
        let ended = makeSession(headlessMove: .with {
            $0.phase = .failed
            $0.problem = "start_failed"
            $0.oldRunning = false
        })
        let endedSpec = HeadlessMoveRules.notice(for: ended, canMoveHeadless: true)
        #expect(endedSpec?.headline == "没切成：无头会话没起来。旧会话已结束，可以恢复")
        #expect(endedSpec?.kind == .failed(detail: nil, canRetry: false))
        #expect(endedSpec?.actions.isEmpty == true)
    }

    @Test func succeededCancelledHandoffUnconfirmedAndMovedFromRules() {
        let rep = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "runtime"; $0.sessionID = "claude:new" }
        let succeeded = makeSession(headlessMove: .with {
            $0.phase = .succeeded
            $0.replacement = rep
        })
        // Visible to both owner and non-owner.
        let ownerSpec = HeadlessMoveRules.notice(for: succeeded, canMoveHeadless: true)
        let guestSpec = HeadlessMoveRules.notice(for: succeeded, canMoveHeadless: false)
        #expect(ownerSpec?.headline == "已切到无头")
        #expect(ownerSpec?.kind == .succeeded(replacementKey: rep.key))
        #expect(guestSpec == ownerSpec)

        // Cancelled clears phase -> nothing shown when no offer.
        let cancelled = makeSession(headlessMove: .with {
            $0.phase = .unspecified
            $0.problem = "cancelled"
        })
        #expect(HeadlessMoveRules.notice(for: cancelled, canMoveHeadless: true) == nil)

        // handoff_unconfirmed never shows alone.
        let unconfirmed = makeSession(headlessMove: .with {
            $0.phase = .unspecified
            $0.handoffUnconfirmed = true
        })
        #expect(HeadlessMoveRules.notice(for: unconfirmed, canMoveHeadless: true) == nil)

        // New session with moved_from resolves old session key.
        let oldRef = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:old" }
        let movedSession = makeSession("claude:new", env: "runtime", headlessMove: .with {
            $0.movedFrom = oldRef
        })
        #expect(HeadlessMoveRules.movedFromKey(for: movedSession) == oldRef.key)
        #expect(HeadlessMoveRules.movedFromKey(for: makeSession()) == nil)
    }

    @Test func autoJumpFiresOnlyOnTransitionToSucceededWhileOnScreen() {
        let rep = "my-mac/runtime/claude:new"
        let old = "my-mac/native/claude:old"

        // Opening an already-moved session must NOT jump.
        #expect(!HeadlessMoveRules.shouldAutoJump(from: nil, to: .succeeded, replacementKey: rep, currentKey: old))
        #expect(!HeadlessMoveRules.shouldAutoJump(from: .succeeded, to: .succeeded, replacementKey: rep, currentKey: old))

        // Transition while on screen MUST jump.
        #expect(HeadlessMoveRules.shouldAutoJump(from: .starting, to: .succeeded, replacementKey: rep, currentKey: old))
        #expect(HeadlessMoveRules.shouldAutoJump(from: .waiting, to: .succeeded, replacementKey: rep, currentKey: old))
        #expect(HeadlessMoveRules.shouldAutoJump(from: .unknown, to: .succeeded, replacementKey: rep, currentKey: old))

        // Guard against missing or self replacement.
        #expect(!HeadlessMoveRules.shouldAutoJump(from: .starting, to: .succeeded, replacementKey: nil, currentKey: old))
        #expect(!HeadlessMoveRules.shouldAutoJump(from: .starting, to: .succeeded, replacementKey: "", currentKey: old))
        #expect(!HeadlessMoveRules.shouldAutoJump(from: .starting, to: .succeeded, replacementKey: old, currentKey: old))
    }

    @Test func requestEnvelopeBuildsField807Payload() {
        let ref = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:s1" }
        let env = HeadlessMoveRules.requestEnvelope(ref, interrupt: true, cancel: false)
        guard case .moveToHeadless(let req)? = env.body else {
            Issue.record("expected .moveToHeadless envelope body")
            return
        }
        #expect(req.session == ref)
        #expect(req.interrupt == true)
        #expect(req.cancel == false)

        let cancelEnv = HeadlessMoveRules.requestEnvelope(ref, interrupt: false, cancel: true)
        guard case .moveToHeadless(let cancelReq)? = cancelEnv.body else {
            Issue.record("expected .moveToHeadless cancel body")
            return
        }
        #expect(cancelReq.interrupt == false)
        #expect(cancelReq.cancel == true)
    }

    @Test func hubErrorMessagePrefersHubMessage() {
        let hubErr = HubError(code: "invalid", message: "runtime is not online", inFlight: false)
        #expect(HeadlessMoveRules.requestErrorMessage(hubErr, cancel: false) == "runtime is not online")

        let emptyConflict = HubError(code: "conflict", message: "", inFlight: false)
        #expect(HeadlessMoveRules.requestErrorMessage(emptyConflict, cancel: true) == "已经进入下一步，不能取消了")
        #expect(HeadlessMoveRules.requestErrorMessage(emptyConflict, cancel: false) == "正在切到无头")
    }

    @Test func hubMoveToHeadlessSendsEnvelope807AndDoesNotFakeLivePhase() async {
        let ref = SessionRef.with { $0.machineID = "my-mac"; $0.envID = "native"; $0.sessionID = "claude:s1" }
        var fleet = Fleet()
        fleet.sessions[ref.key] = makeSession("claude:s1", headlessMove: .with {
            $0.targetEnvID = "runtime"
            $0.offerMethod = .resume
        })

        // Non-owner demo hub cannot move headless.
        let limitedHubs = Hubs(testHubs: [(
            account: HubAccount(url: "wss://hub.example.com", hubId: "h-lim", hubName: "Firelink", deviceId: "d1", role: "limited", token: ""),
            fleet: fleet,
            demo: true,
            offline: false,
            heardAt: nil
        )])
        let limitedHub = limitedHubs.hub("h-lim")!
        #expect(!limitedHub.canMoveHeadless)
        let denied = await limitedHub.moveToHeadless(ref)
        #expect(denied != nil)

        // Owner offline non-demo hub cannot move headless.
        let offlineHubs = Hubs(testHubs: [(
            account: HubAccount(url: "wss://hub.example.com", hubId: "h-off", hubName: "Firelink", deviceId: "d2", role: "owner", token: ""),
            fleet: fleet,
            demo: false,
            offline: true,
            heardAt: nil
        )])
        let offlineHub = offlineHubs.hub("h-off")!
        #expect(!offlineHub.canMoveHeadless)

        // Verify mock send captures MoveToHeadless (envelope 807) without mutating fleet locally.
        var captured: Envelope?
        let ownerDemoHubs = Hubs(testHubs: [(
            account: HubAccount(url: "wss://hub.example.com", hubId: "h-demo", hubName: "Firelink", deviceId: "d3", role: "owner", token: ""),
            fleet: fleet,
            demo: true,
            offline: false,
            heardAt: nil
        )])
        let ownerDemo = ownerDemoHubs.hub("h-demo")!
        #expect(ownerDemo.canMoveHeadless)
        let okErr = await ownerDemo.moveToHeadless(ref, interrupt: true, cancel: false)
        #expect(okErr == nil)
        #expect(ownerDemo.fleet.sessions[ref.key]?.headlessMove.phase == .waiting)
        #expect(ownerDemo.fleet.sessions[ref.key]?.headlessMove.interrupt == true)

        let cancelErr = await ownerDemo.moveToHeadless(ref, interrupt: false, cancel: true)
        #expect(cancelErr == nil)
        #expect(ownerDemo.fleet.sessions[ref.key]?.headlessMove.phase == .unspecified)

        // Also test live-hub send path using requestEnvelope directly.
        captured = HeadlessMoveRules.requestEnvelope(ref, interrupt: true, cancel: false)
        let bytes: Data = (try? captured?.serializedBytes()) ?? Data()
        let roundtrip = try? Envelope(serializedBytes: bytes)
        if case .moveToHeadless(let decoded)? = roundtrip?.body {
            #expect(decoded.session == ref)
            #expect(decoded.interrupt == true)
            #expect(decoded.cancel == false)
        } else {
            Issue.record("expected serialized envelope 807 to decode as moveToHeadless")
        }
    }
}
