# Audacity project worker protocol

The Go coordinator in `internal/projects` launches one native worker process per
job. Both sides implement the v1 wire types in `worker_protocol.go` and
`native/project-worker/protocol.h`. This protocol is internal to the coordinator
and worker. The [project manifest](headless-projects.md) describes the CLI and
MCP interface.

## Version and invocation

`audacity-project-worker --protocol-version` exits successfully and prints
`1` followed by a newline on stdout. The coordinator requires that version
before sending jobs. It invokes the worker with a request file path and response
file path as the two arguments. Files contain a single UTF-8 JSON object.
The coordinator uses private staging paths and runs the worker with a private
working directory.

Changing the meaning, type, or required presence of a field or changing the
invocation or exit convention requires a new version. Optional additions can
use v1 when both peers tolerate unknown fields and the caller handles omitted
fields from older workers. A required new behavior needs an explicit capability
or a new version. The compatibility test uses
[`contract-v1.json`](../testdata/project-worker/contract-v1.json) from both the Go
tests and the real worker smoke test.

## Request

| Field | Type | Meaning |
| --- | --- | --- |
| `input` | Required nonempty string | Source Audacity project path. The worker reads it through SQLite. |
| `staged_project` | Required nonempty string | Fresh path for the private project snapshot, including inspection jobs. |
| `staged_wave` | Optional string | Fresh path for WAV export. Defaults to an empty string. |
| `save_project` | Optional boolean | Save the edited snapshot as an Audacity 4 project. Defaults to false. |
| `recover_autosave` | Optional boolean | Load recoverable autosave data when present. Defaults to false. |
| `edits` | Optional array or null | Up to 128 ordered edit objects. Omitted or null means no edits. |

Paths must be free of NUL characters. The worker accepts at most 1 MiB of JSON
per request. Edits require a save or WAV export. Each edit has a required
`track` field, a zero-based signed 32-bit nonnegative index among audio tracks,
and at least one operation.

| Operation | Value |
| --- | --- |
| `name` | A nonblank, NUL-free string, up to 1024 UTF-8 bytes. |
| `gain_db` | Finite number from −60 to 36 dB, inclusive. |
| `pan` | Finite number from −1 to 1, inclusive. |
| `mute` | Boolean, including explicit false. |
| `split_at_seconds` | Finite nonnegative number. The position must be inside a clip on the selected track. |

The worker validates the request before opening a snapshot. Track existence and
whether a split is inside a clip are checked against the opened project.

## Response

The worker exits with code 0 after writing the response. It reports failures
with a nonzero exit code and diagnostics on stderr. During a job, stdout has no
protocol role. The coordinator owns the public job outcome and any published
artifact paths. It only publishes staged files after a successful response.

| Field | Type | Meaning |
| --- | --- | --- |
| `sample_rate` | Required positive number | Project sample rate in Hz. |
| `tracks` | Required array | Audio tracks after any requested edits. An empty project returns an empty array. |
| `label_count` | Integer | Number of labels across label tracks. The coordinator defaults an omitted count to zero. |

Each track includes `index` (zero-based audio track index), `name`, `channels`,
`clip_count`, `gain_linear`, `pan`, `mute`, `start_seconds`, and
`end_seconds`. The worker describes the staged project after edits and uses
seconds for timeline positions.
