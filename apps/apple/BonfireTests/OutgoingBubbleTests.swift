import Foundation
import Testing
@testable import Bonfire

@MainActor
struct OutgoingBubbleTests {
    private func makeModel(delay: Duration = .milliseconds(50)) -> SessionModel {
        let link = HubLink(url: "https://127.0.0.1:9", token: "t", deviceId: "d")
        let model = SessionModel(link: link, key: "my-mac/native/claude:s1")
        model.sendingNoticeDelay = delay
        return model
    }

    private func makeSnapshot(turns: [Turn], rewritten: Bool = false) -> Envelope {
        .with {
            $0.sessionSnapshot = .with {
                $0.session = SessionRef(key: "my-mac/native/claude:s1")
                $0.history = "h1"
                $0.rewritten = rewritten
                $0.turns = turns
            }
        }
    }

    private func makeItems(_ items: [Item]) -> Envelope {
        .with {
            $0.sessionItems = .with {
                $0.session = SessionRef(key: "my-mac/native/claude:s1")
                $0.history = "h1"
                $0.items = items
            }
        }
    }

    private func makeTurnUpdate(_ turns: [Turn]) -> Envelope {
        .with {
            $0.turnUpdate = .with {
                $0.session = SessionRef(key: "my-mac/native/claude:s1")
                $0.turns = turns
            }
        }
    }

    private func userTurn(_ id: String, seqFrom: UInt64, seqTo: UInt64, prompt: String, at: Int64 = 1_000_000, abandoned: Bool = false) -> Turn {
        .with {
            $0.turnID = id
            $0.seqFrom = seqFrom
            $0.seqTo = seqTo
            $0.prompt = prompt
            $0.startedAtMs = at
            $0.state = .running
            $0.abandoned = abandoned
        }
    }

    private func userItem(_ seq: UInt64, text: String, clientMsgID: String = "", queued: Bool = false, tsMs: Int64 = 1_000_000) -> Item {
        .with {
            $0.seq = seq
            $0.kind = .text
            $0.role = .user
            $0.text = text
            $0.clientMsgID = clientMsgID
            $0.queued = queued
            $0.tsMs = tsMs
        }
    }

    private func refusalError(_ refusal: Bonfire_V1_Refusal, delivery: Bonfire_V1_Delivery, draft: String = "", clearable: String = "", screenUnrecognized: Bool = false, inFlight: Bool = false) -> HubError {
        let err = Bonfire_V1_Error.with {
            $0.code = "refused"
            $0.message = "refused"
            $0.inFlight = inFlight
            $0.refusal = .with {
                $0.refusal = refusal
                $0.delivery = delivery
                $0.draft = draft
                $0.clearable = clearable
                $0.screenUnrecognized = screenUnrecognized
            }
        }
        return HubError(code: "refused", message: "refused", inFlight: inFlight, detail: err)
    }

    // MARK: - SendOutcome classification

    @Test func sendOutcomeClassifiesInFlightAndRefusals() async {
        let model = makeModel()

        model.sendTransport = { _ in throw HubError.disconnectedInFlight }
        #expect(await model.send("a", msgID: "id1") == .unknown(retryable: false, refusal: nil))

        model.sendTransport = { _ in throw HubError(code: "timeout", message: "timeout", inFlight: true) }
        #expect(await model.send("a", msgID: "id2") == .unknown(retryable: false, refusal: nil))

        model.sendTransport = { _ in
            .with { $0.sendResult = .with { $0.delivery = .unknown } }
        }
        #expect(await model.send("a", msgID: "id3") == .unknown(retryable: false, refusal: nil))

        model.sendTransport = { _ in
            throw self.refusalError(.notSubmitted, delivery: .unknown, draft: "a", inFlight: true)
        }
        let notSub = await model.send("a", msgID: "id4")
        guard case .unknown(retryable: true, refusal: let r1?) = notSub else {
            Issue.record("expected retryable unknown, got \(notSub)")
            return
        }
        #expect(r1.refusal == .notSubmitted)

        model.sendTransport = { _ in
            throw self.refusalError(.notConfirmed, delivery: .unknown, inFlight: true)
        }
        let notConf = await model.send("a", msgID: "id5")
        guard case .unknown(retryable: true, refusal: let r2?) = notConf else {
            Issue.record("expected retryable unknown, got \(notConf)")
            return
        }
        #expect(r2.refusal == .notConfirmed)

        model.sendTransport = { _ in
            throw self.refusalError(.dialogOpen, delivery: .none)
        }
        let refused = await model.send("a", msgID: "id6")
        guard case .refused(let r3, _) = refused else {
            Issue.record("expected refused, got \(refused)")
            return
        }
        #expect(r3.refusal == .dialogOpen)

        model.sendTransport = { _ in throw HubError.disconnected }
        #expect(await model.send("a", msgID: "id7") == .failed(HubError.disconnected.message))
    }

