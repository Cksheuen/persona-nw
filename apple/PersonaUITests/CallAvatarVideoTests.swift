import XCTest

/// The voice avatar's video on the call screen (#29298, docs/apple/calls.md "The avatar's video"), against
/// scripts/mock/mock_hub.py with MOCK_VOICE=1, whose voice extension has a made-up talking face when asked
/// (`/mock/voice2?avatar=on`: a teal face between replies, an orange one while it speaks, scripts/mock/avatar):
///   MOCK_VOICE=1 PORT=<port> python3 scripts/mock/mock_hub.py
///   TEST_RUNNER_PERSONA_VOICE_HUB=http://127.0.0.1:<port>
///   TEST_RUNNER_PERSONA_SHOTS=<dir>     screenshots and avatar-flow.json, for the PR
/// A real call on the Simulator's stand-in for the system's calls, as `CallScreenTests`' real path (the Simulator
/// records through the Mac's microphone). What shows is read off the screen's pixels where the avatar is: the face's
/// colours are the mock's, the assistant's own picture has neither.
final class CallAvatarVideoTests: XCTestCase {
    private static let main = ["-app.tab", "assistant", "-tab", "assistant", "-openAssistant", "server/b2e4d6f8-0000-4000-8000-000000000001"]

    /// An iPad has no phone icon for a system call (its phone icon is the voice chat in the app): the call is placed as
    /// Siri, Shortcuts, Recents and urgent calls place it (`-openOwnerCall`), on the same call screen.
    @MainActor private static var pad: Bool { UIDevice.current.userInterfaceIdiom == .pad }

    override func setUpWithError() throws {
        continueAfterFailure = false
        // `PERSONA_ORIENTATION=landscape` (TEST_RUNNER_ in xcodebuild's environment): the call screen turned, on an iPad.
        if ProcessInfo.processInfo.environment["PERSONA_ORIENTATION"] == "landscape" { XCUIDevice.shared.orientation = .landscapeLeft }
    }

    override func tearDownWithError() throws {
        if let hub = try? hub { _ = try? get(hub, "/mock/voice2?avatar=off&avatar_video=on&avatar_reply=off&avatar_answer=200&avatar_pause=500") }
        if XCUIDevice.shared.orientation != .portrait { XCUIDevice.shared.orientation = .portrait }
    }

    private var hub: String {
        get throws {
            guard let hub = ProcessInfo.processInfo.environment["PERSONA_VOICE_HUB"] else {
                throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_VOICE=1 (PERSONA_VOICE_HUB)")
            }
            return hub
        }
    }

    @discardableResult private func get(_ hub: String, _ path: String) throws -> [String: Any] {
        let data = try Data(contentsOf: URL(string: hub + path)!)
        return try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
    }

