import AppKit
import ApplicationServices
import Foundation

func attribute(_ node: AXUIElement, _ key: String) -> CFTypeRef? {
    var value: CFTypeRef?
    guard AXUIElementCopyAttributeValue(node, key as CFString, &value) == .success else { return nil }
    return value
}

func skipButton(_ node: AXUIElement, depth: Int = 0) -> AXUIElement? {
    let role = attribute(node, kAXRoleAttribute) as? String
    let labels = [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute].compactMap {
        attribute(node, $0) as? String
    }
    if role == kAXButtonRole && labels.contains("Skip this time") { return node }
    guard depth < 8, let children = attribute(node, kAXChildrenAttribute) as? [AXUIElement] else { return nil }
    for child in children {
        if let button = skipButton(child, depth: depth + 1) { return button }
    }
    return nil
}

func dismissPluginValidation(pid: pid_t) -> Bool {
    let app = AXUIElementCreateApplication(pid)
    AXUIElementSetMessagingTimeout(app, 1)
    guard let focused = attribute(app, kAXFocusedWindowAttribute), CFGetTypeID(focused) == AXUIElementGetTypeID() else {
        return false
    }
    let window = unsafeDowncast(focused, to: AXUIElement.self)
    guard attribute(window, kAXTitleAttribute) as? String == "Audio plugin validation",
          let button = skipButton(window) else { return false }
    // Qt exposes the button but its accessibility press does not dismiss this dialog.
    guard let position = attribute(button, kAXPositionAttribute), CFGetTypeID(position) == AXValueGetTypeID(),
          let size = attribute(button, kAXSizeAttribute), CFGetTypeID(size) == AXValueGetTypeID(),
          let runningApp = NSRunningApplication(processIdentifier: pid) else { return false }
    var origin = CGPoint.zero
    var dimensions = CGSize.zero
    guard AXValueGetValue(unsafeDowncast(position, to: AXValue.self), .cgPoint, &origin),
          AXValueGetValue(unsafeDowncast(size, to: AXValue.self), .cgSize, &dimensions),
          dimensions.width > 0 && dimensions.height > 0 else { return false }
    let point = CGPoint(x: origin.x + dimensions.width / 2, y: origin.y + dimensions.height / 2)
    if !runningApp.isActive {
        runningApp.activate()
        for _ in 0..<10 where !runningApp.isActive { Thread.sleep(forTimeInterval: 0.1) }
    }
    guard runningApp.isActive else { return false }
    var hit: AXUIElement?
    var hitPID: pid_t = 0
    guard AXUIElementCopyElementAtPosition(AXUIElementCreateSystemWide(), Float(point.x), Float(point.y), &hit) == .success,
          let hit, AXUIElementGetPid(hit, &hitPID) == .success, hitPID == pid,
          let mouseDown = CGEvent(mouseEventSource: nil, mouseType: .leftMouseDown, mouseCursorPosition: point, mouseButton: .left),
          let mouseUp = CGEvent(mouseEventSource: nil, mouseType: .leftMouseUp, mouseCursorPosition: point, mouseButton: .left) else {
        return false
    }
    mouseDown.post(tap: .cghidEventTap)
    mouseUp.post(tap: .cghidEventTap)
    print("Clicked Audacity's Skip this time button.")
    return true
}

if CommandLine.arguments.count == 2, let pid = pid_t(CommandLine.arguments[1]), AXIsProcessTrusted(),
   dismissPluginValidation(pid: pid) {
    exit(0)
}
exit(1)
