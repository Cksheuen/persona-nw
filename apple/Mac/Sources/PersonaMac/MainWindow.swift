import AppKit
import LoomCore
import LoomUI
import PersonaMacKit
import PersonaWire

/// The main window: the sidebar screen on the left, the current route's screen on the right.
@MainActor
final class MainWindow: NSObject, NSWindowDelegate {
    private unowned let controller: AppController
    private let window: NSWindow
    private let split = NSSplitViewController()
    private let sidebarItem: NSSplitViewItem
    private let detail = NSViewController()
    private var sidebar: HostedScreen?
    private var conversationSidebar: Value?
    private var current: HostedScreen?
    private(set) var currentRoute: AppRoute = .persona
    private var appearanceObservation: NSKeyValueObservation?
    private var promptTarget: PromptTarget?
    private var promptTargetRevision = 0

    private struct PromptTarget: Equatable {
        let machine: String
        let session: String
        let manager: String?
    }

    static func makeWindow() -> NSWindow {
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1100, height: 720),
                              styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
                              backing: .buffered, defer: false)
        window.title = "Persona"
        window.setFrameAutosaveName("PersonaMain")
        window.isReleasedWhenClosed = false
        window.center()
        return window
    }

    init(controller: AppController, window: NSWindow) {
        self.controller = controller
        self.window = window
        let side = NSViewController()
        side.view = NSView(frame: NSRect(x: 0, y: 0, width: 220, height: 720))
        sidebarItem = NSSplitViewItem(sidebarWithViewController: side)
        sidebarItem.minimumThickness = 200
        sidebarItem.maximumThickness = 280
        detail.view = NSView(frame: NSRect(x: 0, y: 0, width: 880, height: 720))
        super.init()
        split.addSplitViewItem(sidebarItem)
        split.addSplitViewItem(NSSplitViewItem(viewController: detail))
        window.contentViewController = split
        window.delegate = self
        if let screen = HostedScreen.make("sidebar", controller: controller) {
            sidebar = screen
            embed(screen.view, in: side.view)
            screen.view.onEmit = { [weak self] name, args in
                guard let target = args.first?.asString else { return }
                if name == "navigate" { self?.controller.navigate(routeName: target) }
                if name == "openPath" { self?.controller.open(path: target) }
            }
        }
        appearanceObservation = NSApp.observe(\.effectiveAppearance) { [weak self] _, _ in
            Task { @MainActor in
                self?.sidebar?.followAppearance()
                self?.current?.followAppearance()
            }
        }
    }

    private func embed(_ view: NSView, in host: NSView) {
        host.subviews.forEach { $0.removeFromSuperview() }
        view.frame = host.bounds
        view.autoresizingMask = [.width, .height]
        host.addSubview(view)
    }

    var isVisible: Bool { window.isVisible }

    func show() {
        if current == nil {
            if controller.account == nil || currentRoute.name == "setup" {
                showSetup()
            } else {
                show(route: currentRoute)
            }
        }
        Self.show(window)
    }

    func releaseHiddenScreen() {
        guard current != nil else { return }
        controller.unwatchSession()
        current = nil
        promptTarget = nil
        detail.view.subviews.forEach { $0.removeFromSuperview() }
    }

    static func show(_ window: NSWindow) {
        NSApp.setActivationPolicy(.regular)
        window.makeKeyAndOrderFront(nil)
        NSApp.activate()
    }

    func showSetup(link: String = "") {
        sidebarItem.isCollapsed = true
        updateSidebarVisibility()
        guard let screen = HostedScreen.make("setup", controller: controller, state: link.isEmpty ? [:] : ["link": .string(link)]) else { return }
        replace(with: screen)
        currentRoute = AppRoute(name: "setup", path: "/")
    }

    func show(route: AppRoute) {
        sidebarItem.isCollapsed = false
        var state = ["params": HostedScreen.params(route.params)]
        if route.name == "persona", let id = route.params["sid"], let chat = controller.sidebarConversation(id) {
            state["requestedChat"] = chat
        }
        if route.name == "session" { state["terminalPlacement"] = .string(controller.sessionTerminalPlacement.rawValue) }
        if route.name == "inbox" { state["layout"] = controller.secondaryPlacementValue(in: .inboxList) }
        if route.name == "agent-list" { state["layout"] = controller.secondaryPlacementValue(in: .agentDirectory) }
        if route.name == "settings" {
            state["placements"] = controller.placementEditorValue()
            state["secondaryLayout"] = controller.secondaryEditorValue()
            state["savedPromptLayout"] = controller.savedPromptEditorValue()
        }
        guard let screen = HostedScreen.make(route.name, controller: controller, state: state) else {
            controller.openWeb(path: route.path)
            return
        }
        replace(with: screen)
        currentRoute = route
        let sidebarName = AppController.paths.keys.contains(route.name) ? route.name : (route.name == "session" ? "agent-list" : route.name)
        sidebar?.set("current", .string(sidebarName))
        sidebar?.set("currentChat", .string(route.name == "persona" ? route.params["sid"] ?? "" : ""))
        controller.updateConversationSidebar()
        updateSidebarVisibility()
        screen.view.onEmit = { [weak self] name, args in
            if name == "open", args.count >= 2, let mid = args[0].asString, let sid = args[1].asString {
                self?.controller.open(path: AppRoute.sessionPath(machineID: mid, sessionID: sid))
            }
        }
    }

    private func replace(with screen: HostedScreen) {
        controller.unwatchSession() // the screen that watched a session is going; the new one watches its own
        promptTarget = nil
        current = screen
        embed(screen.view, in: detail.view)
        screen.appear()
    }

    func deliver(type: String, event: Value) { current?.deliver(type: type, event: event) }

    func sessionTerminalChanged(_ placement: String) {
        guard current?.name == "session" else { return }
        current?.set("terminalPlacement", .string(placement))
    }

    func placementEditorChanged(_ editor: Value) {
        guard current?.name == "settings" else { return }
        current?.set("placements", editor)
    }

    func secondaryLayoutChanged() {
        guard let current else { return }
        switch current.name {
        case "inbox": current.set("layout", controller.secondaryPlacementValue(in: .inboxList))
        case "agent-list": current.set("layout", controller.secondaryPlacementValue(in: .agentDirectory))
        case "settings": current.set("secondaryLayout", controller.secondaryEditorValue())
        default: break
        }
    }

    func selectPromptConversation(machine: String, session: String, manager: String?, from libraries: HostLibraries) {
        guard let current, current.uses(libraries), current.name == "persona" || current.name == "session" else { return }
        let target = PromptTarget(machine: machine, session: session, manager: manager)
        guard !machine.isEmpty, !session.isEmpty, target != promptTarget else { return }
        promptTarget = target
        promptTargetRevision += 1
        if current.name == "persona" { controller.selectPromptAssistant(manager) }
        savedPromptLayoutChanged()
    }

    func savedPromptLayoutChanged() {
        guard let current else { return }
        if current.name == "settings" {
            current.set("savedPromptLayout", controller.savedPromptEditorValue())
        } else if current.name == "persona" || current.name == "session" {
            current.set("savedPromptChoices", .list(savedPromptChoices()))
        }
    }

    private func savedPromptChoices() -> [Value] {
        let layout = controller.savedPrompts
        guard let target = promptTarget, let manager = layout.manager,
              manager == controller.promptManager(for: target.manager) else { return [] }
        let projection = layout.placements.projection
        let pinned = SavedPromptPlacement.pinned(in: projection, library: layout.prompts)
        let more = layout.prompts.filter { SavedPromptPlacement.visibility($0.id, in: projection) == .more }
        return (pinned + more).map { prompt in
            .record([
                "id": .string(prompt.id), "name": .string(prompt.name),
                "machine": .string(target.machine), "session": .string(target.session),
                "generation": .int(layout.generation), "targetRevision": .int(promptTargetRevision),
                "pinned": .bool(SavedPromptPlacement.visibility(prompt.id, in: projection) == .pinned)
            ])
        }
    }

    func savedPromptDraft(_ choice: Value, from libraries: HostLibraries) -> Value {
        let layout = controller.savedPrompts
        guard current?.uses(libraries) == true, let target = promptTarget, let manager = layout.manager,
              manager == controller.promptManager(for: target.manager), case .record(let row) = choice,
              row["machine"]?.asString == target.machine, row["session"]?.asString == target.session,
              row["targetRevision"]?.asInt == promptTargetRevision,
              let id = row["id"]?.asString, let generation = row["generation"]?.asInt,
              let text = layout.draftText(id, generation: generation, pinned: row["pinned"]?.isTruthy == true) else { return .null }
        return .string(text)
    }

    func openTerminalMenu(path: String) {
        guard controller.sessionTerminalPlacement == .more,
              let view = current?.view, let button = view.element(id: "session-more") else { return }
        let menu = NSMenu()
        let item = menu.addItem(withTitle: controller.l10n("Session.Terminal"), action: #selector(openTerminal(_:)), keyEquivalent: "")
        item.target = self
        item.representedObject = path
        let anchor = view.rect(of: button)
        menu.popUp(positioning: nil, at: NSPoint(x: anchor.minX, y: anchor.maxY), in: view)
    }

    @objc private func openTerminal(_ item: NSMenuItem) {
        if controller.sessionTerminalPlacement == .more, let path = item.representedObject as? String { controller.open(path: path) }
    }

    func linkChanged(_ name: String) { sidebar?.set("link", .string(name)) }

    func needsYouChanged(_ n: Int) { sidebar?.set("needsYou", .int(n)) }

    func sidebarOmissionsChanged(_ keys: [String]) {
        sidebar?.set("sidebarOmitted", .list(keys.map(Value.string)))
    }

    func conversationsChanged(_ projection: Value) {
        guard projection != conversationSidebar else { return }
        conversationSidebar = projection
        sidebar?.set("conversations", projection)
    }

    func resetConversationSidebar() { sidebar?.set("openWork", .list([])) }

    func reload() { current?.appear() }

    func focusSearch() { _ = current?.view.handle("search") }

    func toggleSidebar() {
        let collapsed = !sidebarItem.isCollapsed
        sidebarItem.animator().isCollapsed = collapsed
        sidebar?.set("sidebarVisible", .bool(window.occlusionState.contains(.visible) && !collapsed))
    }

    func windowDidChangeOcclusionState(_ notification: Notification) { updateSidebarVisibility() }

    private func updateSidebarVisibility() {
        sidebar?.set("sidebarVisible", .bool(window.occlusionState.contains(.visible) && !sidebarItem.isCollapsed))
    }

    // Closing keeps Persona in the menu bar when the user asked for it, releasing the hidden screen to reclaim memory.
    func windowShouldClose(_ sender: NSWindow) -> Bool {
        if controller.settings.closeToMenuBar {
            releaseHiddenScreen()
            window.orderOut(nil)
            NSApp.setActivationPolicy(.accessory)
            return false
        }
        return true
    }
}
