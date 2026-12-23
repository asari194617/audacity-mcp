# Architecture

Audacity Tools provides terminal commands and a local MCP server in one Go
executable using the official Go SDK. The CLI and MCP share the headless WAV
and project engines and the optional desktop controller. MCP exposes
inspection by default and gates file output and desktop dispatch independently.
The binary includes the Audacity DSP at build time and links the system
AppKit and ApplicationServices frameworks for desktop control through a
small Objective-C bridge.

## Headless processing

Both the WAV and saved-project workflows operate without launching the
Audacity desktop app or requesting Accessibility permission. WAV processing
embeds the upstream Biquad implementation used by Audacity Classic Filters
directly. A small C wrapper owns a filter cascade per file and channel. The
Go batch runner supplies WAV decoding, trimming, gain, polarity, fades, and
float WAV encoding.

Independent jobs stream fixed-size frames and share a bounded worker limit.
Filter state survives block boundaries and stays private to each job. Jobs
return in input order even when completions arrive out of order. Cancellation
is checked between blocks and before publication. Before rendering a WAV,
the writer checks the destination. An existing entry, including a dangling
symlink, fails that job with `output_exists`. Other jobs can proceed. The
writer stages the WAV in the destination directory and uses an atomic
no-overwrite link to protect files created after the check.

Both batch engines check for inputs that overlap another job's output before
starting work. This includes an intermediate file that does not exist yet.
Submit dependent stages as sequential requests. Existing paths are matched
by file identity. For missing paths, validation compares the remaining path
below the nearest existing ancestor. On macOS, the comparison respects the
volume's reported case sensitivity. On APFS, it also accounts for canonical
Unicode equivalents. [Apple File System FAQ](https://developer.apple.com/library/archive/documentation/FileManagement/Conceptual/APFS_Guide/FAQ/FAQ.html)

WAV batches use this in-process path. Project jobs use the separate
[console worker](headless-projects.md) built from Audacity 4.0.2. Audacity's
project, wave-track and PCM export classes run in that worker under
QCoreApplication. The Go coordinator schedules I/O, validates requests, and
publishes completed files. Portable
macOS builds embed an archive of the signed worker, its relocated dylibs and
Qt frameworks. The launcher extracts it to a private directory on the first
project request, shares it across workers, and removes it at shutdown.

## MCP batch progress and cancellation

For `audacity_process_batch`, `audacity_inspect_projects`,
`audacity_process_projects` and `audacity_export_stems`, include a unique
`"_meta": {"progressToken": "my-batch"}`
in the `tools/call` params to opt in. Tokens can be strings or integers in the
JSON safe integer range. Without a token the call returns its regular result.
The CLI writes its usual JSON. [MCP progress specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/progress)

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

Live menu inspection and dispatch require a running Audacity 4 desktop app
and macOS Accessibility permission for the host process.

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

For `audacity_invoke_menu`, the controller checks for cancellation after
acquiring the desktop lock and immediately before attempting the press.
If it sees cancellation at either check, it skips the press. Cancellation
can race with dispatch and cannot undo an attempted press. If you receive
no result, inspect Audacity and get a fresh observation before retrying.

The read tools report focused titles, app foreground state, and exposed
non-minimized dialog windows and sheets. Reported state depends on the
attributes supplied by Audacity. When AX returns a dialog-read error, the
response includes `dialog_read_error` and withholds the observation ID.
Window and dialog titles can include project and file names and are untrusted
UI data. The action outcome reflects whether the press was acknowledged,
rejected, or uncertain. Subsequent edits and delayed dialogs are checked
with a fresh read.

## Text and visibility

Treat returned paths, IDs supplied by the caller, project track names, menu
and window titles, dialog titles, and version text as untrusted data. Use
them literally for the authorized operation. The server's effect catalog
and error summaries are authored by the server.

Set `AUDACITY_MCP_REDUCED_DETAIL=1` in the MCP server launch environment to
redact echoed headless file paths, including requested and published paths.
Match jobs using their input order, index or caller-provided ID. Status and
error codes remain available. For projects, `project_saved` and `wav_exported`
mark artifacts that were published. A successful WAV job reports its frame
count. Capabilities still reports the filesystem scope mode, with root arrays
hidden in this profile.

Reduced-detail `audacity_status` reports the process count and preserves an
available opaque observation ID, while suppressing process IDs and visible
window and dialog titles. `audacity_list_menu` and `audacity_invoke_menu`
retain literal UI values for command selection and verification. Project
track names are returned in both modes.

Error messages use concise server-authored diagnostics instead of raw
filesystem errors and subprocess output. On the host, project failures
can be investigated using
[local worker diagnostics](headless-projects.md#local-worker-diagnostics).

## References

- [Audacity 4.0.2 application options](https://github.com/audacity/audacity/blob/7472497768314bcd4c641ef6dc91e366d92b2fcc/src/app/commandlineparser.cpp)
- [Audacity Classic Filters DSP source](../internal/filters/UPSTREAM.md)
- [Apple Accessibility API](https://developer.apple.com/documentation/applicationservices/axuielement_h)
- [Codex MCP configuration](https://developers.openai.com/codex/mcp)
