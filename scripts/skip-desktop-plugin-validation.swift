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
    let result = AXUIElementPerformAction(button, kAXPressAction as CFString)
    print("Audacity plugin validation: Skip this time returned \(result.rawValue)")
    return result == .success
}

if CommandLine.arguments.count == 2, let pid = pid_t(CommandLine.arguments[1]), AXIsProcessTrusted(),
   dismissPluginValidation(pid: pid) {
    exit(0)
}
exit(1)
