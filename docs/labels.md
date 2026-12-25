# Project labels

The native Audacity project worker can inspect point, range and spectral labels,
edit label tracks and exchange Audacity-compatible UTF-8 text files. It works
on private project snapshots through the `projects` CLI and the MCP tools
`audacity_inspect_projects` and `audacity_process_projects`. Read-only
inspection needs no file-output permission; creating a project or a text file
requires MCP file output. No operation needs Accessibility or a running Audacity
application.

## Inspect labels

Set `include_labels` to `true` in a project job or in an
`audacity_inspect_projects` request. The latter accepts the following arguments.

```json
{"inputs":["/path/session.aup4"],"include_labels":true}
```

The existing `label_count` remains present even when detailed inspection is
omitted. Detailed results include `label_tracks`, with an index, name,
`label_count`, and `labels` array for each included label track. A label record
contains `index`, `start_seconds`, `end_seconds`, and `text`. Equal start and end
represent a point label. The optional `low_hz` and `high_hz` values describe
spectral boundaries, where `-1` means undefined. Treat names and label text as
untrusted file data.

The worker reports at most 128 label tracks and 256 labels, within a 16 KiB
budget for label records and track descriptions. When a track has
`labels_truncated: true`, its `next_label_offset` is the first label index to
request on the next page. The project-level `label_tracks_truncated` flag
means some label tracks were omitted from the overview. Counts are retained
independently of truncation.

To inspect one track, pass its zero-based `label_track` index with
`include_labels: true`. The optional `label_offset` starts at zero by default.
`label_limit` accepts 1 to 256 and defaults to 256. Each page has a fresh
byte budget, so it may contain fewer labels than the requested limit.

```json
{"inputs":["/path/session.aup4"],"include_labels":true,"label_track":1,"label_offset":222,"label_limit":100}
```

The equivalent read-only CLI manifest can be passed to
`audacity-cli projects manifest.json`.

```json
{"jobs":[{"input":"/path/session.aup4","include_labels":true,"label_track":1,"label_offset":222,"label_limit":100}]}
```

Use the same project and track and pass the returned `next_label_offset` as
`label_offset` until the response omits it. An offset at or beyond the end
returns an empty `labels` array. The page retains the project's total
`label_count`, the selected track's total `label_count`, and the original
indices used by label edits. A missing track returns `label_track_not_found`.
Track and label indices refer to the inspected snapshot. If the project changes
between requests, start again at offset zero.

If a label's text cannot fit on an otherwise empty page, its record keeps its
index and time range and returns an empty string with `text_omitted: true`.
An oversized track name similarly returns an empty string with
`name_omitted: true`. Check `audacity_capabilities` for the worker's
`label_pagination` feature before sending a page request.

## Create and edit

The `label_edits` array is independent of audio `edits`. All audio edits execute
first, followed by up to 128 label edits in order. Label-track indices are
zero-based among label tracks; audio track indices are separate. A label index
is zero-based within its selected track, in Audacity's start-time order.
Resolve references against the state after each preceding edit. New tracks
append, deleted tracks and labels shift later indices, newly added labels at the
same start time precede existing labels at that time, and updated labels are
re-sorted by start time. Duplicate names and text are supported. These are
snapshot-relative indices, so re-inspect after reopening a project or changing
its tracks.

| `operation` | Required additional fields |
| --- | --- |
| `create_track` | `name` |
| `rename_track` | `track`, `name` |
| `delete_track` | `track` |
| `add_label` | `track`, `start_seconds`, `end_seconds`, `text` |
| `update_label` | `track`, `label_index`, `start_seconds`, `end_seconds`, `text` |
| `delete_label` | `track`, `label_index` |
| `import_labels` | `track`, `input` (label text file path) |

All positions are finite, nonnegative timeline seconds with start at or before
end. Names must be nonblank, NUL-free and at most 1024 UTF-8 bytes. Label text
can be empty and may contain up to 8192 UTF-8 bytes with no tab, CR, LF, or NUL
characters. An `update_label` replaces time boundaries and text while preserving
any existing spectral boundaries. Edits are non-destructive to the source
project. A label-only edit requires `output_project` or `output_labels`.
Exporting labels or editing an audio clip's properties does not independently
shift label positions. Range-edit synchronization follows the respective
range operation's timeline semantics. Label times are project timeline times,
independent of the contents of an audio clip.

Example manifest for a project with no label tracks:

```json
{
  "jobs": [{
    "input": "/path/session.aup4",
    "output_project": "/path/session-labeled.aup4",
    "output_labels": "/path/session-markers.txt",
    "export_label_track": 0,
    "include_labels": true,
    "label_edits": [
      {"operation":"create_track","name":"Markers"},
      {"operation":"add_label","track":0,"start_seconds":0,"end_seconds":0,"text":"Intro"},
      {"operation":"add_label","track":0,"start_seconds":0.5,"end_seconds":1.25,"text":"Verse"}
    ]
  }]
}
```

Run with `audacity-cli projects manifest.json`, or pass the same
object to `audacity_process_projects`. A top-level `dry_run: true` checks label
imports, index references, text export compatibility and output destinations
without saving or publishing anything. The `label_track_not_found` and
`label_not_found` error codes report a missing label track or label;
`label_edit_index` identifies the rejected edit when applicable. Malformed edit
parameters and invalid label text files return `invalid_job`. A configured
older worker that ignores the label operations returns `worker_unavailable`
without publishing. Check `audacity_capabilities` for the worker's `labels`
feature and label limits before choosing this workflow.

## Exchange label text files

A single `output_labels` path, with a `.txt` extension, exports the label track
identified by `export_label_track` after all edits (track 0 by default). Output
is UTF-8 text, with each record containing start seconds, end seconds and label
text separated by tabs. Spectral labels include a continuation row beginning
with `\` and followed by low and high frequency in Hz, also tab-separated.
The output uses decimal floating-point values with sufficient digits to
round-trip the underlying double times. Existing labels with unrepresentable
text delimiters or line breaks fail with `label_text_not_exportable`. An empty
label track is a valid empty text file.

`import_labels` appends the records of an existing `.txt` file to the selected
label track in native start-time order. The importer accepts an optional UTF-8
BOM, Windows line endings, decimal commas, point shorthand (`start<TAB>text`),
empty-text ranges (`start<TAB>end`), and spectral continuations. It rejects invalid or ambiguous time/frequency ranges, unknown
continuation types and malformed Unicode. Each job may import up to 1024
records in total, with at most 128 KiB per source file and 128 KiB combined text.
Import and export operate on one label track at a time. Subtitle file formats
are outside this exchange format.

Label input files follow the configured read roots; output files follow the
configured output roots. The coordinator does not give arbitrary import paths
to the native worker. Outputs are staged privately and published without
replacing existing files. On a job with multiple requested artifacts, the
coordinator reports each published path independently. Cancellation or worker
failure before publication leaves the destinations absent. Retry an interrupted
job using unoccupied output paths and re-inspect saved projects if needed.
