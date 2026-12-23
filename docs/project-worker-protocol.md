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

## Stem export extension

The [stem coordinator](stems.md) uses two optional v1 request fields.
Neither operation accepts saves or edits.

- An inspection with `stem_snapshot` (a fresh private path) makes a common
  SQLite snapshot of `input` and inspects a separate copy in `staged_project`.
  Its response includes a `stem` object with `frames` and `channels`.
  The coordinator requires this acknowledgement before starting renders.
- A WAV export with `stem_track` (a nonnegative audio track index) reads
  the common snapshot as `input`, isolates that track on a private copy,
  and verifies the staged PCM format and duration. Its `stem` object also
  includes the selected `track`. The response uses an empty `tracks` array
  and omits labels and eligibility because preparation already described
  the project. The coordinator requires the requested index and a matching
  frame count, channel count and sample rate before publication.

An older v1 worker can ignore these requests. Missing acknowledgement
prevents a mixed render from appearing at a stem destination.

## Request

| Field | Type | Meaning |
| --- | --- | --- |
| `input` | Required nonempty string | Source Audacity project path. The worker reads it through SQLite. |
| `staged_project` | Required nonempty string | Fresh path for the private project snapshot, including inspection jobs. |
| `staged_wave` | Optional string | Fresh path for WAV export. Defaults to an empty string. |
| `save_project` | Optional boolean | Save the edited snapshot as an Audacity 4 project. Defaults to false. |
| `include_clip_intervals` | Optional boolean | Include trimmed clip intervals in the track descriptions. Defaults to false. |
| `report_export_progress` | Optional boolean | Emit WAV export progress on stdout during export. Defaults to false. |
| `recover_autosave` | Optional boolean | Load recoverable autosave data when present. Defaults to false. |
| `edits` | Optional array or null | Up to 128 ordered edit objects. Omitted or null means no edits. |
| `preflight_edits` | Optional array | Apply up to 128 edits to a private inspection snapshot for a [dry run](dry-run.md). Requires omitted or null `edits`, no save, no WAV export and no stem fields. |

Paths must be free of NUL characters. The worker accepts at most 1 MiB of JSON
per request. Regular `edits` require a save or WAV export. Each edit has a required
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
with a nonzero exit code and diagnostics on stderr. The coordinator accepts a
response of up to 256 KiB, subject to the
[per-batch response budget](headless-projects.md#headless-limits-and-timeouts).
The coordinator owns the public job outcome and published artifact paths.
It publishes staged files after validating a successful response.

When the request sets `report_export_progress` and the worker reports WAV
export progress, stdout carries lines of the form
`audacity-export-progress N`. Here `N` is a strictly increasing whole
percentage from 1 to 100. Intermediate percentages may be skipped. Progress
lines are emitted only when requested and carry no job outcome data. The
response file supplies the authoritative result.

| Field | Type | Meaning |
| --- | --- | --- |
| `sample_rate` | Required positive number | Project sample rate in Hz. |
| `supports_preflight_edits` | Optional boolean | True when the worker understands `preflight_edits`. Older v1 workers ignore the request field and return an unedited inspection. The coordinator marks edits and post-edit eligibility as skipped without this capability. |
| `tracks` | Required array | Audio tracks after any requested edits. An empty project returns an empty array. |
| `label_count` | Integer | Number of labels across label tracks. The coordinator defaults an omitted count to zero. |
| `eligibility` | Optional object | `save_project` and `export_wav` checks, each with `supported` and an optional `reason` and `message` when blocked. |

Each track includes `index` (zero-based audio track index), `name`, `channels`,
`clip_count`, `gain_linear`, `pan`, `mute`, `start_seconds`, and
`end_seconds`. The worker describes the staged project after edits and uses
seconds for timeline positions.

When requested, a track can include `clip_intervals`, an array of objects with
`start_seconds` and `end_seconds`. The worker reports up to 256 intervals
across the project in track order. A track with omitted intervals includes
`clip_intervals_truncated: true` and retains its full `clip_count`.
Eligibility reasons are `unavailable_master_realtime_effect`,
`unavailable_track_realtime_effect`, and `no_audio` (export only). Older v1
workers may omit the interval and eligibility fields and ignore the optional
progress request.

### Edit failures

When an edit fails on the opened snapshot, the worker can write an optional
error object to the response file and still exit with code 1. For example,
the second edit selected an audio track that the project does not contain.

```json
{"error":{"reason":"track_not_found","edit_index":1}}
```

`edit_index` is the zero-based position of the first rejected edit in the
request. The coordinator accepts `track_not_found` for a missing audio track
and `invalid_split_point` for a split outside a clip or on its boundary. The
latter requires a `split_at_seconds` operation at that index. Both reasons
require an in-range integer index. The coordinator supplies the public error
message and never publishes staged files after a failed exit.

This optional v1 response keeps the invocation and exit codes unchanged.
Older coordinators ignore the file on failure. Older workers may omit it.
The coordinator uses `worker_failed` for absent, oversized, malformed or
unrecognized failure responses, and ignores any file left by a crash.
Cancellation and timeouts retain their own outcomes. Stderr is only used
for [local diagnostics](headless-projects.md#local-worker-diagnostics).

## Label extension

A worker with the `labels` feature acknowledges support with
`supports_labels: true`. The coordinator requires this acknowledgement before
reporting label operations or publishing requested artifacts. The optional v1
fields `include_labels`, `label_edits`, `staged_labels`, `export_label_track`,
and `label_dry_run` extend ordinary project requests. Label edits run after
audio edits; import operations carry parsed `records` instead of source file
paths. The label section of the response is bounded independently of the
existing project response limits and omitted unless requested. In a dry-run
request `export_label_track` validates the selected track and its serializable
label data without a `staged_labels` path. Missing references report
`label_track_not_found` or `label_not_found` with `label_edit_index` for the
failed edit; the coordinator validates the index before exposing it. See
[Project labels](labels.md) for the public operation fields and format.
