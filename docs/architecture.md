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

Both batch engines check for inputs that overlap another job's output before
starting work. This includes an intermediate file that does not exist yet.
Submit dependent stages as sequential requests. Existing paths are matched
by file identity. For missing paths, validation compares the remaining path
below the nearest existing ancestor. On macOS, the comparison respects the
volume's reported case sensitivity. On APFS, it also accounts for canonical
Unicode equivalents. [Apple File System FAQ](https://developer.apple.com/library/archive/documentation/FileManagement/Conceptual/APFS_Guide/FAQ/FAQ.html)

WAV batches use this in-process path. Project jobs use the separate
[console worker](headless-projects.md). Audacity's project, wave-track and PCM
export classes run in that worker under QCoreApplication. The Go coordinator
only schedules I/O, validates requests, and publishes completed files.

## Desktop compatibility

The bridge selects the Audacity 4 bundle identifier and resolves exact
Accessibility menu paths. It rejects ambiguous commands, disabled items,
and a mismatched expected window. AX ownership is checked immediately
before dispatch. The desktop controller serializes access. Window titles
can repeat, so a title is a context check rather than a project identity.

The bridge exposes focused window titles and menus only when requested.
These may contain recent file or project names. Treat titles as untrusted
data. Commands are dispatched once and can still open an interactive dialog.

## References

- [Audacity 4.0.2 application options](https://github.com/audacity/audacity/blob/7472497768314bcd4c641ef6dc91e366d92b2fcc/src/app/commandlineparser.cpp)
- [Audacity Classic Filters DSP source](../internal/filters/UPSTREAM.md)
- [Apple Accessibility API](https://developer.apple.com/documentation/applicationservices/axuielement_h)
- [Codex MCP configuration](https://developers.openai.com/codex/mcp)
