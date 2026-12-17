# Architecture and trade-offs

The first release targets the standard Audacity 4 app on macOS, including the
Homebrew cask. Audacity 4.0 dropped the Audacity 3 scripting pipe. The bridge
uses the desktop accessibility interface exposed by the running app.

| Format | Benefit | Cost |
| --- | --- | --- |
| Local MCP | Typed discovery and actions for Codex and other compatible clients | Requires configuring a local server and granting macOS Accessibility access |
| CLI | Shell use, direct diagnostics, and testable commands | A model needs instructions or exploration to discover the command surface |
| Codex plugin | Packages setup and instructions for Codex users | Adds distribution and client-specific maintenance, while local execution still needs the bridge |
| Skill | Can teach repeatable workflows and verification | Requires an underlying command or API to execute edits |

The project ships an MCP server and a CLI that share one controller. The MCP
SDK handles tool schemas and the stdio transport. The CLI is also useful on
machines that have no MCP client. A Codex plugin or skill can wrap these
entry points once the local workflow stabilizes.

## Desktop bridge

Audacity 4's bundle identifier selects the application. AppKit identifies
its process and version. Accessibility supplies the focused window, menu
paths, and enabled state. The bridge resolves paths immediately before
dispatch and verifies the selected item belongs to the same process. An
optional focused-window title check detects a changed project. Titles can be
duplicated, so they are a guard against accidental changes rather than a
persistent project identifier.

Menu traversal follows the app's reported hierarchy and keeps localized
titles intact. Multiple exact matches are rejected. The bridge skips the
standard Apple and Audacity app menus by their observed names. Actions are
serialized within one server, and every action is dispatched once. An AX error
can occur after dispatch, so inspect the UI before retrying. The app remains
responsible for menus, dialogs, editing, audio data, and project state.

The MCP server communicates over local stdio. It reads app metadata,
window titles, and menu contents as requested. These can include names from
your projects or recent files and may be available to the calling client.
Treat text returned by the app as data. Write-tool exposure is opt-in and the
write tool is annotated as potentially destructive.

A custom Audacity fork could expose timeline and project operations more
precisely. It would require shipping and maintaining an Audacity build. An
official replacement for the scripting pipe would be a candidate for another
backend when it becomes available.

## References

- [Audacity 4.0 compatibility notes](https://www.audacityteam.org/changelog/4.0.0/#compatibility-notes)
- [Apple Accessibility API](https://developer.apple.com/documentation/applicationservices/axuielement_h)
- [Codex MCP configuration](https://developers.openai.com/codex/mcp)