    // MARK: - Bubble state machine: timing, YES, swap

    @Test func sendingShowsQuietSlotFirstThenLabelAfterDelay() async {
        let model = makeModel(delay: .milliseconds(60))
        model.handle(makeSnapshot(turns: []))

        var gate: CheckedContinuation<Envelope, Error>?
        var enteredSend: CheckedContinuation<Void, Never>?
        model.sendTransport = { _ in
            enteredSend?.resume()
            enteredSend = nil
            return try await withCheckedThrowingContinuation { gate = $0 }
        }

        let id = model.beginOutgoing("检查一下单测", msgID: "m1")
        #expect(model.outgoing.count == 1)
        #expect(model.outgoing.first?.phase == .sending(showLabel: false))

        let task = Task { await model.performOutgoing(id: id) }
        await withCheckedContinuation { enteredSend = $0 }
        #expect(model.outgoing.first?.phase == .sending(showLabel: false))

        try? await Task.sleep(for: .milliseconds(90))
        #expect(model.outgoing.first?.phase == .sending(showLabel: true))

        gate?.resume(returning: .with { $0.sendResult = .with { $0.delivery = .yes } })
        await task.value
        #expect(model.outgoing.first?.phase == .confirmed)

        // Transcript arrives -> bubble swapped out cleanly in place.
        model.handle(makeItems([userItem(10, text: "检查一下单测", clientMsgID: "m1")]))
        // Still kept until Turn covers seq 10 (never a 0-bubble gap).
        #expect(model.outgoing.count == 1)

        model.handle(makeTurnUpdate([userTurn("t10", seqFrom: 10, seqTo: 10, prompt: "检查一下单测")]))
        #expect(model.outgoing.isEmpty)
    }

    @Test func fastYesCancelsSendingLabelTimer() async {
        let model = makeModel(delay: .milliseconds(60))
        model.handle(makeSnapshot(turns: []))
        model.sendTransport = { _ in
            .with { $0.sendResult = .with { $0.delivery = .yes } }
        }
        let id = model.beginOutgoing("快发", msgID: "m-fast")
        await model.performOutgoing(id: id)
        #expect(model.outgoing.first?.phase == .confirmed)

        try? await Task.sleep(for: .milliseconds(100))
        #expect(model.outgoing.first?.phase == .confirmed)
    }

    @Test func refusedNoneRemovesBubbleAndFiresCallback() async {
        let model = makeModel()
        model.handle(makeSnapshot(turns: []))
        model.sendTransport = { _ in
            throw self.refusalError(.inputDraft, delivery: .none, draft: "old", clearable: "old")
        }

        let id = model.beginOutgoing("新消息", msgID: "m-refuse")
        var refusedCalled = false
        await model.performOutgoing(id: id, onRefused: { r, _ in
            refusedCalled = true
            #expect(r.clearable == "old")
        })
        #expect(refusedCalled)
        #expect(model.outgoing.isEmpty)
    }

