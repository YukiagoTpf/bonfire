import XCTest

/// Drives the running app from the command line, for checking screens by
/// hand on a simulator. Steps come in TEST_RUNNER_DRIVE, separated by ";":
///
///   launch             (re)launch the app; TEST_RUNNER_OPEN, if set, is a
///                      bonfire:// link it opens on start
///   tap:<label>        tap the element with this label or identifier (or, failing
///                      that, whose label contains it)
///   tapif:<label>      tap it if it shows within 2 seconds
///   tapxy:<x>,<y>      tap at a point (in points from the top left)
///   press:<label>      long-press it (a row's menu)
///   sbtap:<label>      tap a system alert button (e.g. "打开"), if one is up
///   home               go to the home screen (the app to the background)
///   activate           bring the app back to the front
///   terminate          quit the app (a notification then launches it cold)
///   sbpress:<text>     long-press the notification whose text contains this,
///                      showing its buttons
///   sbopen:<text>      tap the notification whose text contains this
///   sbtree:<path>      save the home screen's accessibility tree
///   type:<text>        type into the focused field
///   swipe:up|down|left|right
///   drag:<x1>,<y1>,<x2>,<y2>  drag from one point to another (a list in a popover)
///   lift:<x1>,<y1>,<x2>,<y2>  hold, then drag and drop (a board tile)
///   sbdrag:<x1>,<y1>,<x2>,<y2>  the same on the home screen (pull down
///                      Notification Center from the top edge)
///   rotate:landscape|portrait
///   wait:<seconds>
///   shot:<path>        save a screenshot on the Mac
///   tree:<path>        save the accessibility tree as text
///   expect:<title>     stop here unless a page with this title is up
///   check:<label>      note in /tmp/bonfire-checks.txt whether something
///                      with this label shows within 3 seconds (1 or 0)
///
///   TEST_RUNNER_DRIVE='tap:配对;wait:2;shot:/tmp/a.png' xcodebuild test-without-building \
///     -only-testing:BonfireUITests/Driver/testDrive ...
///
/// Without "launch" the app is brought to the front as it is.
@MainActor
final class Driver: XCTestCase {
    func testDrive() throws {
        let steps = (ProcessInfo.processInfo.environment["DRIVE"] ?? "").split(separator: ";").map(String.init)
        try XCTSkipIf(steps.isEmpty, "no DRIVE steps")
        // TEST_RUNNER_APP: a build of another bundle id (the demo).
        let app = XCUIApplication(bundleIdentifier: ProcessInfo.processInfo.environment["APP"] ?? "app.bonfire")
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        app.activate()
        for step in steps {
            let (cmd, arg) = split(step)
            switch cmd {
            case "launch":
                let env = ProcessInfo.processInfo.environment
                if let link = env["OPEN"] { app.launchEnvironment["BONFIRE_OPEN"] = link }
                // TEST_RUNNER_DEMO=1: the made-up fleet (debug builds);
                // TEST_RUNNER_ARGS: launch arguments.
                if let demo = env["DEMO"] { app.launchEnvironment["BONFIRE_DEMO"] = demo }
                if let args = env["ARGS"] { app.launchArguments = args.split(separator: " ").map(String.init) }
                app.launch()
            case "tap":
                try element(app, arg).tap()
            case "tapif":
                let e = app.descendants(matching: .any).matching(NSPredicate(format: "label == %@", arg)).firstMatch
                if e.waitForExistence(timeout: 2), e.isHittable { e.tap() }
            case "press":
                try element(app, arg).press(forDuration: 1.0)
            case "tapxy":
                let xy = arg.split(separator: ",").compactMap { Double($0) }
                app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: xy[0], dy: xy[1])).tap()
            case "sbtap":
                // Only if the alert is up.
                let b = springboard.buttons[arg]
                if b.waitForExistence(timeout: 2) { b.tap() }
            case "home":
                XCUIDevice.shared.press(.home)
            case "activate":
                app.activate()
            case "terminate":
                app.terminate()
            case "sbpress":
                let n = springboard.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", arg)).firstMatch
                guard n.waitForExistence(timeout: 60) else { throw NotFound(label: arg) }
                n.press(forDuration: 1.2)
            case "sbopen":
                let n = springboard.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", arg)).firstMatch
                guard n.waitForExistence(timeout: 60) else { throw NotFound(label: arg) }
                n.tap()
            case "sbtree":
                try springboard.debugDescription.write(toFile: arg, atomically: true, encoding: .utf8)
            case "type":
                app.typeText(arg)
            case "swipe":
                switch arg {
                case "down": app.swipeDown()
                case "left": app.swipeLeft()
                case "right": app.swipeRight()
                default: app.swipeUp()
                }
            case "drag":
                let v = arg.split(separator: ",").compactMap { Double($0) }
                let origin = app.coordinate(withNormalizedOffset: .zero)
                origin.withOffset(CGVector(dx: v[0], dy: v[1]))
                    .press(forDuration: 0.1, thenDragTo: origin.withOffset(CGVector(dx: v[2], dy: v[3])))
            case "lift":
                // Held first, then moved slowly: a drag and drop (the board).
                let v = arg.split(separator: ",").compactMap { Double($0) }
                let origin = app.coordinate(withNormalizedOffset: .zero)
                origin.withOffset(CGVector(dx: v[0], dy: v[1]))
                    .press(forDuration: 0.8, thenDragTo: origin.withOffset(CGVector(dx: v[2], dy: v[3])),
                           withVelocity: .slow, thenHoldForDuration: 0.6)
            case "sbdrag":
                let v = arg.split(separator: ",").compactMap { Double($0) }
                let origin = springboard.coordinate(withNormalizedOffset: .zero)
                origin.withOffset(CGVector(dx: v[0], dy: v[1]))
                    .press(forDuration: 0.1, thenDragTo: origin.withOffset(CGVector(dx: v[2], dy: v[3])))
            case "rotate":
                XCUIDevice.shared.orientation = arg == "landscape" ? .landscapeLeft : .portrait
            case "wait":
                Thread.sleep(forTimeInterval: Double(arg) ?? 1)
            case "shot":
                try XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: arg))
            case "expect":
                guard app.navigationBars[arg].waitForExistence(timeout: 5) else { throw NotFound(label: "page " + arg) }
            case "tree":
                try app.debugDescription.write(toFile: arg, atomically: true, encoding: .utf8)
            case "check":
                let found = app.descendants(matching: .any).matching(NSPredicate(format: "label == %@", arg)).firstMatch.waitForExistence(timeout: 3)
                let path = "/tmp/bonfire-checks.txt"
                let line = Data("\(arg)=\(found ? 1 : 0)\n".utf8)
                if let h = FileHandle(forWritingAtPath: path) {
                    h.seekToEndOfFile()
                    h.write(line)
                    h.closeFile()
                } else {
                    FileManager.default.createFile(atPath: path, contents: line)
                }
            default:
                XCTFail("unknown step \(step)")
            }
        }
    }

    private struct NotFound: Error, CustomStringConvertible {
        let label: String
        var description: String { "nothing labelled \(label)" }
    }

    private func split(_ step: String) -> (String, String) {
        guard let i = step.firstIndex(of: ":") else { return (step, "") }
        return (String(step[..<i]), String(step[step.index(after: i)...]))
    }

    private func element(_ app: XCUIApplication, _ label: String) throws -> XCUIElement {
        // Exact first; list rows read their texts as one label, so then by part.
        let contains = NSPredicate(format: "label CONTAINS %@", label)
        let candidates = [app.buttons[label], app.staticTexts[label], app.descendants(matching: .any)[label],
                          app.buttons.matching(contains).firstMatch, app.cells.matching(contains).firstMatch,
                          app.descendants(matching: .any).matching(contains).firstMatch]
        let deadline = Date().addingTimeInterval(5)
        while Date() < deadline {
            if let e = candidates.first(where: { $0.exists && $0.isHittable }) { return e }
            Thread.sleep(forTimeInterval: 0.2)
        }
        throw NotFound(label: label)
    }
}

