import AppKit
import ApplicationServices

// This is an external driver. Nothing is injected into the RockshinOps process.
struct Failure: Error, CustomStringConvertible {
    let description: String
    init(_ text: String) { description = text }
}
func check(_ condition: Bool, _ text: String) throws {
    if !condition { throw Failure(text) }
}

func attr(_ element: AXUIElement, _ name: String) -> CFTypeRef? {
    var value: CFTypeRef?
    AXUIElementCopyAttributeValue(element, name as CFString, &value)
    return value
}
func child(_ element: AXUIElement, _ name: String) -> AXUIElement? {
    guard let value = attr(element, name), CFGetTypeID(value) == AXUIElementGetTypeID() else { return nil }
    return (value as! AXUIElement)
}
func children(_ element: AXUIElement, _ name: String = "AXChildren") -> [AXUIElement] {
    attr(element, name) as? [AXUIElement] ?? []
}
func press(_ element: AXUIElement?, _ label: String) throws {
    guard let element else { throw Failure("Missing \(label)") }
    let result = AXUIElementPerformAction(element, kAXPressAction as CFString)
    try check(result == .success, "\(label) AXPress failed (\(result.rawValue))")
}
func dockTile(_ app: NSRunningApplication) -> AXUIElement? {
    guard let dock = NSRunningApplication.runningApplications(withBundleIdentifier: "com.apple.dock").first,
        let target = app.bundleURL?.resolvingSymlinksInPath()
    else { return nil }
    let root = AXUIElementCreateApplication(dock.processIdentifier)
    for list in children(root) {
        for item in children(list) where attr(item, "AXSubrole") as? String == "AXApplicationDockItem" {
            if let url = attr(item, "AXURL") as? URL, url.resolvingSymlinksInPath().path == target.path {
                return item
            }
        }
    }
    return nil
}

struct Shortcut: Decodable {
    let enabled: Bool
    let shortcut: String
    func key() throws -> (CGKeyCode, CGEventFlags) {
        var parts = shortcut.lowercased().split(separator: "+")
        guard enabled, let last = parts.popLast() else {
            throw Failure("Enable Launcher before verifying the installed app")
        }
        // Physical ANSI codes mirror the recorder in src/shortcut.ts and
        // MyGo's Carbon backend. Do not translate using the active input method.
        let codes: [Substring: CGKeyCode] = [
            "a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9, "b": 11,
            "q": 12, "w": 13, "e": 14, "r": 15, "y": 16, "t": 17, "1": 18, "2": 19, "3": 20, "4": 21,
            "6": 22, "5": 23, "=": 24, "9": 25, "7": 26, "-": 27, "8": 28, "0": 29, "]": 30, "o": 31,
            "u": 32, "[": 33, "i": 34, "p": 35, "enter": 36, "l": 37, "j": 38, "'": 39, "k": 40,
            ";": 41, "\\": 42, ",": 43, "/": 44, "n": 45, "m": 46, ".": 47, "tab": 48, "space": 49,
            "\u{60}": 50, "backspace": 51, "escape": 53, "home": 115, "end": 119, "pageup": 116,
            "pagedown": 121, "delete": 117, "left": 123, "right": 124, "down": 125, "up": 126,
            "f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97, "f7": 98, "f8": 100,
            "f9": 101, "f10": 109, "f11": 103, "f12": 111, "f13": 105, "f14": 107, "f15": 113,
            "f16": 106, "f17": 64, "f18": 79, "f19": 80, "f20": 90,
        ]
        guard let code = codes[last] else { throw Failure("Unsupported Launcher key") }
        var flags: CGEventFlags = []
        for part in parts {
            switch part {
            case "cmd": flags.insert(.maskCommand)
            case "ctrl": flags.insert(.maskControl)
            case "alt": flags.insert(.maskAlternate)
            case "shift": flags.insert(.maskShift)
            default: throw Failure("Unsupported Launcher modifier")
            }
        }
        try check(!flags.isEmpty, "Launcher must have a modifier")
        return (code, flags)
    }
}