    // MARK: - Unsure & retry state machine

    @Test func unsureRetryReusesBubbleSendsNewIDAndRetryOfAndBlocksDoubleTap() async {
        let model = makeModel()
        model.handle(makeSnapshot(turns: []))

        var requests: [Bonfire_V1_SendMessage] = []
        model.sendTransport = { req in
            requests.append(req)
            throw self.refusalError(.notSubmitted, delivery: .unknown, draft: req.text, inFlight: true)
        }

        let id = model.beginOutgoing("卡在框里了", msgID: "orig-1")
        await model.performOutgoing(id: id)
        #expect(model.outgoing.count == 1)
        #expect(model.outgoing[0].id == id)
        #expect(model.outgoing[0].originalMsgID == "orig-1")
        #expect(model.outgoing[0].phase == .unsure(retrying: false))

        var retryGate: CheckedContinuation<Envelope, Error>?
        var enteredRetry: CheckedContinuation<Void, Never>?
        model.sendTransport = { req in
            requests.append(req)
            enteredRetry?.resume()
            enteredRetry = nil
            return try await withCheckedThrowingContinuation { retryGate = $0 }
        }

        let retry1 = Task { await model.retryOutgoing(id: id) }
        await withCheckedContinuation { enteredRetry = $0 }
        #expect(model.outgoing.count == 1)
        #expect(model.outgoing[0].id == id)
        #expect(model.outgoing[0].phase == .unsure(retrying: true))

        // Second tap while busy must be ignored.
        await model.retryOutgoing(id: id)
        #expect(requests.count == 2)
        #expect(requests[1].clientMsgID != "orig-1")
        #expect(requests[1].retryOf == "orig-1")

        retryGate?.resume(returning: .with { $0.sendResult = .with { $0.delivery = .yes } })
        await retry1.value

        #expect(model.outgoing.count == 1)
        #expect(model.outgoing[0].phase == .confirmed)

        // Daemon echoes originalMsgID on the transcript item after retry succeeded.
        model.handle(makeItems([userItem(20, text: "卡在框里了", clientMsgID: "orig-1")]))
        model.handle(makeTurnUpdate([userTurn("t20", seqFrom: 20, seqTo: 20, prompt: "卡在框里了")]))
        #expect(model.outgoing.isEmpty)
    }

    @Test func plainUnknownIsNotRetryableAndRefusedRetryKeepsUnsureBubble() async {
        let model = makeModel()
        model.handle(makeSnapshot(turns: []))

        // Plain unknown (timeout / disconnect / SendResult.unknown) -> plainUnknown (cannot retry).
        model.sendTransport = { _ in
            .with { $0.sendResult = .with { $0.delivery = .unknown } }
        }
        let plainID = model.beginOutgoing("超时了", msgID: "p1")
        await model.performOutgoing(id: plainID)
        #expect(model.outgoing.first(where: { $0.id == plainID })?.phase == .plainUnknown)
        // retryOutgoing does nothing on plainUnknown.
        var retried = false
        model.sendTransport = { _ in retried = true; return .with { $0.sendResult = .with { $0.delivery = .yes } } }
        await model.retryOutgoing(id: plainID)
        #expect(!retried)

        // Retry of notConfirmed that hits dialogOpen (.none) keeps bubble in .unsure rather than dropping it.
        model.sendTransport = { _ in
            throw self.refusalError(.notConfirmed, delivery: .unknown, inFlight: true)
        }
        let unsureID = model.beginOutgoing("可能没发", msgID: "u1")
        await model.performOutgoing(id: unsureID)
        #expect(model.outgoing.first(where: { $0.id == unsureID })?.phase == .unsure(retrying: false))

        model.sendTransport = { _ in
            throw self.refusalError(.dialogOpen, delivery: .none)
        }
        var refusedReason = ""
        await model.retryOutgoing(id: unsureID, onRefused: { _, msg in refusedReason = msg })
        #expect(!refusedReason.isEmpty)
        #expect(model.outgoing.first(where: { $0.id == unsureID })?.phase == .unsure(retrying: false))

        // Retry that times out mid-flight transitions from unsure to plainUnknown.
        model.sendTransport = { _ in throw HubError.disconnectedInFlight }
        await model.retryOutgoing(id: unsureID)
        #expect(model.outgoing.first(where: { $0.id == unsureID })?.phase == .plainUnknown)
    }