@MainActor
final class LayoutHSmokeTests: XCTestCase {
    func testManageOpensBoardAndFirelinkUpdate() {
        continueAfterFailure = false
        let app = ProcessInfo.processInfo.environment["APP"].map { XCUIApplication(bundleIdentifier: $0) } ?? XCUIApplication()
        app.launchEnvironment["BONFIRE_DEMO"] = "1"
        app.launchEnvironment["BONFIRE_DEMO_FIRELINK"] = "v0.5.0"
        app.launch()

        let keeper = app.buttons.matching(NSPredicate(format: "label IN %@", ["Fire Keeper", "Fire Keeper，当前页"])).firstMatch
        guard keeper.waitForExistence(timeout: 15) else {
            let screenshot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
            screenshot.lifetime = .keepAlways
            add(screenshot)
            return XCTFail("Layout H did not open on Fire Keeper")
        }
        let padSidebar = app.collectionViews["Sidebar"]
        let isPad = padSidebar.exists
        if !isPad { keeper.tap() }
        let sidebar = isPad ? padSidebar : app.collectionViews.firstMatch
        let board = sidebar.buttons.matching(NSPredicate(format: "label CONTAINS %@", "plaza 看板")).firstMatch
        guard reveal(board, in: sidebar) else { return XCTFail("Manage has no plaza board") }
        board.tap()
        XCTAssertTrue(app.navigationBars["plaza"].waitForExistence(timeout: 5))
        if isPad {
            app.buttons["关闭看板"].tap()
        } else {
            app.navigationBars["plaza"].buttons.firstMatch.tap()
        }
        XCTAssertFalse(app.navigationBars["plaza"].exists)

        let update = sidebar.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Firelink 有新版")).firstMatch
        guard reveal(update, in: sidebar) else { return XCTFail("Manage has no Firelink update") }
        update.tap()
        XCTAssertTrue(app.navigationBars["Firelink 有新版"].waitForExistence(timeout: 5))
        let copy = app.buttons["复制更新命令"]
        XCTAssertTrue(copy.exists)
        copy.tap()
        XCTAssertTrue(app.buttons["已复制"].exists)
    }

    private func reveal(_ row: XCUIElement, in list: XCUIElement) -> Bool {
        for _ in 0..<5 {
            if row.exists && row.isHittable { return true }
            guard list.exists else { return false }
            list.swipeUp()
        }
        return row.exists && row.isHittable
    }
}
