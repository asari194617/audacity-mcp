import AppKit
import ApplicationServices

func attribute(_ node: AXUIElement, _ key: String) -> CFTypeRef? {
    var value: CFTypeRef?
    guard AXUIElementCopyAttributeValue(node, key as CFString, &value) == .success else {
        return nil
    }
    return value
}

func elements(in root: AXUIElement, depth: Int = 0) -> [AXUIElement] {
    guard depth < 6 else { return [root] }
    let children = attribute(root, kAXChildrenAttribute) as? [AXUIElement] ?? []
    return [root] + children.prefix(20).flatMap { elements(in: $0, depth: depth + 1) }
}

func denyMicrophonePrompt() -> Bool {
    let windows = CGWindowListCopyWindowInfo(.optionOnScreenOnly, kCGNullWindowID) as? [[String: Any]] ?? []
    let owners = Set(windows.compactMap { $0[kCGWindowOwnerPID as String] as? pid_t })
    let candidates = NSWorkspace.shared.runningApplications.filter { app in
        let identifier = app.bundleIdentifier ?? ""
        let systemApp = app.executableURL?.path.hasPrefix("/System/Library/") ?? false
        return (owners.contains(app.processIdentifier) && systemApp)
            || ["com.apple.UserNotificationCenter", "com.apple.CoreServicesUIAgent",
                "com.apple.notificationcenterui", "org.audacityteam.audacity4"].contains(identifier)
    }
    for candidate in candidates {
        let app = AXUIElementCreateApplication(candidate.processIdentifier)
        AXUIElementSetMessagingTimeout(app, 0.2)
        let windows = attribute(app, kAXWindowsAttribute) as? [AXUIElement] ?? []
        for window in windows {
            let nodes = elements(in: window)
            let text = nodes.flatMap { node in
                [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute].compactMap {
                    attribute(node, $0) as? String
                }
            }.joined(separator: " ").lowercased()
            guard text.contains("audacity"), text.contains("microphone"), text.contains("access") else { continue }
            print("Inspecting the Audacity microphone prompt via \(candidate.bundleIdentifier ?? "a system window").")
            for node in nodes where attribute(node, kAXRoleAttribute) as? String == kAXButtonRole {
                let title = (attribute(node, kAXTitleAttribute) as? String ?? "")
                    .replacingOccurrences(of: "’", with: "'")
                guard title == "Don't Allow" else { continue }
                let result = AXUIElementPerformAction(node, kAXPressAction as CFString)
                print("Audacity microphone prompt: Don't Allow returned \(result.rawValue)")
                return result == .success
            }
        }
    }
    return false
}

if AXIsProcessTrusted() {
    let deadline = ProcessInfo.processInfo.systemUptime + 35
    while ProcessInfo.processInfo.systemUptime < deadline {
        if denyMicrophonePrompt() { exit(0) }
        Thread.sleep(forTimeInterval: 0.5)
    }
    print("No actionable Audacity microphone prompt was found during startup.")
}