    // MARK: - Transcript matching, duplicates, and clientMsgID priority

    @Test func unsureBubbleDisappearsWhenMatchingTranscriptArrivesByTextOrClientMsgID() async {
        let model = makeModel()
        let oldTurn = userTurn("t1", seqFrom: 1, seqTo: 5, prompt: "继续")
        model.handle(makeSnapshot(turns: [oldTurn]))

        model.sendTransport = { _ in
            throw self.refusalError(.notSubmitted, delivery: .unknown, inFlight: true)
        }
        // Send two identical messages ("继续"), both become unsure.
        let id1 = model.beginOutgoing("  继续\n", msgID: "c1")
        await model.performOutgoing(id: id1)
        let id2 = model.beginOutgoing("继续", msgID: "c2")
        await model.performOutgoing(id: id2)
        #expect(model.outgoing.count == 2)

        // New transcript turn arrives WITHOUT clientMsgID (old daemon) -> matches id1 (first unmatched after send),
        // never matching oldTurn and leaving id2 visible.
        let turn2 = userTurn("t10", seqFrom: 10, seqTo: 12, prompt: "继续")
        model.handle(makeTurnUpdate([turn2]))
        #expect(model.outgoing.map(\.id) == [id2])

        // Next turn arrives -> matches id2.
        let turn3 = userTurn("t20", seqFrom: 20, seqTo: 22, prompt: "继续")
        model.handle(makeTurnUpdate([turn3]))
        #expect(model.outgoing.isEmpty)
    }

    @Test func clientMsgIDMatchClaimsNewerBubbleOverOlderUnsureSameText() async {
        let model = makeModel()
        model.handle(makeSnapshot(turns: []))

        model.sendTransport = { _ in
            throw self.refusalError(.notSubmitted, delivery: .unknown, inFlight: true)
        }
        let olderUnsure = model.beginOutgoing("跑测试", msgID: "old-id")
        await model.performOutgoing(id: olderUnsure)

        model.sendTransport = { _ in
            .with { $0.sendResult = .with { $0.delivery = .yes } }
        }
        let newerSent = model.beginOutgoing("跑测试", msgID: "new-id")
        await model.performOutgoing(id: newerSent)

        // Transcript echoes new-id -> must remove newerSent and keep olderUnsure.
        model.handle(makeItems([userItem(15, text: "跑测试", clientMsgID: "new-id")]))
        model.handle(makeTurnUpdate([userTurn("t15", seqFrom: 15, seqTo: 15, prompt: "跑测试")]))
        #expect(model.outgoing.map(\.id) == [olderUnsure])
        #expect(model.outgoing[0].phase == .unsure(retrying: false))
    }

    @Test func interjectionAndWhitespaceNormalizedTextMatch() async {
        let model = makeModel()
        let runningTurn = userTurn("t1", seqFrom: 1, seqTo: 5, prompt: "先做这个")
        model.handle(makeSnapshot(turns: [runningTurn]))

        model.sendTransport = { _ in
            throw self.refusalError(.notConfirmed, delivery: .unknown, inFlight: true)
        }
        let id = model.beginOutgoing("顺便   把\n测试也跑了", msgID: "j1")
        await model.performOutgoing(id: id)
        #expect(model.outgoing.count == 1)

        var updated = runningTurn
        updated.seqTo = 8
        updated.interjections = ["顺便 把 测试也跑了"]
        updated.interjectionSeqs = [8]
        model.handle(makeTurnUpdate([updated]))
        #expect(model.outgoing.isEmpty)
    }

