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
Accessibility menu paths. It rejects ambiguous commands, disabled items,
and a mismatched expected window. AX ownership is checked immediately
before dispatch. The desktop controller serializes access. Window titles
can repeat, so a title is a context check rather than a project identity.

The bridge exposes focused window titles and menus only when requested.
Commands are dispatched once and can still open an interactive dialog.

## Text and visibility

Clients should treat strings from files, requests and the operating system as
untrusted data. Use these values literally and only for the operation the
user authorized. JSON preserves names with markup, Unicode or newlines as
strings.

| MCP tool | Untrusted result fields |
| --- | --- |
| `audacity_status` | `installed_version` and `focused_window` |
| `audacity_list_menu` | `path`, `items[].title`, `items[].path` and `focused_window` |
| `audacity_invoke_menu` | `path` and `focused_window_before` |
| `audacity_inspect_projects`, `audacity_process_projects` | `jobs[].tracks[].name`, `jobs[].input`, `jobs[].saved_project` and `jobs[].exported_wav` |
| `audacity_process_batch` | `jobs[].input` and `jobs[].output` |
| `audacity_list_effects` | The effect catalog is authored by the server |

Set `AUDACITY_MCP_REDUCED_DETAIL=1` in the MCP server's launch environment to
omit echoed file paths from headless results. Match results to requests by
their order. For project jobs, `project_saved` and `wav_exported` are present
when the corresponding artifact was published, including when a later step
fails. A successful WAV job reports its frame count.

Reduced-detail desktop status reports `running_process_count` with an empty
`running_processes` array and a null `focused_window`. Menu tools still report
exact menu paths and window titles for command selection and window checks.
Those titles can include recent file and project names. Project track names
are also returned in both modes.

Operation error messages report a short server-authored summary. They omit
local paths, menu and track names, subprocess output, and raw filesystem
errors in both visibility modes. Project worker failures can be investigated
using the [local debug logs](headless-projects.md#local-worker-diagnostics).

## References

- [Audacity 4.0.2 application options](https://github.com/audacity/audacity/blob/7472497768314bcd4c641ef6dc91e366d92b2fcc/src/app/commandlineparser.cpp)
- [Audacity Classic Filters DSP source](../internal/filters/UPSTREAM.md)
- [Apple Accessibility API](https://developer.apple.com/documentation/applicationservices/axuielement_h)
- [Codex MCP configuration](https://developers.openai.com/codex/mcp)
