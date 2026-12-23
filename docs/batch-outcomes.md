# Batch outcomes and retries

The `batch`, `projects` and [`stems`](stems.md) commands write one JSON result
to stdout. The `audacity_process_batch`, `audacity_process_projects`,
`audacity_export_stems` and `audacity_inspect_projects` MCP tools return it in
`structuredContent` and as JSON text in `content`.

The result has a batch `status` and a `jobs` array in request order. Each job
includes its zero-based `index` and echoes the optional `id` from a WAV,
project or stem job. Keep the same ID when resubmitting a job in a smaller batch.
IDs correlate results with the caller's jobs and do not reserve destinations
or deduplicate requests. Submit a job that consumes an earlier output in a
separate batch. The coordinator rejects dependent paths before any job starts.

Each job has a `requested` object for the supplied destinations and a
`published` object for files made visible by that attempt. The keys are
`wav`, `audio` (compressed audio) and `project` and are present only for the applicable paths. A job that
published nothing has `"published": {}`. Read-only inspection succeeds
without publishing a file. The legacy WAV `output` field echoes the
requested path. The legacy project fields `saved_project` and `exported_wav`
continue to report published artifacts. In reduced-detail MCP mode, paths
are omitted. Job IDs, indices and statuses still identify results, and project
results use `project_saved`, `wav_exported` and `audio_exported` to mark published artifacts.
[Text and visibility](architecture.md#text-and-visibility)

## Status and errors

| Batch status | Meaning | CLI exit | MCP `isError` |
| --- | --- | --- | --- |
| `succeeded` | Every job succeeded. | 0 | false |
| `partial` | Some jobs succeeded, or a job published only some requested files. | 1 | false |
| `failed` | No job succeeded or published a file, and at least one failed for a reason other than cancellation. | 1 | true |
| `canceled` | All jobs stopped before publishing a file. | 1 | true |
| `invalid` | The batch was rejected before execution. | 2 | true |

An individual job is `succeeded`, `partial`, `failed`, or `canceled`.
A partially published job has `status: "partial"` and an `error_code` for
the operation that stopped it. That code can indicate cancellation or a
deadline. Cancellation leaves already published artifacts in place. If the
MCP client cancels the request or disconnects, it may receive no result.

Use `error_code` for decisions and `error` for human-readable diagnostics.
A batch-wide error places those fields on the top-level result. A rejected
execution batch has an empty `jobs` array. A [dry run](dry-run.md)
retains individual checks when paths conflict. An unavailable project worker is reported
on the batch and on each job. A malformed or unreadable CLI manifest also
returns a JSON result with an empty `jobs` array. CLI argument errors and
MCP arguments that fail SDK schema validation are reported by their
respective command or protocol handler before the batch engine runs.

When `batch`, `projects` or `stems` reads a manifest from stdin (with `-` or
no path), SIGINT and SIGTERM cancel the read without waiting for EOF. No jobs
start. The CLI exits with code 1 and writes one JSON result to stdout with
`status` and `error_code` both set to `canceled`, an `error` message, and
an empty `jobs` array.

| Error code | Meaning |
| --- | --- |
| `invalid_batch` | Invalid manifest, batch size, worker count, or conflicting paths within the batch. |
| `manifest_unreadable` | The CLI could not open or read the manifest. |
| `invalid_job` | Invalid job paths or parameters. |
| `input_not_found` | The source path is missing. |
| `input_unreadable` | The engine could not access a regular input file. |
| `invalid_wav` | The WAV header or format could not be read. |
| `invalid_audio` | The compressed audio could not be decoded within the supported audio limits. |
| `codec_unavailable` | The optional FFmpeg installation or the required codec is unavailable. |
| `output_exists` | The destination or one of its SQLite project sidecar paths (`-wal`, `-shm`, `-journal`) is occupied. |
| `publication_failed` | Staging or publishing an artifact failed. |
| `processing_failed` | Audio rendering or other job setup failed. |
| `worker_unavailable` | The project worker could not start or uses an incompatible protocol. |
| `track_not_found` | The selected audio track does not exist in the opened project. |
| `invalid_split_point` | The split falls in a gap, outside the track, or on a clip boundary. |
| `worker_failed` | The project worker crashed, returned an invalid response, or failed without a recognized reason. |
| `canceled` | The manifest read or job was canceled. |
| `deadline_exceeded` | The job ran out of time. |

### Correct a project edit

Read each job's `error_code` from the `projects` CLI result or the
`audacity_process_projects` MCP result, including in partial batches.
`track_not_found`, `invalid_track_position` and `invalid_split_point` include
a zero-based `edit_index` in that job's `edits` array. No output was published for that job. These
codes apply after opening the project. An omitted track index or a negative
split time still fails job or schema validation.

Inspect the same source using a CLI job with no edits or outputs, or call
`audacity_inspect_projects` over MCP. For `track_not_found`, set `track`
to the intended audio track index, accounting for preceding edits.
For `invalid_track_position`, set `move_to` to an existing audio track
index after preceding edits. For `invalid_split_point`,
request `include_clip_intervals: true` and choose a time strictly inside a
clip on that track. Allow for sample rounding and earlier splits in the job.
Retry the corrected job with its full edit list.

Older workers can report `worker_failed` for either edit problem. This
generic code gives no edit index. Check [local worker diagnostics](headless-projects.md#local-worker-diagnostics)
before deciding whether to retry.

## Resume a batch

Save the result and use each job's ID or index to match it to the original
manifest. Correct any failed input or parameter, and resubmit only
unsuccessful jobs. For a partially published project job, retain its source
and edits and omit the output fields for files listed under `published`.
For example, if `published.project` is present, omit `output_project` and
retry the WAV export. If its requested WAV path is occupied, choose a new
destination.

Publication never overwrites an existing path. An `output_exists` result
says only that the destination or a project sidecar path was occupied at
the time of the check or publication. A retry never claims that file as
an artifact it produced. If the response was lost,
the destination's existence alone cannot identify its creator. Use
independently verified artifacts where available and run any unconfirmed
work at fresh destinations. The job ID does not provide a persistent
execution receipt.