    // MARK: - Queue & interrupt-restore

    @Test func workingQueueAndTranscriptBeforeSendReplyDoNotDuplicate() async {
        let model = makeModel()
        model.handle(makeSnapshot(turns: [userTurn("t1", seqFrom: 1, seqTo: 5, prompt: "first")]))

        // Case 1: Codex/Pi working -> .sent moves to model.pending and clears outgoing.
        model.sendTransport = { _ in .with { $0.sendResult = .with { $0.delivery = .yes } } }
        let codexID = model.beginOutgoing("排队消息", msgID: "q1")
        await model.performOutgoing(id: codexID, isWorking: { true }, agent: { "codex" })
        #expect(model.outgoing.isEmpty)
        #expect(model.pending == ["排队消息"])

        // Case 2: Transcript already arrived BEFORE SendMessage RPC returned -> do NOT re-add to pending.
        var gate: CheckedContinuation<Envelope, Error>?
        var enteredSend: CheckedContinuation<Void, Never>?
        model.sendTransport = { _ in
            enteredSend?.resume()
            enteredSend = nil
            return try await withCheckedThrowingContinuation { gate = $0 }
        }
        let raceID = model.beginOutgoing("中途插话", msgID: "q2")
        let task = Task {
            await model.performOutgoing(id: raceID, isWorking: { true }, agent: { "codex" })
        }
        await withCheckedContinuation { enteredSend = $0 }
        model.handle(makeItems([userItem(9, text: "中途插话", clientMsgID: "q2", queued: true)]))
        model.handle(makeTurnUpdate([userTurn("t9", seqFrom: 9, seqTo: 9, prompt: "中途插话")]))
        #expect(model.outgoing.isEmpty)
        gate?.resume(returning: .with { $0.sendResult = .with { $0.delivery = .yes } })
        await task.value
        #expect(model.pending == ["排队消息"]) // no duplicate q2

        // Case 3: Claude working -> yields when summary.queued receives new entry beyond baseline.
        model.sendTransport = { _ in .with { $0.sendResult = .with { $0.delivery = .yes } } }
        let claudeID = model.beginOutgoing("Claude排队", msgID: "q3", queuedTexts: ["旧排队"])
        await model.performOutgoing(id: claudeID, queuedTexts: { ["旧排队"] }, isWorking: { true }, agent: { "claude" })
        #expect(model.outgoing.count == 1)
        model.reconcileQueued(["旧排队", "Claude排队"])
        #expect(model.outgoing.isEmpty)
    }

    @Test func interruptRestoreAbandonedTurnRemovesConfirmedBubble() async {
        let model = makeModel()
        model.handle(makeSnapshot(turns: []))
        model.sendTransport = { _ in .with { $0.sendResult = .with { $0.delivery = .yes } } }

        let id = model.beginOutgoing("马上被打断的话", msgID: "int-1")
        await model.performOutgoing(id: id)
        #expect(model.outgoing.count == 1)
        #expect(model.outgoing[0].phase == .confirmed)

        // Interrupted before output -> hub marks turn abandoned and restores draft.
        model.handle(makeItems([userItem(12, text: "马上被打断的话", clientMsgID: "int-1")]))
        model.handle(makeTurnUpdate([userTurn("t12", seqFrom: 12, seqTo: 12, prompt: "马上被打断的话", abandoned: true)]))
        #expect(model.outgoing.isEmpty)
    }