@MainActor
final class Session {
    let app: NSRunningApplication
    let ax: AXUIElement
    let host = NSWindow(
        contentRect: NSRect(x: 0, y: 0, width: 350, height: 65), styleMask: [.titled],
        backing: .buffered, defer: false)
    let original: NSRunningApplication?
    let me = ProcessInfo.processInfo.processIdentifier
    let start = ProcessInfo.processInfo.systemUptime
    var elapsed: Int { Int((ProcessInfo.processInfo.systemUptime - start) * 1000) }
    var front: pid_t? { NSWorkspace.shared.frontmostApplication?.processIdentifier }
    var windows: [AXUIElement] {
        children(ax, "AXWindows").filter {
            attr($0, "AXTitle") as? String == "RockshinOps" && attr($0, "AXSubrole") as? String == "AXStandardWindow"
        }
    }
    var minimized: Bool {
        guard let window = windows.first else { return false }
        return attr(window, "AXMinimized") as? Bool == true
    }
    var mainFocused: Bool {
        guard front == app.processIdentifier, windows.count == 1, let window = windows.first else { return false }
        guard let focused = child(ax, "AXFocusedWindow") else { return false }
        return attr(window, "AXMain") as? Bool == true && CFEqual(window, focused) && !minimized
    }
    var panel: Bool {
        let rows =
            CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], 0) as? [[String: Any]] ?? []
        return rows.contains { row in
            row["kCGWindowOwnerPID"] as? pid_t == app.processIdentifier && row["kCGWindowLayer"] as? Int == 30
                && ((row["kCGWindowBounds"] as? [String: Double])?["Width"] ?? 0) > 250
        }
    }
    var focusRole: String {
        guard let focus = child(ax, "AXFocusedUIElement") else { return "-" }
        return attr(focus, "AXRole") as? String ?? "-"
    }

    var inputFocused: Bool {
        ["AXTextField", "AXComboBox", "AXTextArea"].contains(focusRole)
    }

    init(_ app: NSRunningApplication, _ original: NSRunningApplication?) {
        self.original = original
        self.app = app
        ax = AXUIElementCreateApplication(app.processIdentifier)
        AXUIElementSetMessagingTimeout(ax, 1)
        host.title = "RockshinOps · Focus verification"
        host.center()
    }
    func wait(_ label: String, _ ready: () -> Bool) async throws {
        let deadline = ProcessInfo.processInfo.systemUptime + 6
        while ProcessInfo.processInfo.systemUptime < deadline {
            try check(!app.isTerminated, "Target exited during \(label)")
            if ready() { return }
            try await Task.sleep(nanoseconds: 60_000_000)
        }
        throw Failure(
            "\(label) timed out. front=\(front ?? -1) main=\(windows.count) mini=\(minimized) panel=\(panel) focus=\(focusRole) dock=\(dockTile(app) != nil)"
        )
    }
    func focusHost() async throws {
        host.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        try await wait("focus control window") { front == me && host.isKeyWindow }
    }
    private var lastShortcut: TimeInterval = 0
    func trigger(_ code: CGKeyCode, _ flags: CGEventFlags, opening: Bool) async throws {
        // Separate deliberate key presses from system double-tap gestures.
        let interval = NSEvent.doubleClickInterval
        let remaining = lastShortcut + interval - ProcessInfo.processInfo.systemUptime
        if remaining > 0 { try await Task.sleep(nanoseconds: UInt64(remaining * 1_000_000_000)) }
        // Each scenario owns its initial foreground. Never reacquire it while
        // waiting for a keyboard handoff or dismissal under test.
        if opening { try await focusHost() }
        try check(opening ? !panel : panel && inputFocused, "Unexpected Launcher state before shortcut")
        print("+\(elapsed)ms shortcut front=\(front ?? -1) panel=\(panel)")
        try send(code, flags)
        lastShortcut = ProcessInfo.processInfo.systemUptime
    }

    func send(_ code: CGKeyCode, _ flags: CGEventFlags = []) throws {
        try check(front == me && !app.isTerminated, "Verification lost foreground or target before keyboard input")
        guard let down = CGEvent(keyboardEventSource: nil, virtualKey: code, keyDown: true),
            let up = CGEvent(keyboardEventSource: nil, virtualKey: code, keyDown: false)
        else { throw Failure("Could not create key events") }
        down.flags = flags
        up.flags = flags
        down.post(tap: .cghidEventTap)
        Thread.sleep(forTimeInterval: 0.035)
        up.post(tap: .cghidEventTap)
    }

    func verifyLauncher(_ shortcut: Shortcut) async throws {
        let (code, flags) = try shortcut.key()
        var received = 0
        let monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
            if event.keyCode == 53 {
                received += 1
                return nil
            }
            return event
        }
        defer { if let monitor { NSEvent.removeMonitor(monitor) } }
        print("control=\(me)")
        try await trigger(code, flags, opening: true)
        try await wait("global shortcut → Launcher") { panel && inputFocused }
        print("Launcher layer=30 role=\(focusRole) front=\(front ?? -1)")
        try check(front == me, "Launcher activated the main app instead of staying a nonactivating panel")
        try send(53)
        try await wait("Escape → dismiss Launcher") { !panel && front == me && host.isKeyWindow }
        try check(received == 0, "Escape leaked to the control window")
        try send(53)
        try await wait("keyboard focus returned to control window") { received == 1 }
        print("PASS \(shortcut.shortcut) → Launcher input → Escape → keyboard focus returned")
        try await trigger(code, flags, opening: true)
        try await wait("second shortcut open") { panel && inputFocused && front == me }
        try await trigger(code, flags, opening: false)
        try await wait("toggle closed") { !panel && front == me && host.isKeyWindow }
        print("PASS repeated global shortcut closes Launcher")
    }

    func verifyReactivation(_ shortcut: Shortcut) async throws {
        if windows.isEmpty { try await openMain() }
        let (code, flags) = try shortcut.key()
        try await trigger(code, flags, opening: true)
        try await wait("focus Launcher for blur") { panel && inputFocused && front == me }
        print("Launcher focused before reactivation. role=\(focusRole)")
        try await openMain()
        try await wait("Launcher hides when main window takes focus") { !panel && mainFocused }
        print("PASS foreground switch to main window dismissed Launcher")
    }

    func openMain() async throws {
        guard let url = app.bundleURL else { throw Failure("Target has no bundle") }
        let opened = try await NSWorkspace.shared.openApplication(at: url, configuration: .init())
        try check(opened.processIdentifier == app.processIdentifier, "System opened another instance")
        var reportedPanel = false
        try await wait("open frontmost main window") {
            if front == app.processIdentifier && panel && inputFocused && !reportedPanel {
                print("Application active with Launcher key. mainFocused=\(mainFocused) role=\(focusRole)")
                reportedPanel = true
            }
            return mainFocused
        }
    }
    func closeMain() async throws {
        guard windows.count == 1, let window = windows.first else { throw Failure("Expected one main window") }
        try press(child(window, "AXCloseButton"), "main close")
        try await wait("hide main window") { windows.isEmpty && app.activationPolicy == .accessory }
    }
    func verifyDock() async throws {
        try await openMain()
        try await wait("visible application Dock tile") { dockTile(app) != nil }
        guard let main = windows.first else { throw Failure("Main window disappeared") }
        try press(child(main, "AXMinimizeButton"), "minimize")
        try await wait("minimize") { minimized }
        try await focusHost()
        try press(dockTile(app), "Dock application")
        try await wait("Dock restored minimized main window") { mainFocused }
        print("PASS Dock AXPress → restored minimized window and foreground focus")
        try await closeMain()
        try await focusHost()
        // An unpinned tile can vanish as the app returns to accessory mode.
        // Re-resolve its URL after closing, never press a stale AX reference.
        try check(windows.isEmpty && front == me, "Main window reopened before the Dock press")
        if let tile = dockTile(app) {
            try press(tile, "closed app Dock tile")
            try await wait("Dock reopened closed main window") { mainFocused }
            print("PASS close → Dock AXPress → same instance reopened")
        } else {
            print("SKIP close → Dock AXPress (no Dock tile after close)")
            try await openMain()
            print("PASS close → Launch Services → same instance reopened")
        }
        try await wait("Dock tile after reopen") { mainFocused && dockTile(app) != nil }
        // Hand off immediately after an accessory → regular transition. The
        // delayed Dock confirmation must not reactivate the app over the user.
        try await focusHost()
        let until = elapsed + 250
        while elapsed < until {
            try check(front != app.processIdentifier, "RockshinOps reclaimed focus after handoff")
            try await Task.sleep(nanoseconds: 25_000_000)
        }
        print("PASS switched away from reopened window without reactivation")
    }

    func run(_ shortcut: Shortcut?, launched: Bool) async throws {
        try check(
            !panel && windows.count <= 1 && !minimized && !app.isHidden,
            "Dismiss Launcher and restore minimized or hidden windows before verification")
        let wasClosed = launched || windows.isEmpty
        let center = NSWorkspace.shared.notificationCenter
        let start = self.start
        let events = center.addObserver(
            forName: NSWorkspace.didActivateApplicationNotification, object: nil, queue: .main
        ) { notification in
            if let active = notification.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication {
                print(
                    "+\(Int((ProcessInfo.processInfo.systemUptime - start) * 1000))ms foreground=\(active.processIdentifier)"
                )
            }
        }
        defer { center.removeObserver(events) }
        do {
            if mode == nil || mode == "--dock" { try await verifyDock() }
            if let shortcut {
                if mode != "--focus" { try await verifyLauncher(shortcut) }
                if mode != "--launcher" { try await verifyReactivation(shortcut) }
            }
        } catch {
            print("Scenario failed: \(error)")
            try await restore(wasClosed)
            throw error
        }
        try await restore(wasClosed)
        print("PASS initial window state and foreground restored")
    }
    func restore(_ closed: Bool) async throws {
        defer {
            host.orderOut(nil)
            if let original, !original.isTerminated, front != original.processIdentifier {
                original.activate(options: [])
            }
        }
        if panel && front == me {
            try send(53)
            try await wait("cleanup Launcher") { !panel }
        }
        if closed && !windows.isEmpty { try await closeMain() }
        if !closed && (windows.isEmpty || minimized) { try await openMain() }
        if let original, !original.isTerminated, front != original.processIdentifier {
            if front == app.processIdentifier { try await focusHost() }
            original.activate(options: [])
            try await wait("restore original foreground") { front == original.processIdentifier }
        }
    }
}

