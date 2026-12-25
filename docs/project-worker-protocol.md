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

A compatible worker also accepts the optional `--features` invocation. It
prints whitespace-separated capability tokens and exits successfully. The current tokens are
`track_edits`, `create_import`, `realtime_effects`, `clip_edits`, `clip_names`,
`clip_pitch_speed`, `envelope_edits`, `range_edits`, `range_edit_label_sync`,
`labels`, `label_pagination`, `export_settings`, and `realtime_effect_catalog`.
The coordinator reports recognized tokens in
`audacity_capabilities`. The protocol-version and feature probes have independent
one-second deadlines after the runtime is prepared. A worker that does not
implement feature discovery remains usable for its existing v1 features.

Changing the meaning, type, or required presence of a field or changing the
invocation or exit convention requires a new version. Optional additions can
use v1 when both peers tolerate unknown fields and the caller handles omitted
fields from older workers. A required new behavior needs an explicit capability
or a new version. The compatibility test uses
[`contract-v1.json`](../testdata/project-worker/contract-v1.json) from both the Go
tests and the real worker smoke test.

## Realtime effect discovery

A worker advertising both `realtime_effects` and `realtime_effect_catalog`
accepts `--list-realtime-effects`. The coordinator invokes it in a private
scratch directory with a separate five-second deadline and bounded stdout.
It takes no project paths and does not publish any files. The command returns
a single JSON object with an `effects` array, using the same built-in factories
and native settings definitions as realtime effect editing. See
[realtime effect discovery](realtime-effects.md#discover-native-effects) for
the exposed factory and parameter shape. The worker writes only this metadata
to stdout; diagnostics use stderr. A missing optional token or a failed
catalog probe reports unavailable discovery, leaving existing protocol-v1
operations unaffected.

## Envelope extension

The optional `include_envelopes` request flag implies `include_clip_intervals` and `include_clip_details`.
It adds up to 512 native envelope control points in clip order along with
the sequence duration, default gain, interpolation and truncation fields.
The optional edit field `envelope_edit` uses the clip index, operation,
sequence-local time and operation-specific parameters described in the
[envelope manifest](project-envelopes.md).

A responding worker advertises `supports_envelope_edits: true` and the
`envelope_edits` feature token. The coordinator requires the acknowledgement
when the request includes envelope inspection or edits, including preflight
edits. An old v1 worker can ignore the fields, so a missing acknowledgement
prevents publication. A rejected envelope operation on a loaded snapshot
returns `invalid_envelope_point` with an edit index.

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

## Clip edit extension

The optional `include_clip_details` request field enables detailed clip
intervals, including ordinal `index`, runtime `clip_id`, underlying sequence
bounds and an optional native `group_id`. The `clip_edit` edit object supports
structured movement, trim, duplicate, join, rename, delete and grouping, with the
[field and operation rules](clip-edits.md) used by the public manifest. These
operations apply to regular or preflight edit requests. A compatible response
contains `supports_clip_edits: true`, required by the coordinator before
accepting detailed inspection or publishing any edited artifacts. The worker
can return `clip_not_found`, `invalid_clip_edit` or `clip_overlap` with an
edit index; these errors are recognized only for a matching clip edit.

A worker with the `clip_names` feature adds the stored `name` field to
detailed intervals, subject to the 32 KiB encoded clip name field budget.
The coordinator requires `supports_clip_names: true` before accepting a
successful worker result for a regular or preflight `rename` operation.
For older workers, detailed intervals can omit `name`.

## Request

| Field | Type | Meaning |
| --- | --- | --- |
| `input` | String | Source Audacity project path. The worker reads it through SQLite. Required unless `create_sample_rate` is set. |
| `create_sample_rate` | Optional integer | Create a new temporary project at this sample rate, from 1000 to 768000 Hz. Requires empty or omitted input and no autosave recovery. |
| `imports` | Optional array | Ordered private audio import plans. Each contains an `input` WAV path, optional zero-based audio `track` index, `start_seconds` position, and nonblank `name`. |
| `staged_project` | Required nonempty string | Fresh path for the private project snapshot, including inspection jobs. |
| `staged_wave` | Optional string | Fresh path for WAV export. Defaults to an empty string. |
| `float_wave` | Optional boolean | Render the private intermediate WAV in IEEE float32 for configurable export. Requires `staged_wave`. Defaults to false. |
| `save_project` | Optional boolean | Save the edited snapshot as an Audacity 4 project. Defaults to false. |
| `include_clip_intervals` | Optional boolean | Include trimmed clip intervals in the track descriptions. Defaults to false. |
| `report_export_progress` | Optional boolean | Emit WAV export progress on stdout during export. Defaults to false. |
| `recover_autosave` | Optional boolean | Load recoverable autosave data when present. Defaults to false. |
| `edits` | Optional array or null | Up to 128 ordered edit objects. Omitted or null means no edits. |
| `preflight_edits` | Optional array | Apply up to 128 edits to a private inspection snapshot for a [dry run](dry-run.md). Requires omitted or null `edits`, no save, no WAV export and no stem fields. |

Paths must be free of NUL characters. The worker accepts at most 1 MiB of JSON
per request. Regular `edits` require a save or WAV export. Each indexed edit
has a `track` field, a zero-based signed 32-bit nonnegative index among the
audio tracks immediately before that edit, and at least one operation.
For `create_channels` the coordinator uses the reserved `track: -1`
value. Deletion, duplication and reordering are separate operations.

| Operation | Value |
| --- | --- |
| `name` | A nonblank, NUL-free string, up to 1024 UTF-8 bytes. |
| `gain_db` | Finite number from −60 to 36 dB, inclusive. |
| `pan` | Finite number from −1 to 1, inclusive. |
| `mute` | Boolean, including explicit false. |
| `solo` | Boolean, including explicit false. |
| `create_channels` | 1 or 2, appends a new audio track; may include name, gain, pan, mute or solo. |
| `delete` | True, removes an indexed audio track. |
| `duplicate` | True, duplicates an indexed audio track immediately after the original. |
| `move_to` | Nonnegative integer, the final position among audio tracks. |
| `split_at_seconds` | Finite nonnegative number. The position must be inside a clip on the selected track. |
| `range_edit` | An ordered [time-range operation](range-editing.md#saved-projects), supplied separately from other operations. |
| `clip_pitch` | Object with nonnegative integer `index` and optional finite `pitch_semitones`, `tempo_ratio` or `speed_ratio`. See [clip pitch, tempo and speed](clip-pitch.md) for accepted values. |

A worker supporting `clip_pitch` advertises `clip_pitch_speed` in its features
and returns `supports_clip_pitch_speed: true`. The coordinator requires this
acknowledgement for a regular or preflight pitch edit. A failed clip pitch
operation returns `invalid_clip_pitch` with its `edit_index`. The optional clip
interval descriptions report nondefault `pitch_semitones` and `stretch_ratio`.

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
| `supports_project_imports` | Optional boolean | True when the worker understands project creation and ordered imports. For these requests the coordinator requires this acknowledgment before publication. |
| `export_source` | Optional object | Mix dimensions after edits and before realtime tails. Contains `sample_rate`, `channels`, `frames` and `encoding: "float32"`. Its presence acknowledges support for float32 intermediate renders. |
| `supports_preflight_edits` | Optional boolean | True when the worker understands `preflight_edits`. Older v1 workers ignore the request field and return an unedited inspection. The coordinator marks edits and post-edit eligibility as skipped without this capability. |
| `supports_range_edits` | Optional boolean | True when the worker understands `range_edit`. The coordinator requires this acknowledgement before publication and skips range preflight findings without it. |
| `supports_range_edit_label_sync` | Optional boolean | True when the worker understands `range_edit.sync_label_tracks`. Required when the request selects label tracks for synchronization, including preflight requests. A missing label track returns `label_track_not_found` with `edit_index`. |
| `supports_track_edits` | Optional boolean | True when the worker understands track lifecycle and solo edits. The coordinator requires this acknowledgement for extended edits before publication. |
| `tracks` | Required array | Audio tracks after any requested edits. An empty project returns an empty array. |
| `label_count` | Integer | Number of labels across label tracks. The coordinator defaults an omitted count to zero. |
| `eligibility` | Optional object | `save_project` and `export_wav` checks, each with `supported` and an optional `reason` and `message` when blocked. |

Each track includes `index` (zero-based audio track index), `name`, `channels`,
`clip_count`, `gain_linear`, `pan`, `mute`, `start_seconds`, and
`end_seconds`. Newer workers also report `solo` (a boolean). The worker describes the staged project after edits and uses
seconds for timeline positions.

When requested, a track can include `clip_intervals`, an array of objects with
`start_seconds` and `end_seconds`. The worker reports up to 256 intervals
across the project in track order. A track with omitted intervals includes
`clip_intervals_truncated: true` and retains its full `clip_count`.
Eligibility reasons are `unavailable_master_realtime_effect`,
`unavailable_track_realtime_effect`, and `no_audio` (export only). Older v1
workers may omit the interval and eligibility fields and ignore the optional
progress request.

### Import failures

When an audio import fails, the worker can write an optional error response
with `import_index` in place of `edit_index`. The coordinator requires an
in-range index and one of `invalid_import_audio`, `invalid_import_track` or
`import_overlap`. For example, the second import conflicted with an existing
clip.

```json
{"error":{"reason":"import_overlap","import_index":1}}
```

The worker receives only private audio copies. Imports run before ordered
edits. They cannot be combined with stem preparation or render requests.
During dry runs the worker can execute them in a temporary project without
saving or exporting. The coordinator rejects a successful legacy response
that omits `supports_project_imports` for a creation or import request.

### Configurable export extension

The coordinator requests `float_wave` for a configurable mix export and checks
the worker's `export_source` acknowledgement and the actual float32 header
before converting the private output. It rejects an older worker without the
acknowledgement before publishing any artifacts. Dry-run inspection uses the
same dimensions for validation without rendering audio.

### Export eligibility failures

If export is blocked after the worker applies the edits, it can write an
optional error object and exit with code 1.

```json
{"error":{"reason":"no_audio"}}
```

The coordinator recognizes `no_audio` only for a request with `staged_wave`.
It supplies the same public error code and message as preflight, including
for `float_wave` renders. The coordinator treats other unrecognized reasons,
missing responses and older workers without this response as `worker_failed`.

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
latter requires a `split_at_seconds` operation at that index. It also accepts
`invalid_track_position` for an out-of-range `move_to` destination on an edit
with that operation. All reasons require an in-range integer edit index. The coordinator supplies the public error
message and never publishes staged files after a failed exit.

This optional v1 response keeps the invocation and exit codes unchanged.
Older coordinators ignore the file on failure. Older workers may omit it.
The coordinator uses `worker_failed` for absent, oversized, malformed or
unrecognized failure responses, and ignores any file left by a crash.
Cancellation and timeouts retain their own outcomes. Stderr is only used
for [local diagnostics](headless-projects.md#local-worker-diagnostics).

## Realtime effect extension

A request may set `include_realtime_effects: true` to inspect the track and
master chains. An ordered edit may supply a `realtime_effect` object (see
[realtime effects](realtime-effects.md)) as its sole operation. Master edits
use `track: -1` in the internal worker protocol. A compatible worker returns
`supports_realtime_effects: true`. The coordinator requires this acknowledgement
for inspection and edits before publishing any outputs. When requested, the
response also contains `master_realtime_effects` and per-track
`realtime_effects`, with a chain-active flag, ordered effect IDs, settings,
availability and enable flags. The worker caps the total returned effects
at 128 and marks truncated chains. It returns `invalid_realtime_effect_edit`
or `unsupported_realtime_effect` with the rejected edit index on failure.

The worker returns `invalid_range_edit` with the edit index for invalid timeline bounds or incompatible or grouped audio tracks. The coordinator accepts this reason only for a requested `range_edit`.

## Label extension

A worker with the `labels` feature acknowledges support with
`supports_labels: true`. The coordinator requires this acknowledgement before
reporting label operations or publishing requested artifacts. The optional v1
fields `include_labels`, `label_edits`, `staged_labels`, `export_label_track`,
and `label_dry_run` extend ordinary project requests. Label edits run after
audio edits; import operations carry parsed `records` instead of source file
paths. The label section of the response is bounded independently of the
existing project response limits and omitted unless requested.

A worker with the `label_pagination` feature reports
`supports_label_pagination: true`. The coordinator requires this acknowledgement
when `label_track` selects one track for inspection. The optional `label_offset`
and `label_limit` fields apply to that track. Each truncated track description
on a supporting worker includes `next_label_offset`. A missing selected track
returns `label_track_not_found` without an edit index.

In a dry-run request, `export_label_track` validates the selected track and its serializable
label data without a `staged_labels` path. Missing references report
`label_track_not_found` or `label_not_found` with `label_edit_index` for the
failed edit; the coordinator validates the index before exposing it. See
[Project labels](labels.md) for the public operation fields and format.