    @Test func attachmentOnlyBubbleAndRewrittenSnapshotMatching() async {
        let model = makeModel()
        model.handle(makeSnapshot(turns: [userTurn("old-1", seqFrom: 1, seqTo: 2, prompt: "很早以前的话", at: 100_000)]))

        var att = Attachment()
        att.blobID = "blob-123"
        att.name = "shot.png"
        att.mime = "image/png"

        model.sendTransport = { _ in .with { $0.sendResult = .with { $0.delivery = .yes } } }
        let attID = model.beginOutgoing("", attachments: [att], msgID: "att-1")
        await model.performOutgoing(id: attID)
        #expect(model.outgoing.count == 1)

        var attTurn = Turn.with {
            $0.turnID = "t-att"
            $0.seqFrom = 20
            $0.seqTo = 21
            $0.prompt = ""
            $0.promptAttachments = [att]
            $0.startedAtMs = nowMs()
        }
        model.handle(makeTurnUpdate([attTurn]))
        #expect(model.outgoing.isEmpty)

        // Unsure bubble with text matching an older turn must NOT be falsely removed when snapshot rewrites turnIDs.
        model.sendTransport = { _ in
            throw self.refusalError(.notSubmitted, delivery: .unknown, inFlight: true)
        }
        let unsureID = model.beginOutgoing("很早以前的话", msgID: "u-rewritten")
        await model.performOutgoing(id: unsureID)
        #expect(model.outgoing.count == 1)

        let rewrittenOldTurn = userTurn("rewritten-1", seqFrom: 1, seqTo: 2, prompt: "很早以前的话", at: 100_000)
        model.handle(makeSnapshot(turns: [rewrittenOldTurn], rewritten: true))
        #expect(model.outgoing.map(\.id) == [unsureID])
        attTurn.turnID = "rewritten-att"
        _ = attTurn
    }

    @Test func demoModeCoversUnsureRetryAndSwap() async {
        let link = HubLink(url: "https://127.0.0.1:9", token: "t", deviceId: "d")
        let model = SessionModel(link: link, key: "my-mac/native/claude:fire-keeper")
        model.sendingNoticeDelay = .milliseconds(20)
        model.demoSendDelay = .milliseconds(40)
        model.demoTurnStartDelay = .milliseconds(20)
        model.showDemo([])

        let id = model.beginOutgoing("请帮我重发这一条", msgID: "demo-orig")
        await model.performOutgoing(id: id)
        #expect(model.outgoing.count == 1)
        #expect(model.outgoing[0].phase == .unsure(retrying: false))

        await model.retryOutgoing(id: id)
        #expect(model.outgoing.first?.phase == .confirmed)

        try? await Task.sleep(for: .milliseconds(80))
        #expect(model.outgoing.isEmpty)
        #expect(model.turns.contains { $0.prompt == "请帮我重发这一条" })
    }

    // MARK: - Confirmed idle grace period (20 s)

    @Test func confirmedBubbleDropsAfter20sNotWorking() async {
        let clock = TestClock()
        let model = makeModel()
        model.now = { clock.now }
        model.sleepFor = { try await clock.sleep(for: $0) }
        model.setWorking(false)
        model.handle(makeSnapshot(turns: []))

        // Simulate RPC taking 5 s before YES arrives -> 20 s counts from confirmation, not send start.
        var gate: CheckedContinuation<Envelope, Error>?
        model.sendTransport = { _ in
            try await withCheckedThrowingContinuation { gate = $0 }
        }
        let id = model.beginOutgoing("/compact", msgID: "slash-1")
        let task = Task { await model.performOutgoing(id: id) }
        await clock.advance(by: .seconds(5))
        gate?.resume(returning: .with { $0.sendResult = .with { $0.delivery = .yes } })
        await task.value
        #expect(model.outgoing.first?.phase == .confirmed)

        // Confirm a second bubble 10 s later while still idle to verify staggered deadlines.
        await clock.advance(by: .seconds(10))
        model.sendTransport = { _ in .with { $0.sendResult = .with { $0.delivery = .yes } } }
        let id2 = model.beginOutgoing("/cost", msgID: "slash-staggered")
        await model.performOutgoing(id: id2)

        // At +19 s since first confirmation (10 + 9), both stay; at +20 s, first drops while second stays.
        await clock.advance(by: .seconds(9))
        #expect(model.outgoing.map(\.id) == [id, id2])

        await clock.advance(by: .seconds(1))
        #expect(model.outgoing.map(\.id) == [id2])

        await clock.advance(by: .seconds(9))
        #expect(model.outgoing.map(\.id) == [id2])

        await clock.advance(by: .seconds(1))
        #expect(model.outgoing.isEmpty)
    }

