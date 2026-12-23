# Headless clip gain envelopes

Use `audacity_inspect_projects` with `include_envelopes: true` to inspect
clip gain automation on an existing saved project. The CLI accepts the same
flag on each job in a `projects` manifest. Inspection automatically includes
clip intervals and detailed clip metadata. Use `sequence_start_seconds` to
translate between project timeline seconds and sequence-local point times.

A clip's envelope fields include:

- `envelope_points`: ordered explicit control points with `time_seconds`
  and `gain_linear`.
- `envelope_duration_seconds`: the full underlying clip duration, including
  trimmed audio, in seconds at the current stretch ratio.
- `envelope_default_gain`: the amplitude multiplier when no points are
  present (1 for Audacity wave clips).
- `envelope_interpolation`: the curve between points, exponential for
  Audacity wave clips.
- `envelope_points_truncated`: true when more points exist on this clip.

Inspection returns up to 256 clips and 512 envelope points across the
project. The points are returned in track order and chronological clip and
point order. Each point time is relative to the underlying clip sequence,
including hidden audio. Use the current clip index and the inspected
point times to edit an existing envelope. Move and trim operations use
Audacity's native clip behavior; moving a clip retains its local envelope
times, while stretching the clip rescales its envelope times.

The `envelope_edit` operation modifies the saved automation instead of
changing the underlying samples. The following manifest creates a gain
ramp starting from 25% amplitude to 100% amplitude over the first second
of a clip with at least one second of underlying audio.

```json
{
  "jobs": [
    {
      "input": "/audio/dialogue.aup4",
      "output_project": "/audio/automated.aup4",
      "output_wav": "/audio/automated.wav",
      "include_envelopes": true,
      "edits": [
        {
          "track": 0,
          "envelope_edit": {
            "clip_index": 0,
            "operation": "set",
            "time_seconds": 0,
            "gain_linear": 0.25
          }
        },
        {
          "track": 0,
          "envelope_edit": {
            "clip_index": 0,
            "operation": "set",
            "time_seconds": 1,
            "gain_linear": 1
          }
        }
      ]
    }
  ]
}
```

Run `audacity-desktop-mcp projects manifest.json` or pass the manifest to
`audacity_process_projects` with file output enabled. An inspection does
not require file-output permission.

Both `track` and `clip_index` are zero-based, with clips ordered by play
start time within their current track. Indices resolve after preceding
edits in the request. If an edit contains a split and an envelope
operation together, the split precedes the envelope operation. Use separate
ordered edits for clip lifecycle, pitch/speed changes and envelope operations.

Each operation uses finite, sequence-local times in the closed interval
from zero to the full underlying clip duration. Times are continuous
and do not snap to samples.

| Operation | Required parameters |
| --- | --- |
| `set` | `clip_index`, `time_seconds`, `gain_linear`. Inserts a new point or updates the point at the identical time. |
| `remove` | `clip_index`, `time_seconds`. Removes a point at the existing time. |
| `move` | `clip_index`, `time_seconds`, `to_time_seconds`. Moves an existing point, preserving its gain. The destination must be unoccupied unless the time is unchanged. |

The amplitude multiplier is between 0.0000001 and 4, inclusive, matching
Audacity's native envelope range. Before the first point and after the
last point the gain stays at the closest point's value. Between points
Audacity uses exponential interpolation. The clip envelope multiplies
track gain during mix and stem export. The saved AUP4 retains the original
samples and envelope points, including points on hidden trimmed audio.

A missing clip, time outside the sequence, ambiguous legacy duplicate
point time, or a missing point for remove or move fails with
`invalid_envelope_point` and the zero-based `edit_index`. A set at an
existing unique time updates it. Moving a point to an occupied time
fails without deleting either point. Choose the point times from a fresh
inspection of the project, particularly after save/reopen or stretching.

Invalid operation parameters fail validation before the worker starts.
Use `dry_run: true` in a processing manifest to validate envelope edits
on a private project copy without publishing. Outputs use the same
filesystem scope, cancellation and no-overwrite rules as other project
edits. Retrying a failed job after correcting the plan uses a fresh
snapshot. If an older worker does not acknowledge envelope support, the
coordinator refuses to publish the staged output.

Envelope support is listed as `envelope_edits` in the worker features
reported by `audacity_capabilities`. This feature requires a compatible
updated native worker.
