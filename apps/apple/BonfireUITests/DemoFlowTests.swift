import XCTest
import UIKit

@MainActor
final class DemoFlowTests: XCTestCase {
    private let timeout: TimeInterval = 5
    private let launchTimeout: TimeInterval = 30

    func testPhoneHome() throws {
        let app = try launch(on: .phone)
        let list = app.collectionViews.firstMatch
        checkHomeSections(in: list)

        let dispatch = app.buttons["新建任务"]
        XCTAssertEqual(app.buttons.matching(identifier: "新建任务").count, 1)
        XCTAssertTrue(dispatch.isHittable)
        XCTAssertGreaterThan(dispatch.frame.midX, app.frame.midX)
        XCTAssertGreaterThan(dispatch.frame.midY, app.frame.minY + app.frame.height * 0.8)
        let footerTop = dispatch.frame.minY
        let footer = app.buttons.allElementsBoundByIndex.filter { $0.frame.midY >= footerTop && $0.isHittable }
        XCTAssertEqual(footer.map(\.label), ["新建任务"])

        openBonfireProject(in: list, app: app)
        goBack(from: "bonfire", in: app)
        XCTAssertTrue(dispatch.waitForExistence(timeout: timeout))
        XCTAssertTrue(element(list, "home.project.my-mac.proj-bonfire").isHittable)
    }

