# Check a batch before publishing files

Set `"dry_run": true` at the top of a `batch` or `projects` manifest. Keep the
input paths, edits and output paths you plan to use. The MCP tools
`audacity_process_batch` and `audacity_process_projects` accept the same object.
Both tools still require `--enable-file-output` or `--enable-writes`, including
for dry runs. Use absolute paths for MCP.

```sh
audacity-cli batch - <<'JSON'
{
  "dry_run": true,
  "jobs": [
    {"id": "intro", "input": "source.wav", "output": "intro.wav", "end_seconds": 3},
    {"id": "music", "input": "music.wav", "output": "filtered.wav",
     "effects": [{"type": "low_pass", "cutoff_hz": 1200}]}
  ]
}
JSON

audacity-cli projects - <<'JSON'
{
  "dry_run": true,
  "jobs": [
    {"id": "dialogue", "input": "episode.aup3", "output_project": "edited.aup4",
     "output_wav": "mix.wav", "edits": [{"track": 0, "split_at_seconds": 2.5}]}
  ]
}
JSON
```

## Read the report

The result echoes `dry_run: true`. Read the batch and job `checks` arrays.
Each check has a `name` and a `status` of `passed`, `failed` or `skipped`.
A failed check has an `error_code` and `error`. A skipped check has a `reason`.

| Reason | Meaning |
| --- | --- |
| `execution_only` | Requires sample measurement, rendering or publication. |
| `prerequisite_failed` | A required input, parameter or worker check failed. |
| `worker_unsupported` | The worker cannot confirm this check. Use a worker with preflight support. |
| `canceled` | The job stopped before acquiring a processing slot. |

A job can succeed with skipped checks. Only a `passed` check confirms that
part of the plan. Operations outside the request can be omitted. Use each
job's zero-based `index` and optional `id` to match the findings to the
manifest. The job error summarizes the first failure, with cancellation
taking precedence. Read all checks for independent failures, such as a bad
trim and an occupied destination. Every `published` object is empty.

[Batch outcomes](batch-outcomes.md#status-and-errors) describes exit statuses,
MCP errors and the shared error codes. A dependency conflict gives the batch
`invalid_batch` and the affected jobs a `dependencies` check with
`path_conflict`. Dry runs retain job results in this case so other problems
can be corrected in the same pass. Each job reports its first path conflict.
Malformed requests or out-of-range batch sizes and worker counts can still
be rejected before individual checks run.

## What gets checked

- WAV jobs scan the header, round trim bounds to frames, construct the effect
  chain and check the planned RIFF size. For a [preview](preview.md), the
  `preview` check validates both bounds on the trimmed timeline. The planned
  `frames` count and `wav_size` check use only the rounded excerpt. Effects
  still use the full trimmed clip.
- For [normalization](normalization.md), the `parameters` check validates the
  mode, target and optional peak ceiling. The `normalization` measurement
  check is skipped with `execution_only`. Native WAV dry runs scan headers
  without decoding samples. [Compressed audio](audio-formats.md) dry runs
  check codec availability and decode inputs into private scratch storage to
  establish exact frame counts. No dry run calculates gain or renders effects. A non-finite sample or unavailable loudness
  reading can still cause execution to fail. The `preview` and
  `normalization` result objects are reserved for actual renders.
- Project jobs load a temporary snapshot with the requested recovery setting.
  The current worker applies edits in order, including Audacity's track and
  split checks. A rejected edit reports `track_not_found` or
  `invalid_split_point` and a zero-based `edit_index` on the job.
  The returned tracks describe the snapshot after successful edits.
  The worker checks save and WAV export eligibility without saving the edited
  project or rendering audio. Only requested outputs can fail eligibility.
  Reasons include `no_audio`, `unavailable_master_realtime_effect`,
  `unavailable_track_realtime_effect` and `unsupported_project_output`.
  An older v1 worker can return an unedited inspection. In that case edits
  and eligibility after edits are marked `skipped`. Eligibility is also
  skipped if the worker omits it.
- Output checks use the same filesystem scope as execution. They check parent
  directories, existing entries including dangling symlinks, and the
  `-wal`, `-shm` and `-journal` companions of a project destination.
  They create no destination or staging files there. Write access, free
  space and hard-link support are tested only during actual processing.

[Project file handling](headless-projects.md#file-handling-and-scope) also
applies during validation. Clean, closed inputs are copied into private
temporary storage first, so validation does not create sidecars next to
them. Unrestricted reads of sources with existing sidecars use SQLite backup
to include committed WAL pages. Scoped mode requires a closed, checkpointed
project. Allow space for the private copy and the worker snapshot. The
coordinator removes job scratch files when the worker finishes.

**A dry run reserves no paths.** To execute, omit `dry_run` or set it to
`false`. Execution repeats its checks against the current inputs, worker
and destinations. A file created in the meantime is protected by the final
no-overwrite link.
