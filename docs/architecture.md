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

## MCP batch progress and cancellation

For `audacity_process_batch`, `audacity_inspect_projects`, and
`audacity_process_projects`, include a unique `"_meta": {"progressToken": "my-batch"}`
in the `tools/call` params to opt in. Tokens can be strings or integers in the
JSON safe integer range. Without a token the call returns its regular result.
The CLI writes its usual JSON without progress notifications.
[MCP progress specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/progress)

Each `notifications/progress` message echoes the token. The total is the job
count. Each job contributes up to one unit to the strictly increasing
progress value. The message describes the current phase and, after the batch
is queued, how many jobs have finished, including failures. WAV rendering
reports frame progress. Project jobs report WAV export percentages when
the installed console worker supports them. Messages may skip intermediate
steps. The server sends the first update for a phase and the final update
immediately, and limits other updates to four per second per call.
The tool result still reports the outcome of each job in manifest order.

To cancel, send `notifications/cancelled` with the `tools/call` request ID.
A client should mark the call cancelled locally and stop expecting a result.
Older protocol versions can still deliver a response after cancellation.
Ignore late progress or responses for the cancelled request. The server
stops sending progress when it observes cancellation and the call ends
after active workers stop and remove their staging files.
[MCP cancellation specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/cancellation)

An output already linked at its requested destination survives cancellation.
Each link is atomic, and a project job can publish its saved project and WAV
separately. If cancellation leaves you without a result, check each requested
destination independently before retrying. Use fresh paths to retry work whose
outcome is uncertain. The server will refuse to overwrite existing files.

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