@MainActor
func quitCandidate(_ staged: NSRunningApplication) async throws {
    try check(staged.terminate(), "Could not request candidate Quit")
    for _ in 0..<60 {
        if staged.isTerminated {
            print("PASS candidate quit")
            return
        }
        try await Task.sleep(nanoseconds: 100_000_000)
    }
    throw Failure("Candidate did not quit")
}

let mode = CommandLine.arguments.dropFirst(3).first
setbuf(stdout, nil)
do {
    try check(AXIsProcessTrusted(), "Accessibility permission is required for the invoking app")
    let url = URL(fileURLWithPath: CommandLine.arguments[1]).resolvingSymlinksInPath()
    let profile = CommandLine.arguments[2]
    let candidate = CommandLine.arguments[1] != "/Applications/RockshinOps.app"
    guard let bundle = Bundle(url: url), let id = bundle.bundleIdentifier,
        id == (candidate ? "dev.rockshinops.desktop.verify" : "dev.rockshinops.desktop")
    else { throw Failure("Expected the installed RockshinOps bundle") }
    let config = URL(fileURLWithPath: profile).appendingPathComponent(
        "Library/Application Support/RockshinOps")
    let running = NSRunningApplication.runningApplications(withBundleIdentifier: id)
    let existing = running.first { $0.bundleURL?.resolvingSymlinksInPath().path == url.path }
    try check(running.isEmpty || (running.count == 1 && existing != nil), "Conflicting RockshinOps instances")
    if candidate { try check(existing == nil, "Candidate is already running") }
    if existing == nil {
        try check(
            FileManager.default.fileExists(atPath: config.appendingPathComponent("login-default-applied").path),
            "Complete first launch before verification to avoid changing login settings")
    }
    var shortcut: Shortcut?
    if mode != "--dock" {
        try check(CGPreflightPostEventAccess(), "Keyboard event posting is not authorized")
        let data = try Data(contentsOf: config.appendingPathComponent("launcher.json"))
        let saved = try JSONDecoder().decode(Shortcut.self, from: data)
        _ = try saved.key()
        shortcut = saved
    }
    print(
        "target=\(url.path) version=\(bundle.object(forInfoDictionaryKey: "CFBundleShortVersionString") ?? "?") shortcut=\(shortcut?.shortcut ?? "-")"
    )
    if mode == "--check" {
        print("PASS preflight. Running PID: \(existing?.processIdentifier ?? 0). No input sent.")
        exit(0)
    }
    let original = NSWorkspace.shared.frontmostApplication
    _ = NSApplication.shared
    NSApp.setActivationPolicy(.regular)
    Task { @MainActor in
        var staged: NSRunningApplication?
        var failed = false
        do {
            let app: NSRunningApplication
            if let existing {
                app = existing
            } else {
                let launch = NSWorkspace.OpenConfiguration()
                if candidate { launch.environment = ["HOME": profile, "CFFIXED_USER_HOME": profile] }
                app = try await NSWorkspace.shared.openApplication(at: url, configuration: launch)
                try check(app.bundleURL?.resolvingSymlinksInPath().path == url.path, "Unexpected bundle launched")
            }
            print("pid=\(app.processIdentifier) initialFront=\(original?.processIdentifier ?? -1)")
            if candidate { staged = app }
            let session = Session(app, original)
            if existing == nil {
                try await session.wait("startup") { session.mainFocused && session.focusRole != "-" }
            }
            try await session.run(shortcut, launched: existing == nil)
        } catch {
            print("FAIL \(error)")
            failed = true
        }
        if let staged, !staged.isTerminated {
            do {
                try await quitCandidate(staged)
            } catch {
                print("FAIL cleanup: \(error)")
                failed = true
            }
        }
        exit(failed ? 1 : 0)
    }
    NSApp.run()
} catch {
    print("FAIL \(error)")
    exit(1)
}
