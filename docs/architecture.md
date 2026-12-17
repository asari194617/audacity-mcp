# Architecture

One Go executable provides the terminal commands and hosts a local MCP
server using the official Go SDK. The CLI and MCP share the batch engine
and desktop controller. MCP is read-only by default. The binary links the
system AppKit and ApplicationServices frameworks through a small Objective-C
bridge and includes the Audacity DSP at build time.

## Headless processing

Audacity 4.0.2's application command-line parser exposes startup parameters.
The editor's project and timeline operations depend on the Audacity application
and its Qt services. The headless path embeds the upstream Biquad implementation
used by Audacity Classic Filters directly. A small C wrapper owns a filter
cascade per file and channel. Separately, the Go batch runner supplies WAV
decoding, trimming, gain, polarity, fades, and float WAV encoding.

Independent jobs stream fixed-size frames and share a bounded worker limit.
Filter state survives block boundaries and stays private to each job. Jobs
return in input order even when completions arrive out of order. Cancellation
is checked between blocks and before publication. The writer opens a temporary
file in the destination directory and publishes it with an atomic no-overwrite
link. Existing files and outputs from other workers remain intact.

WAV batches use this in-process path. Project jobs use the separate
[console worker](headless-projects.md). Audacity's project, wave-track and PCM
export classes run in that worker under QCoreApplication. The Go coordinator
only schedules I/O, validates requests, and publishes completed files.

## Desktop compatibility

The bridge selects the Audacity 4 bundle identifier and resolves exact
Accessibility menu paths. The serialized desktop controller rejects ambiguous
commands and disabled items. The title guard is available for compatibility
with CLI and existing MCP callers. Window titles can repeat.

A guarded MCP call supplies an opaque, server-local observation ID. The
controller keeps one retained AX window reference and checks its identity
with `CFEqual`. AppKit supplies the PID, launch time and foreground state.
The controller checks focus and process identity after resolving the menu,
and the bridge checks menu item ownership before pressing. A detected focus
or process change or a press attempt invalidates the ID. Each check is
point-in-time, so a focus change that reverses between checks can go
undetected. AX checks and dispatch are separate calls.

The read tools report focused titles, app foreground state, and exposed
non-minimized dialog windows and sheets. Reported state depends on the
attributes supplied by Audacity. When AX returns a dialog-read error, the
response includes `dialog_read_error` and withholds the observation ID.
Window and dialog titles can include project and file names and are untrusted
UI data. The action outcome reflects whether the press was acknowledged,
rejected, or uncertain. Subsequent edits and delayed dialogs are checked
with a fresh read.

## References

- [Audacity 4.0.2 application options](https://github.com/audacity/audacity/blob/7472497768314bcd4c641ef6dc91e366d92b2fcc/src/app/commandlineparser.cpp)
- [Audacity Classic Filters DSP source](../internal/filters/UPSTREAM.md)
- [Apple Accessibility API](https://developer.apple.com/documentation/applicationservices/axuielement_h)
- [Codex MCP configuration](https://developers.openai.com/codex/mcp)