    func testPhoneDecisionSheet() throws {
        let app = try launch(on: .phone)
        tap(element(app, "home.overflow"))
        XCTAssertTrue(app.navigationBars["决定"].waitForExistence(timeout: timeout))
        let position = element(app, "decision.position")
        let title = element(app, "decision.title")
        XCTAssertTrue(position.waitForExistence(timeout: timeout))
        XCTAssertTrue(position.label.hasPrefix("4/"), "Overflow starts at card four")

        let next = app.buttons["下一张"]
        let previous = app.buttons["上一张"]
        let reject = app.buttons["拒绝这个操作"]
        XCTAssertTrue(reject.exists, "The first overflow card is the certificate permission")
        let answeredTitle = title.label
        tap(next)
        let followingTitle = title.label
        tap(previous)
        tap(reject)
        let receipt = element(app, "decision.receipt")
        XCTAssertTrue(receipt.waitForExistence(timeout: 2), "Answer must show a receipt")
        XCTAssertEqual(receipt.label, "已拒绝")
        XCTAssertTrue(receipt.waitForNonExistence(timeout: timeout))
        XCTAssertEqual(title.label, followingTitle, "Advance to the next pending card")
        tap(previous)
        XCTAssertNotEqual(title.label, answeredTitle)
        XCTAssertFalse(reject.exists)

        let draft = element(app, "decision.draft")
        page(toward: next, until: draft, position: position)
        expandSheet(in: app)
        let draftTitle = title.label
        draft.tap()
        draft.typeText("Verify staging first")
        tap(previous)
        XCTAssertNotEqual(title.label, draftTitle)
        XCTAssertFalse(draft.exists)
        XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: timeout))
        tap(next)
        XCTAssertEqual(title.label, draftTitle)
        XCTAssertEqual(draft.value as? String, "Verify staging first")

    }

    func testPhoneDispatchSheet() throws {
        let app = try launch(on: .phone)
        tap(app.buttons["新建任务"])
        let send = app.buttons["dispatch.send"]
        XCTAssertTrue(send.waitForExistence(timeout: timeout))
        XCTAssertFalse(send.isEnabled, "Empty dispatch cannot be sent")
        assertDispatchSwitchBelowNavBar(in: app, context: "medium keeper")

        let keeperPrompt = element(app, "dispatch.prompt")
        let draft = "Check build \(UUID().uuidString.prefix(6))"
        tap(keeperPrompt)
        keeperPrompt.typeText(draft)
        XCTAssertTrue(send.isEnabled)
        assertDispatchSwitchBelowNavBar(in: app, context: "medium keeper with draft")

        tap(app.buttons["dispatch.target"])
        let picker = app.navigationBars["选择 Keeper"]
        XCTAssertTrue(picker.waitForExistence(timeout: timeout))
        XCTAssertTrue(app.buttons.containing(.staticText, identifier: "bonfire").firstMatch.exists)
        tap(picker.buttons["关闭"])
        assertDispatchSwitchBelowNavBar(in: app, context: "medium keeper after target picker")

        tap(app.buttons["自己开"])
        let manualPrompt = app.textFields.firstMatch
        XCTAssertTrue(manualPrompt.waitForExistence(timeout: timeout))
        XCTAssertEqual(manualPrompt.value as? String, draft)
        assertDispatchSwitchBelowNavBar(in: app, context: "medium manual")

        tap(app.buttons["给 Keeper"])
        XCTAssertTrue(keeperPrompt.waitForExistence(timeout: timeout))
        XCTAssertEqual(keeperPrompt.value as? String, draft)
        assertDispatchSwitchBelowNavBar(in: app, context: "medium keeper after return")

        expandSheet(in: app)
        tap(app.buttons["自己开"])
        XCTAssertTrue(manualPrompt.waitForExistence(timeout: timeout))
        assertDispatchSwitchBelowNavBar(in: app, context: "large manual")
        tap(app.buttons["给 Keeper"])
        XCTAssertTrue(keeperPrompt.waitForExistence(timeout: timeout))
        assertDispatchSwitchBelowNavBar(in: app, context: "large keeper")
    }

    func testPhoneSession() throws {
        let app = try launch(on: .phone)
        let goal = "导出 CSV 提速并加分页"
        func openCSV() {
            tap(element(app, "home.overflow"))
            let position = element(app, "decision.position")
            XCTAssertTrue(position.waitForExistence(timeout: timeout))
            let csv = app.staticTexts.matching(identifier: "decision.title")
                .matching(NSPredicate(format: "label == %@", goal)).firstMatch
            page(toward: app.buttons["下一张"], until: csv, position: position)
            tap(app.buttons["打开会话"])
            XCTAssertTrue(app.navigationBars[goal].waitForExistence(timeout: timeout))
        }
        openCSV()
        let composer = app.textFields.firstMatch
        let draft = "Draft \(UUID().uuidString.prefix(6))"
        tap(composer)
        composer.typeText(draft)
        let typed = try XCTUnwrap(composer.value as? String)
        XCTAssertTrue(typed.contains(draft))
        goBack(from: goal, in: app)
        openCSV()
        XCTAssertEqual(composer.value as? String, typed)

        let option = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "先不推")).firstMatch
        tap(option)
        XCTAssertTrue(option.waitForNonExistence(timeout: timeout), "Resolved card must leave the card zone")
        let finalReply = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "CI 通过。要推到 main 吗？")).firstMatch
        XCTAssertTrue(finalReply.waitForExistence(timeout: timeout), "Final reply must be rendered without opening a process fold")
        XCTAssertTrue(finalReply.isHittable, "Final reply is visible in the transcript")
    }

    func testPhonePermissionDockHugsContent() throws {
        try XCTSkipUnless(UIDevice.current.userInterfaceIdiom == .phone, "Runs on iPhone only")
        continueAfterFailure = false
        XCUIDevice.shared.orientation = .portrait
        let app = XCUIApplication()
        app.launchEnvironment["BONFIRE_DEMO"] = "1"
        app.launchEnvironment["BONFIRE_UI_TEST"] = "1"
        app.launchEnvironment["BONFIRE_DEMO_OPEN_SESSION"] = "my-pc/native/claude:lg"
        app.launch()

        let dock = element(app, "session.cardDock")
        XCTAssertTrue(dock.waitForExistence(timeout: timeout), "Permission card dock must appear")
        XCTAssertGreaterThan(dock.frame.height, 120, "Dock card must render its permission content")
        XCTAssertLessThan(
            dock.frame.height,
            app.frame.height * 0.40,
            "Short permission card dock should hug content (< 40% of screen), got \(dock.frame.height) / \(app.frame.height)"
        )
        XCTAssertTrue(app.buttons["允许这一次"].isHittable)
        XCTAssertTrue(app.buttons["拒绝这个操作"].isHittable)
    }

    func testPhoneQuestionOtherAnswerKeepsFocusAndDockIdentity() throws {
        try XCTSkipUnless(UIDevice.current.userInterfaceIdiom == .phone, "Runs on iPhone only")
        continueAfterFailure = false
        XCUIDevice.shared.orientation = .portrait
        let app = XCUIApplication()
        app.launchEnvironment["BONFIRE_DEMO"] = "1"
        app.launchEnvironment["BONFIRE_UI_TEST"] = "1"
        app.launchEnvironment["BONFIRE_DEMO_OPEN_SESSION"] = "my-mac/native/claude:l22"
        app.launch()

        let dock = element(app, "session.cardDock")
        XCTAssertTrue(dock.waitForExistence(timeout: timeout), "Question card dock must exist before tapping")

        let otherButton = app.buttons["其他回答…"]
        if !otherButton.isHittable {
            dock.swipeUp()
        }
        tap(otherButton)

        let answerField = element(dock, "question.otherField")
        XCTAssertTrue(answerField.waitForExistence(timeout: timeout), "Other-answer text field must appear")
        if !answerField.isHittable {
            dock.swipeUp()
        }
        answerField.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: timeout), "Keyboard must open for card field")

        let sample = "JP only"
        answerField.typeText(sample)
        XCTAssertTrue(app.keyboards.firstMatch.exists, "Keyboard must stay up while typing in the card dock")
        let value = try XCTUnwrap(answerField.value as? String)
        XCTAssertTrue(value.contains(sample), "Card text field must keep typed text, got: \(value)")
        XCTAssertTrue(dock.exists, "Same card dock identity must remain mounted after keyboard opens")
    }

    func testPhoneInterruptedFlowAndMachineHiddenSessions() throws {
        let app = try launch(on: .phone)

        // Pane-unverified demo sessions must never appear on Home.
        XCTAssertFalse(app.staticTexts["排查 iOS 推送证书轮换"].exists, "Hidden pane-unverified session must not appear on Home")
        XCTAssertFalse(app.staticTexts["优化 SQLite 批量索引脚本"].exists, "Hidden pane-unverified session must not appear on Home")

        // 1) Tap light 「处理」 button on the interrupted Leader with an interrupted task (claude:l-int).
        let handleLeader = element(app, "home.needAction.my-mac/native/claude:l-int|error|")
        XCTAssertTrue(handleLeader.waitForExistence(timeout: timeout), "Single interrupted Leader row must have a light 处理 button")
        XCTAssertEqual(handleLeader.label, "处理 补齐断线重连与任务恢复")
        tap(handleLeader)

        XCTAssertTrue(app.navigationBars["决定"].waitForExistence(timeout: timeout))
        let abandon = app.buttons["decision.interrupted.abandon"]
        let markDone = app.buttons["decision.interrupted.markDone"]
        let resume = app.buttons["decision.interrupted.resume"]
        XCTAssertTrue(abandon.waitForExistence(timeout: timeout), "Interrupted-task Leader must offer 放弃")
        XCTAssertTrue(markDone.waitForExistence(timeout: timeout), "Interrupted-task Leader must offer 标为完成")
        XCTAssertTrue(resume.waitForExistence(timeout: timeout), "Interrupted-task Leader must offer 恢复会话")
        XCTAssertFalse(app.buttons["decision.interrupted.ack"].exists, "Interrupted-task Leader must not offer 知道了")
        XCTAssertFalse(app.buttons["decision.interrupted.ackAll"].exists, "Single interrupted card must not show batch actions")

        tap(markDone)
        let receipt = element(app, "decision.receipt")
        XCTAssertTrue(receipt.waitForExistence(timeout: 2), "Marking interrupted task done must show receipt")
        XCTAssertEqual(receipt.label, "已标为完成")
        XCTAssertTrue(receipt.waitForNonExistence(timeout: timeout))

        // 2) Queue advances to the solo interrupted session (claude:s-int): light 知道了 (left) + 恢复会话 (right).
        let ack = app.buttons["decision.interrupted.ack"]
        XCTAssertTrue(ack.waitForExistence(timeout: timeout), "Ordinary interrupted card must offer 知道了")
        XCTAssertTrue(resume.waitForExistence(timeout: timeout), "Ordinary interrupted card must offer 恢复会话")
        XCTAssertLessThan(ack.frame.midX, resume.frame.midX, "Dismiss (知道了) belongs on the left, resume (恢复会话) on the right")
        tap(ack)
        XCTAssertTrue(receipt.waitForExistence(timeout: 2), "Acknowledging interruption must show receipt")
        XCTAssertEqual(receipt.label, "知道了")
        XCTAssertTrue(receipt.waitForNonExistence(timeout: timeout))

        tap(app.navigationBars["决定"].buttons["关闭"])
        XCTAssertTrue(element(app, "home.needs").waitForExistence(timeout: timeout))

        // Open my-mac Machine page and expand the hidden pane-unverified sessions disclosure.
        let list = app.collectionViews.firstMatch
        let details = app.buttons["my-mac 的详情"]
        reveal(details, in: list)
        tap(details)
        XCTAssertTrue(app.navigationBars["my-mac"].waitForExistence(timeout: timeout))

        let machineList = app.collectionViews.firstMatch
        let disclosure = element(app, "machine.hiddenPaneSessions")
        reveal(disclosure, in: machineList)
        XCTAssertTrue(disclosure.waitForExistence(timeout: timeout), "Machine page must show hidden pane-unverified disclosure")
        XCTAssertEqual(disclosure.label, "2 个会话认不出窗格，已隐藏")
        tap(disclosure)

        let hiddenTitle1 = app.staticTexts["排查 iOS 推送证书轮换"]
        reveal(hiddenTitle1, in: machineList)
        XCTAssertTrue(hiddenTitle1.waitForExistence(timeout: timeout))
        XCTAssertTrue(app.staticTexts["优化 SQLite 批量索引脚本"].exists)
        XCTAssertTrue(app.staticTexts["在电脑上的 herdr 里打开它们；同一个文件夹里只开一个 Codex 就能认出来。"].exists)
    }

    func testPhoneInterruptedBatchFlow() throws {
        try XCTSkipUnless(UIDevice.current.userInterfaceIdiom == .phone, "Runs on iPhone only")
        continueAfterFailure = false
        XCUIDevice.shared.orientation = .portrait
        let app = XCUIApplication()
        app.launchEnvironment["BONFIRE_DEMO"] = "1"
        app.launchEnvironment["BONFIRE_UI_TEST"] = "1"
        app.launchEnvironment["BONFIRE_DEMO_TROUBLE"] = "batch"
        app.launch()

        let home = element(app, "home.needs")
        XCTAssertTrue(home.waitForExistence(timeout: launchTimeout), "Demo home must appear in batch trouble mode")

        let batchRow = element(app, "home.need.batch.demo-restart-1")
        XCTAssertTrue(batchRow.waitForExistence(timeout: timeout), "Restart batch must render as one ordinary row")
        XCTAssertTrue(batchRow.label.contains("herdr 重启，2 个会话已中断"), "Batch row must use F19 title, got: \(batchRow.label)")
        XCTAssertTrue(batchRow.label.contains("清理过期文档缓存"), "Batch row subtitle must list member names")
        XCTAssertTrue(batchRow.label.contains("排查每日对账脚本超时"), "Batch row subtitle must list member names")
        XCTAssertFalse(app.buttons["全部恢复"].exists, "Boxed batch 全部恢复 button must be retired from Home")

        let handleBatch = element(app, "home.needBatchAction.demo-restart-1")
        XCTAssertTrue(handleBatch.waitForExistence(timeout: timeout), "Batch row must have one light 处理 button")
        tap(handleBatch)

        XCTAssertTrue(app.navigationBars["决定"].waitForExistence(timeout: timeout))
        let ack = app.buttons["decision.interrupted.ack"]
        let resume = app.buttons["decision.interrupted.resume"]
        let ackAll = app.buttons["decision.interrupted.ackAll"]
        let resumeAll = app.buttons["decision.interrupted.resumeAll"]
        XCTAssertTrue(ack.waitForExistence(timeout: timeout))
        XCTAssertTrue(resume.waitForExistence(timeout: timeout))
        XCTAssertTrue(ackAll.waitForExistence(timeout: timeout), "Batch member card must show quiet 都知道了")
        XCTAssertTrue(resumeAll.waitForExistence(timeout: timeout), "Batch member card must show quiet 全部恢复")

        tap(ackAll)
        let receipt = element(app, "decision.receipt")
        XCTAssertTrue(receipt.waitForExistence(timeout: 2), "Batch 都知道了 must show receipt")
        XCTAssertEqual(receipt.label, "已全部标为知道了")
        XCTAssertTrue(receipt.waitForNonExistence(timeout: timeout))
        XCTAssertFalse(ackAll.exists, "Queue must advance past all batch members after 都知道了")
    }

    func testPadSidebarAndProjectLink() throws {
        let app = try launch(on: .pad)
        let sidebar = app.collectionViews["Sidebar"]
        checkHomeSections(in: sidebar)
        openBonfireProject(in: sidebar, app: app)
        let keeper = element(sidebar, "home.keeper")
        XCTAssertTrue(keeper.isHittable, "Selecting a project keeps the sidebar on screen")

        app.open(try XCTUnwrap(URL(string: "bonfire://project/demo/proj-quiz")))
        XCTAssertTrue(app.navigationBars["quiz-plugin"].waitForExistence(timeout: timeout), "Project URL opens the target detail")
        XCTAssertTrue(keeper.isHittable)
    }

    func testPadDispatchSheet() throws {
        let app = try launch(on: .pad)
        tap(app.buttons["新建任务"])
        let send = app.buttons["dispatch.send"]
        XCTAssertTrue(send.waitForExistence(timeout: timeout))
        XCTAssertFalse(send.isEnabled, "Empty dispatch cannot be sent")
        assertDispatchSwitchBelowNavBar(in: app, context: "pad keeper")

        let keeperPrompt = element(app, "dispatch.prompt")
        let draft = "Check pad \(UUID().uuidString.prefix(6))"
        tap(keeperPrompt)
        keeperPrompt.typeText(draft)
        XCTAssertTrue(send.isEnabled)

        tap(app.buttons["自己开"])
        let manualPrompt = app.textFields.firstMatch
        XCTAssertTrue(manualPrompt.waitForExistence(timeout: timeout))
        XCTAssertEqual(manualPrompt.value as? String, draft)
        assertDispatchSwitchBelowNavBar(in: app, context: "pad manual")

        tap(app.buttons["给 Keeper"])
        XCTAssertTrue(keeperPrompt.waitForExistence(timeout: timeout))
        XCTAssertEqual(keeperPrompt.value as? String, draft)
        assertDispatchSwitchBelowNavBar(in: app, context: "pad keeper after return")
    }

    private func launch(on idiom: UIUserInterfaceIdiom) throws -> XCUIApplication {
        try XCTSkipUnless(UIDevice.current.userInterfaceIdiom == idiom, "Runs on a different device family")
        continueAfterFailure = false
        XCUIDevice.shared.orientation = idiom == .pad ? .landscapeLeft : .portrait
        let app = XCUIApplication()
        app.launchEnvironment["BONFIRE_DEMO"] = "1"
        app.launchEnvironment["BONFIRE_UI_TEST"] = "1"
        app.launch()
        // A cold simulator can take well over `timeout` to show the demo home on the first launch;
        // wait for it once here so the steps below keep their short timeouts.
        let home = element(app, "home.needs")
        if !home.waitForExistence(timeout: launchTimeout) {
            // Keep what was on screen so a failure here can be diagnosed from the result bundle.
            let shot = XCTAttachment(screenshot: app.screenshot())
            shot.name = "launch-without-home"
            shot.lifetime = .keepAlways
            add(shot)
            let tree = XCTAttachment(string: app.debugDescription)
            tree.name = "launch-without-home-tree"
            tree.lifetime = .keepAlways
            add(tree)
            XCTFail("Demo home must appear after launch")
        }
        return app
    }

    private func checkHomeSections(in list: XCUIElement) {
        let needs = element(list, "home.needs")
        XCTAssertTrue(needs.waitForExistence(timeout: timeout))
        let needRows = list.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH %@", "home.need."))
        XCTAssertEqual(needRows.count, 3, "Home shows only the first three decisions")
        let overflow = element(list, "home.overflow")
        let keeper = element(list, "home.keeper")
        let machine = element(list, "home.machine.my-mac")
        let project = element(list, "home.project.my-mac.proj-bonfire")
        let solo = element(list, "home.solo.my-mac")
        XCTAssertTrue(overflow.exists)
        let total = needs.label.split(separator: " ").last.flatMap { Int($0) } ?? 0
        XCTAssertGreaterThan(total, 3)
        XCTAssertTrue(overflow.label.hasPrefix("还有 \(total - 3) 项"))
        assertOrder([needs] + needRows.allElementsBoundByIndex + [overflow, keeper, machine], in: list)
        XCTAssertEqual(machine.value as? String, "已展开")
        assertOrder([project, solo], in: list)
    }

    private func assertOrder(_ rows: [XCUIElement], in list: XCUIElement) {
        var previous = rows[0]
        for row in rows.dropFirst() {
            reveal(row, in: list)
            XCTAssertTrue(previous.exists)
            XCTAssertLessThan(previous.frame.midY, row.frame.midY, "\(previous.label) should precede \(row.label)")
            previous = row
        }
    }

    private func openBonfireProject(in list: XCUIElement, app: XCUIApplication) {
        let project = element(list, "home.project.my-mac.proj-bonfire")
        reveal(project, in: list)
        tap(project)
        XCTAssertTrue(app.navigationBars["bonfire"].waitForExistence(timeout: timeout))
    }

    private func goBack(from title: String, in app: XCUIApplication) {
        tap(app.navigationBars[title].buttons.firstMatch)
    }

    private func page(toward button: XCUIElement, until item: XCUIElement, position: XCUIElement) {
        let count = position.label.split(separator: "/").last.flatMap { Int($0) } ?? 0
        for _ in 0..<count {
            if item.exists || !button.isEnabled { break }
            button.tap()
        }
        XCTAssertTrue(item.exists, "Could not find \(item) in the decision queue")
    }

    private func element(_ root: XCUIElement, _ id: String) -> XCUIElement {
        root.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    private func assertDispatchSwitchBelowNavBar(in app: XCUIApplication, context: String) {
        let navBar = app.navigationBars["新建任务"]
        let keeperButton = app.buttons["给 Keeper"]
        let manualButton = app.buttons["自己开"]
        XCTAssertTrue(navBar.waitForExistence(timeout: timeout), "\(context): missing dispatch navigation bar")
        XCTAssertTrue(keeperButton.waitForExistence(timeout: timeout), "\(context): missing Keeper segment")
        XCTAssertTrue(manualButton.waitForExistence(timeout: timeout), "\(context): missing manual segment")
        XCTAssertGreaterThanOrEqual(
            keeperButton.frame.minY,
            navBar.frame.maxY,
            "\(context): mode switch overlaps navigation bar (switch minY \(keeperButton.frame.minY) < nav maxY \(navBar.frame.maxY))"
        )
        XCTAssertGreaterThanOrEqual(
            manualButton.frame.minY,
            navBar.frame.maxY,
            "\(context): mode switch overlaps navigation bar (switch minY \(manualButton.frame.minY) < nav maxY \(navBar.frame.maxY))"
        )
        XCTAssertTrue(keeperButton.isHittable, "\(context): Keeper segment must be hittable")
        XCTAssertTrue(manualButton.isHittable, "\(context): manual segment must be hittable")
    }

    private func expandSheet(in app: XCUIApplication) {
        let grabber = app.buttons["Sheet Grabber"]
        XCTAssertTrue(grabber.exists)
        grabber.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.1)))
    }

    private func reveal(_ row: XCUIElement, in list: XCUIElement) {
        for _ in 0..<5 {
            if row.exists && row.isHittable { return }
            list.swipeUp()
        }
        XCTAssertTrue(row.exists && row.isHittable, "Could not reveal \(row)")
    }

    private func tap(_ item: XCUIElement) {
        XCTAssertTrue(item.exists || item.waitForExistence(timeout: timeout), "Missing \(item)")
        item.tap()
    }
}