    @Test func confirmedBubbleKeptWhileWorkingAndRestarts20sFromNextNotWorking() async {
        let clock = TestClock()
        let model = makeModel()
        model.now = { clock.now }
        model.sleepFor = { try await clock.sleep(for: $0) }
        model.handle(makeSnapshot(turns: []))
        model.sendTransport = { _ in .with { $0.sendResult = .with { $0.delivery = .yes } } }

        // Confirmed while working (e.g. Claude non-queued or slash command): kept past 20 s.
        model.setWorking(true)
        let id = model.beginOutgoing("/model opus", msgID: "slash-2")
        await model.performOutgoing(id: id, agent: { "claude" })
        #expect(model.outgoing.map(\.id) == [id])

        await clock.advance(by: .seconds(35))
        #expect(model.outgoing.map(\.id) == [id])

        // Goes not-working -> starts 20 s timer; going working again resets it.
        model.setWorking(false)
        await clock.advance(by: .seconds(12))
        #expect(model.outgoing.map(\.id) == [id])

        model.setWorking(true)
        await clock.advance(by: .seconds(30))
        #expect(model.outgoing.map(\.id) == [id])

        // Next not-working moment restarts a full 20 s countdown.
        model.setWorking(false)
        await clock.advance(by: .seconds(19))
        #expect(model.outgoing.map(\.id) == [id])

        await clock.advance(by: .seconds(1))
        #expect(model.outgoing.isEmpty)
    }

    @Test func unsureAndPlainUnknownStayAfter20sIdle() async {
        let clock = TestClock()
        let model = makeModel()
        model.now = { clock.now }
        model.sleepFor = { try await clock.sleep(for: $0) }
        model.setWorking(false)
        model.handle(makeSnapshot(turns: []))

        model.sendTransport = { _ in
            throw self.refusalError(.notSubmitted, delivery: .unknown, inFlight: true)
        }
        let unsureID = model.beginOutgoing("可能没发出去的话", msgID: "keep-unsure")
        await model.performOutgoing(id: unsureID)

        model.sendTransport = { _ in throw HubError.disconnectedInFlight }
        let unknownID = model.beginOutgoing("不明状态的话", msgID: "keep-unknown")
        await model.performOutgoing(id: unknownID)

        await clock.advance(by: .seconds(120))
        #expect(model.outgoing.map(\.id) == [unsureID, unknownID])

        // Still removed only when matching transcript arrives.
        model.handle(makeItems([
            userItem(1, text: "可能没发出去的话", clientMsgID: "keep-unsure"),
            userItem(2, text: "不明状态的话", clientMsgID: "keep-unknown"),
        ]))
        model.handle(makeTurnUpdate([
            userTurn("t1", seqFrom: 1, seqTo: 1, prompt: "可能没发出去的话"),
            userTurn("t2", seqFrom: 2, seqTo: 2, prompt: "不明状态的话"),
        ]))
        #expect(model.outgoing.isEmpty)
    }

    // MARK: - sendAnyway & screenUnrecognized