    @MainActor private func launch(largest: Bool = false) throws -> XCUIApplication {
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + (try hub).addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-AppleLanguages", "(zh-Hans)", "-UIPreferredContentSizeCategoryName",
                               largest ? "UICTContentSizeCategoryAccessibilityXXXL" : "UICTContentSizeCategoryL"] + Self.main
            + (Self.pad ? ["-openOwnerCall", "YES"] : [])
        app.launchPinned()
        let board = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["允许", "Allow"] where board.buttons[label].waitForExistence(timeout: 2) { // i18n-ignore: the system's own button
            board.buttons[label].tap()
        }
        return app
    }

    /// The whole screen: the app's own screenshot comes out garbled on an iPad turned to landscape, and holds only part
    /// of the screen for a window that is not the screen's.
    @MainActor private func shot(_ name: String, _ app: XCUIApplication) {
        let image = Self.upright(XCUIScreen.main.screenshot().image)
        let attachment = XCTAttachment(image: image)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"], let png = image.pngData() else { return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? png.write(to: URL(fileURLWithPath: dir + "/\(name).png"))
    }

    /// A screenshot drawn the way the screen is turned: turned to landscape, its pixels come in the device's own
    /// orientation, and the app's frames would not find what they name in them.
    @MainActor private static func upright(_ image: UIImage) -> UIImage {
        guard image.imageOrientation != .up else { return image }
        let format = UIGraphicsImageRendererFormat()
        format.scale = image.scale
        return UIGraphicsImageRenderer(size: image.size, format: format).image { _ in image.draw(at: .zero) }
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any)[id].firstMatch
    }

    /// A call to the main conversation from its phone icon (on an iPad, placed at launch: `pad`), on the call screen and
    /// connected.
    @MainActor private func call(_ app: XCUIApplication) {
        if !Self.pad {
            let icon = element(app, "shell-composer-voice")
            XCTAssertTrue(icon.waitForExistence(timeout: 90), "no phone icon:\n\(app.debugDescription)")
            sleep(2)
            icon.tap()
        }
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let allow = springboard.buttons.matching(NSPredicate(format: "label IN %@", ["Allow", "允许"])).firstMatch // i18n-ignore: the system's own button
        if allow.waitForExistence(timeout: 5) { allow.tap() }
        XCTAssertTrue(element(app, "call-screen").waitForExistence(timeout: Self.pad ? 90 : 15), "no call screen\n\(app.debugDescription)")
        topFrame = .zero
        XCTAssertTrue(element(app, "call-duration").waitForExistence(timeout: 30),
                      "the call never connected (the Simulator must be allowed to record, docs/operations/testing.md)\n\(app.debugDescription)")
    }

    /// What the avatar's place shows: the mock's idle face (teal), its speaking face (orange), or neither (the assistant's
    /// own picture). Read off the pixels in a box at the top of the avatar's place, under Minimize: the round head's and
    /// the large video's tops are both there (the name under it moves with the video's size).
    enum Face: String {
        case idle, speaking, own
    }

    /// Minimize's frame and the screen's width, read once a call is up: every query takes a snapshot of the app's
    /// accessibility tree on its main thread, which would hold up the very pictures being looked at.
    private var topFrame = CGRect.zero
    private var screenWidth: CGFloat = 0

    /// The screenshot's pixels in `box` (points), and the screen's scale.
    @MainActor private func pixels(_ app: XCUIApplication, _ box: (CGRect, CGFloat) -> CGRect) -> (pixels: [UInt8], width: Int, scale: CGFloat)? {
        if topFrame.width == 0 {
            topFrame = element(app, "call-minimise").frame
            screenWidth = app.frame.width
        }
        let image = Self.upright(XCUIScreen.main.screenshot().image)
        guard let cg = image.cgImage, topFrame.width > 0, screenWidth > 0 else { return nil }
        let scale = CGFloat(cg.width) / screenWidth
        let area = box(topFrame, screenWidth)
        let crop = CGRect(x: area.minX * scale, y: area.minY * scale, width: area.width * scale, height: area.height * scale).integral
        guard let part = cg.cropping(to: crop) else { return nil }
        let w = part.width, h = part.height
        var pixels = [UInt8](repeating: 0, count: w * h * 4)
        let ctx = CGContext(data: &pixels, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4,
                            space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)
        ctx?.draw(part, in: CGRect(x: 0, y: 0, width: w, height: h))
        return (pixels, w, scale)
    }

    private static func isTeal(_ p: ArraySlice<UInt8>) -> Bool {
        let r = Int(p[p.startIndex]), g = Int(p[p.startIndex + 1]), b = Int(p[p.startIndex + 2])
        return r < 60 && (120...185).contains(g) && (125...195).contains(b)
    }

    private static func isOrange(_ p: ArraySlice<UInt8>) -> Bool {
        let r = Int(p[p.startIndex]), g = Int(p[p.startIndex + 1]), b = Int(p[p.startIndex + 2])
        return r > 200 && (80...160).contains(g) && b < 70
    }

    /// The top of the avatar's place: under Minimize's row and the page's gap (`Theme.Space.l`).
    private static let placeGap: CGFloat = 16

    @MainActor private func face(_ app: XCUIApplication) -> Face {
        guard let read = pixels(app, { top, width in
            CGRect(x: width / 2 - 30, y: top.maxY + Self.placeGap + 8, width: 60, height: 40)
        }) else { return .own }
        let pixels = read.pixels, w = read.width, h = pixels.count / 4 / max(w, 1)
        var teal = 0, orange = 0
        for i in stride(from: 0, to: pixels.count, by: 4) {
            if Self.isTeal(pixels[i..<i + 3]) { teal += 1 }
            if Self.isOrange(pixels[i..<i + 3]) { orange += 1 }
        }
        // The mock's faces fill the avatar's circle with their colour; the assistant's own picture has at most a dot of it.
        let enough = w * h / 4
        if orange > enough, orange > teal { return .speaking }
        if teal > enough { return .idle }
        return .own
    }

    /// Waits up to `timeout` for the avatar's place to show `want`.
    @MainActor private func wait(for want: Face, _ app: XCUIApplication, timeout: TimeInterval = 15) -> Bool {
        let deadline = Date.now.addingTimeInterval(timeout)
        while Date.now < deadline {
            if face(app) == want { return true }
            Thread.sleep(forTimeInterval: 0.25)
        }
        shot("avatar-no-\(want.rawValue)-face", app)
        return false
    }

    /// The avatar on a call: negotiated (Show Avatar on the call screen, on), its idle face as it comes, its speaking face
    /// while the voice speaks, Interrupt Voice in a pause between its words, its last idle face at once after it and
    /// nothing of the cut reply (the mock sends its pictures on until 300 ms after the avatar's answer to the clear), the
    /// assistant's own picture when the pictures stop and again with Show Avatar off, and the video asked for only while
    /// the call screen shows (minimised: `avatar_view` off).
    @MainActor func testTheAvatarsVideoOnACall() throws {
        let hub = try hub
        try get(hub, "/mock/voice2?avatar=on&avatar_video=on&avatar_reply=off")
        let app = try launch()
        call(app)
        let start = try XCTUnwrap((try get(hub, "/mock/voice2")["starts"] as? [[String: Any]])?.last)
        XCTAssertEqual(start["avatar"] as? [String: [String]], ["video": ["h264"], "audio": ["opus"]])
        let toggle = element(app, "call-avatar-switch")
        XCTAssertTrue(toggle.waitForExistence(timeout: 10), "no Show Avatar\n\(app.debugDescription)")
        XCTAssertEqual(toggle.value as? String, "1", "Show Avatar is a switch, on by default")
        XCTAssertTrue(wait(for: .idle, app), "no idle face")
        shot("avatar-idle", app)

        // The reply pauses 4 s between its words 1 s into its voice (Opus sends nothing then, 5.13).
        try get(hub, "/mock/voice2?avatar_pause=4000&avatar_reply=on")
        XCTAssertTrue(wait(for: .speaking, app, timeout: 8), "no speaking face")
        shot("avatar-speaking", app)
        // Interrupt Voice: the avatar is a button while the reply speaks, in a pause between its words too, though the
        // player ran dry. One tap there cuts it off. The avatar answers the clear 1.5 s later, and its cut reply's
        // pictures come until 300 ms after that (5.13): hidden, while its last idle picture shows.
        try get(hub, "/mock/voice2?avatar_answer=1500")
        let paused = Date.now
        while try get(hub, "/mock/voice2")["avatar_pausing"] as? Bool != true {
            XCTAssertLessThan(Date.now.timeIntervalSince(paused), 8, "the reply never paused")
            Thread.sleep(forTimeInterval: 0.05)
        }
        // Well past the player's lead: nothing left to play.
        Thread.sleep(forTimeInterval: 1)
        XCTAssertEqual(try get(hub, "/mock/voice2")["avatar_pausing"] as? Bool, true, "the pause ended before the tap")
        XCTAssertTrue(app.buttons["call-avatar"].exists, "no Interrupt Voice in a pause between the avatar's words\n\(app.debugDescription)")
        let interrupts = try get(hub, "/mock/voice2")["interrupts"] as? Int ?? 0
        app.buttons["call-avatar"].tap()
        let cut = Date.now
        while try get(hub, "/mock/voice2")["interrupts"] as? Int ?? 0 == interrupts, Date.now.timeIntervalSince(cut) < 2 {
            Thread.sleep(forTimeInterval: 0.05)
        }
        XCTAssertEqual(try get(hub, "/mock/voice2")["interrupts"] as? Int ?? 0, interrupts + 1, "one tap in the pause did not interrupt")
        try get(hub, "/mock/voice2?avatar_pause=500")
        var after: [String] = []
        while Date.now.timeIntervalSince(cut) < 2 {
            let seen = face(app)
            after.append(seen.rawValue)
            if Date.now.timeIntervalSince(cut) > 0.6 {
                XCTAssertEqual(seen, .idle, "not the idle face \(Int(Date.now.timeIntervalSince(cut) * 1000)) ms after the clear, its cut reply's pictures still coming: \(after)")
            }
            Thread.sleep(forTimeInterval: 0.1)
        }
        try get(hub, "/mock/voice2?avatar_answer=200")
        XCTAssertTrue(wait(for: .idle, app, timeout: 5), "the idle face did not come back after the clear")
        shot("avatar-after-clear", app)
        var log = try get(hub, "/mock/voice2")
        XCTAssertFalse((log["avatar_clears"] as? [Int] ?? []).isEmpty, "no clear")
        XCTAssertGreaterThanOrEqual((log["avatar_sent"] as? [String: Int])?["stale"] ?? 0, 1, "no late pictures to drop")

        // The pictures stop: the assistant's own picture after a second; back, the face again.
        try get(hub, "/mock/voice2?avatar_video=stop")
        XCTAssertTrue(wait(for: .own, app, timeout: 5), "the video did not give way when its pictures stopped")
        sleep(1) // settled
        shot("avatar-stalled", app)
        try get(hub, "/mock/voice2?avatar_video=on")
        XCTAssertTrue(wait(for: .idle, app), "the face did not come back")

        // Show Avatar off: the assistant's own picture, and the hub is told nobody views it.
        toggle.tap()
        XCTAssertTrue(wait(for: .own, app, timeout: 5), "the video stayed with Show Avatar off")
        XCTAssertEqual(toggle.value as? String, "0")
        sleep(1) // settled: the video shrinks into the round head's place as it fades
        shot("avatar-switch-off", app)
        log = try get(hub, "/mock/voice2")
        XCTAssertEqual((log["avatar_views"] as? [Bool])?.last, false)
        toggle.tap()
        XCTAssertTrue(wait(for: .idle, app), "the face did not come back with Show Avatar on")

        // Minimised: nobody sees it, the hub stops the video; back, it comes again.
        app.buttons["call-minimise"].tap()
        XCTAssertTrue(app.buttons["call-return-bar"].waitForExistence(timeout: 10), "no bar back to the call")
        sleep(1)
        log = try get(hub, "/mock/voice2")
        XCTAssertEqual((log["avatar_views"] as? [Bool])?.last, false, "the video was still asked for while minimised")
        let sockets = log["avatar_sockets"] as? Int ?? 0
        app.buttons["call-return-bar"].tap()
        XCTAssertTrue(wait(for: .idle, app), "the face did not come back on the call screen")
        log = try get(hub, "/mock/voice2")
        XCTAssertEqual((log["avatar_views"] as? [Bool])?.last, true)
        XCTAssertGreaterThan(log["avatar_sockets"] as? Int ?? 0, sockets, "a new video socket on the way back")
        if let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] {
            let record: [String: Any] = ["after_clear": after, "views": log["avatar_views"] ?? [], "sockets": log["avatar_sockets"] ?? 0,
                                         "sent": log["avatar_sent"] ?? [:], "clears": log["avatar_clears"] ?? []]
            let data = try JSONSerialization.data(withJSONObject: record, options: [.prettyPrinted, .sortedKeys])
            try data.write(to: URL(fileURLWithPath: dir + "/avatar-flow.json"))
        }
        app.buttons["call-end"].tap()
        XCTAssertTrue(element(app, "call-screen").waitForNonExistence(timeout: 15), "the ended call stayed")
        app.terminate()
    }

    /// The assistant's own picture stands in whenever the avatar does not speak (5.13): a reply the avatar did not answer
    /// in time comes as the extension's PCM, with the avatar still live (also one whose start came first, going on as PCM
    /// inside that reply); a packet lost on its way ends a run and the
    /// pictures come back from the next keyframe; the avatar leaving the room turns it off (lost). A session that failed
    /// before `ready` (off, create_failed) shows Show Avatar and the assistant's own picture.
    @MainActor func testTheAssistantsOwnPictureStandsIn() throws {
        let hub = try hub
        try get(hub, "/mock/voice2?avatar=on&avatar_video=on&avatar_reply=off")
        let app = try launch()
        call(app)
        XCTAssertTrue(wait(for: .idle, app), "no idle face")
        try get(hub, "/mock/voice2?avatar_reply=pcm")
        XCTAssertTrue(wait(for: .own, app, timeout: 5), "the video stayed while a reply came as PCM")
        sleep(1) // settled
        shot("avatar-pcm-reply", app)
        XCTAssertGreaterThan((try get(hub, "/mock/voice2")["avatar_sent"] as? [String: Int])?["pcm"] ?? 0, 0)
        try get(hub, "/mock/voice2?avatar_reply=off")
        XCTAssertTrue(wait(for: .idle, app, timeout: 10), "the video did not come back after the PCM reply")
        // A reply whose start came and whose avatar audio does not: 1.5 s on it goes on as PCM inside that same reply.
        try get(hub, "/mock/voice2?avatar_reply=late")
        XCTAssertTrue(wait(for: .own, app, timeout: 6), "the video stayed while the late reply came as PCM")
        try get(hub, "/mock/voice2?avatar_reply=off")
        XCTAssertTrue(wait(for: .idle, app, timeout: 10), "the video did not come back after the late reply")
        try get(hub, "/mock/voice2?avatar_loss=1")
        XCTAssertTrue(wait(for: .idle, app, timeout: 5), "the pictures did not come back from the next keyframe")
        try get(hub, "/mock/voice2?avatar_state=lost")
        XCTAssertTrue(wait(for: .own, app, timeout: 5), "the video stayed with the avatar gone")
        sleep(1) // settled
        shot("avatar-lost", app)
        app.buttons["call-end"].tap()
        XCTAssertTrue(element(app, "call-screen").waitForNonExistence(timeout: 15), "the ended call stayed")
        app.terminate()

        try get(hub, "/mock/voice2?avatar=failed")
        let again = try launch()
        call(again)
        XCTAssertTrue(element(again, "call-avatar-switch").waitForExistence(timeout: 10), "no Show Avatar with the avatar negotiated")
        sleep(2)
        XCTAssertEqual(face(again), .own)
        let log = try get(hub, "/mock/voice2")
        XCTAssertEqual((log["starts"] as? [[String: Any]])?.last?["avatar"] as? [String: [String]], ["video": ["h264"], "audio": ["opus"]])
        again.buttons["call-end"].tap()
        XCTAssertTrue(element(again, "call-screen").waitForNonExistence(timeout: 15), "the ended call stayed")
        again.terminate()
    }

    /// While its pictures show the avatar's video is large: a rounded square as wide as the page's margins allow (capped
    /// rather than stretched), with the name under it and the controls where they were; when the pictures stop, the round
    /// head is back in its own size, and the video again when they come back. Run it on a small phone, a large one and an
    /// iPad, turned too. The video's own frame is read (VoiceOver says it while it shows).
    @MainActor func testTheVideoIsLargeWhileItShows() throws {
        let hub = try hub
        try get(hub, "/mock/voice2?avatar=on&avatar_video=on&avatar_reply=off")
        let app = try launch()
        call(app)
        let end = app.buttons["call-end"]
        XCTAssertTrue(wait(for: .idle, app), "no idle face")
        sleep(1) // the size change settles
        let controls = end.frame
        let width = app.frame.width
        shot("avatar-large", app)
        let video = element(app, "call-avatar").frame
        // A square larger than the round head's box (`callAvatar`), on a page taller than the SE's most of its width (the
        // SE's height leaves it less: the words and the controls keep their room), never past its cap.
        XCTAssertEqual(video.width, video.height, accuracy: 1, "not a square: \(video)")
        XCTAssertGreaterThan(video.width, 160, "the video is not larger than the round head: \(video.width)")
        if app.frame.height > 700 {
            XCTAssertGreaterThan(video.width, min(width - 2 * Self.placeGap, 480) * 0.6, "the video is not large: \(video.width) of \(width)")
        }
        XCTAssertLessThanOrEqual(video.width, 481, "the video stretched past its cap: \(video.width)")
        XCTAssertEqual(video.midX, app.frame.midX, accuracy: 1, "not centred")
        let large = element(app, "call-title").frame
        XCTAssertGreaterThan(large.minY, video.maxY, "the name is not under the video")
        XCTAssertLessThan(large.maxY, controls.minY, "the name runs into the controls")

        // The pictures stop: past a second the round head, in its own size; the controls stay.
        try get(hub, "/mock/voice2?avatar_video=stop")
        XCTAssertTrue(wait(for: .own, app, timeout: 5), "the round head did not come back when the pictures stopped")
        sleep(1)
        let round = element(app, "call-title").frame
        XCTAssertLessThan(round.minY, large.minY - 20, "the round head is not back in its own size (\(large.minY) → \(round.minY))")
        XCTAssertEqual(end.frame.minY, controls.minY, accuracy: 1, "the controls moved")
        shot("avatar-round-fallback", app)

        try get(hub, "/mock/voice2?avatar_video=on")
        XCTAssertTrue(wait(for: .idle, app), "the video did not come back")
        sleep(1)
        XCTAssertEqual(element(app, "call-title").frame.minY, large.minY, accuracy: 1, "the large video's layout did not come back")
        XCTAssertEqual(end.frame.minY, controls.minY, accuracy: 1, "the controls moved")
        end.tap()
        XCTAssertTrue(element(app, "call-screen").waitForNonExistence(timeout: 15), "the ended call stayed")
        app.terminate()
    }

    /// An iPad's window narrowed during a call (by its corner grabber, as iPadOS's windowed apps are): the video becomes a
    /// square inside the window's margins, centred, the name under it and the controls clear of it. It was once held at
    /// its large size by a width measured through itself, pushing the page past the window's edges. The window is made
    /// full screen again at the end: iPadOS keeps a window's size for the app's next launch.
    @MainActor func testTheVideoInANarrowWindow() throws {
        guard Self.pad else { throw XCTSkip("an iPhone's app fills the screen") }
        let hub = try hub
        try get(hub, "/mock/voice2?avatar=on&avatar_video=on&avatar_reply=off")
        let app = try launch()
        call(app)
        XCTAssertTrue(wait(for: .idle, app), "no idle face")
        let board = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let grabber = board.otherElements["resize-grabber"]
        guard grabber.waitForExistence(timeout: 5) else {
            app.buttons["call-end"].tap()
            throw XCTSkip("no window to resize here (full-screen apps)")
        }
        // The window's frame on the screen (the page's would grow past it with the very bug this looks for).
        let page = element(app, "call-screen")
        let wide = app.windows.firstMatch.frame
        let screen = board.coordinate(withNormalizedOffset: .zero)
        grabber.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .press(forDuration: 0.6, thenDragTo: screen.withOffset(CGVector(dx: wide.minX + wide.width * 0.42, dy: grabber.frame.midY)))
        sleep(2) // settled
        let window = app.windows.firstMatch.frame
        XCTAssertLessThan(window.width, wide.width * 0.75, "the window did not narrow (\(wide.width) → \(window.width))")
        let video = element(app, "call-avatar").frame
        let title = element(app, "call-title").frame
        let end = app.buttons["call-end"].frame
        shot("avatar-narrow", app)
        XCTAssertEqual(video.width, video.height, accuracy: 1, "not a square: \(video)")
        XCTAssertTrue(video.minX > window.minX && video.maxX < window.maxX, "not inside the window's margins: \(video) in \(window)")
        XCTAssertEqual(video.midX, window.midX, accuracy: 1, "not centred in the window")
        XCTAssertGreaterThan(title.minY, video.maxY, "the name is not under the video")
        XCTAssertLessThan(title.maxY, end.minY, "the name runs into the controls")
        XCTAssertTrue(page.frame.minX >= window.minX && page.frame.maxX <= window.maxX, "the page runs past the window: \(page.frame) in \(window)")
        XCTAssertTrue(app.buttons["call-minimise"].frame.minX >= window.minX, "Minimize is off the window")
        // The window's size again (its Zoom), for the tests after this one: iPadOS keeps it for the app's next launch.
        board.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'window-controls:'")).firstMatch.tap()
        let zoom = board.buttons["Zoom-button"]
        XCTAssertTrue(zoom.waitForExistence(timeout: 5), "no window controls")
        zoom.tap()
        sleep(2)
        XCTAssertEqual(app.windows.firstMatch.frame.width, wide.width, accuracy: 1, "the window did not fill the screen again")
        app.buttons["call-end"].tap()
        XCTAssertTrue(page.waitForNonExistence(timeout: 15), "the ended call stayed")
        app.terminate()
    }

    /// At the largest text size the avatar's video is still large, the words under it, and Show Avatar keeps its round
    /// button beside Minimize.
    @MainActor func testTheAvatarAtTheLargestTextSize() throws {
        let hub = try hub
        try get(hub, "/mock/voice2?avatar=on&avatar_video=on&avatar_reply=off")
        let app = try launch(largest: true)
        call(app)
        let toggle = element(app, "call-avatar-switch")
        XCTAssertTrue(toggle.waitForExistence(timeout: 10) && toggle.isHittable, "no Show Avatar\n\(app.debugDescription)")
        XCTAssertGreaterThanOrEqual(toggle.frame.width, 44)
        // A short page (an iPhone SE's) at this size has no room for any avatar, the round head included: the words say
        // where the call is (as before the video). Nothing to see there; on a taller page a missing avatar fails.
        sleep(3)
        if app.frame.height < 700, element(app, "call-title").frame.minY - element(app, "call-minimise").frame.maxY < 60 {
            app.buttons["call-end"].tap()
            throw XCTSkip("no room for any avatar on this page at the largest text size")
        }
        XCTAssertTrue(wait(for: .idle, app), "no idle face at the largest text size")
        shot("avatar-ax", app)
        app.buttons["call-end"].tap()
        XCTAssertTrue(element(app, "call-screen").waitForNonExistence(timeout: 15), "the ended call stayed")
        app.terminate()
    }

    /// An extension without an avatar (an older hub): the start still offers it, nothing new happens: no Show Avatar, the
    /// assistant's own picture, no video asked for, and the voice's audio goes as before.
    @MainActor func testAnOlderHubIsUnchanged() throws {
        let hub = try hub
        try get(hub, "/mock/voice2?avatar=off")
        let before = try get(hub, "/mock/voice2")
        let app = try launch()
        call(app)
        sleep(3)
        XCTAssertFalse(element(app, "call-avatar-switch").exists, "Show Avatar without an avatar")
        XCTAssertEqual(face(app), .own)
        shot("avatar-older-hub", app)
        let log = try get(hub, "/mock/voice2")
        XCTAssertEqual((log["avatar_views"] as? [Bool])?.count, (before["avatar_views"] as? [Bool])?.count, "avatar_view sent to an older hub")
        XCTAssertEqual(log["avatar_sockets"] as? Int, before["avatar_sockets"] as? Int, "a video socket to an older hub")
        XCTAssertGreaterThan(log["audio"] as? Int ?? 0, before["audio"] as? Int ?? 0, "no audio up")
        app.buttons["call-end"].tap()
        XCTAssertTrue(element(app, "call-screen").waitForNonExistence(timeout: 15), "the ended call stayed")
        app.terminate()
    }
}