    @Test func sendSetsSendAnywayFlagAndPreservesScreenUnrecognizedRefusal() async {
        let model = makeModel()
        model.handle(makeSnapshot(turns: []))

        var requests: [Bonfire_V1_SendMessage] = []
        model.sendTransport = { req in
            requests.append(req)
            if !req.sendAnyway {
                throw self.refusalError(.dialogOpen, delivery: .none, screenUnrecognized: true)
            }
            return .with { $0.sendResult = .with { $0.delivery = .yes } }
        }

        let refused = await model.send("继续", msgID: "sa-1")
        guard case .refused(let r, let msg) = refused else {
            Issue.record("expected refused, got \(refused)")
            return
        }
        #expect(requests.count == 1)
        #expect(requests[0].sendAnyway == false)
        #expect(r.refusal == .dialogOpen)
        #expect(r.screenUnrecognized == true)
        #expect(msg == "认不出终端现在的画面，可能有菜单或对话框开着")

        let plain = refusalError(.dialogOpen, delivery: .none, screenUnrecognized: false)
        if let d = plain.detail, case .refusal(let pr)? = d.detail {
            #expect(refusalText(pr) == "终端里有对话框挡着，先处理它")
        }

        let resent = await model.send("继续", msgID: "sa-2", sendAnyway: true)
        #expect(resent == .sent)
        #expect(requests.count == 2)
        #expect(requests[1].sendAnyway == true)
        #expect(requests[1].clientMsgID == "sa-2")

        // performOutgoing forwards sendAnyway.
        let id = model.beginOutgoing("再发一遍", msgID: "sa-3")
        await model.performOutgoing(id: id, sendAnyway: true)
        #expect(requests.count == 3)
        #expect(requests[2].sendAnyway == true)

        // retryOutgoing forwards sendAnyway on an unsure bubble.
        model.sendTransport = { req in
            requests.append(req)
            if requests.count == 4 {
                throw self.refusalError(.notSubmitted, delivery: .unknown, draft: req.text, inFlight: true)
            }
            return .with { $0.sendResult = .with { $0.delivery = .yes } }
        }
        let unsureID = model.beginOutgoing("重发这条", msgID: "sa-4")
        await model.performOutgoing(id: unsureID)
        await model.retryOutgoing(id: unsureID, sendAnyway: true)
        #expect(requests.count == 5)
        #expect(requests[4].sendAnyway == true)
        #expect(requests[4].retryOf == "sa-4")
    }
}

@MainActor
private final class TestClock {
    var now: Date
    private var waiters: [(id: UUID, deadline: Date, continuation: CheckedContinuation<Void, Error>)] = []

    init(start: Date = Date(timeIntervalSince1970: 1_000_000)) {
        self.now = start
    }

    func sleep(for duration: Duration) async throws {
        let (seconds, attoseconds) = duration.components
        let interval = TimeInterval(seconds) + TimeInterval(attoseconds) / 1e18
        let deadline = now.addingTimeInterval(interval)
        guard interval > 0 else { return }
        let id = UUID()
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (cont: CheckedContinuation<Void, Error>) in
                if Task.isCancelled {
                    cont.resume(throwing: CancellationError())
                    return
                }
                if deadline <= self.now {
                    cont.resume(returning: ())
                    return
                }
                self.waiters.append((id: id, deadline: deadline, continuation: cont))
            }
        } onCancel: {
            Task { @MainActor [weak self] in
                self?.cancelWaiter(id: id)
            }
        }
    }

    private func cancelWaiter(id: UUID) {
        guard let i = waiters.firstIndex(where: { $0.id == id }) else { return }
        let waiter = waiters.remove(at: i)
        waiter.continuation.resume(throwing: CancellationError())
    }

    func advance(by duration: Duration) async {
        let (seconds, attoseconds) = duration.components
        let interval = TimeInterval(seconds) + TimeInterval(attoseconds) / 1e18
        let target = now.addingTimeInterval(interval)
        while true {
            await Task.yield()
            await Task.yield()
            guard let idx = waiters.indices.min(by: { waiters[$0].deadline < waiters[$1].deadline }),
                  waiters[idx].deadline <= target
            else { break }
            let next = waiters.remove(at: idx)
            if next.deadline > now { now = next.deadline }
            next.continuation.resume()
            await Task.yield()
            await Task.yield()
        }
        if target > now { now = target }
        await Task.yield()
        await Task.yield()
    }
}
