# Headless time-range editing

Use structured, ordered range edits to remove pauses, replace audio with silence, insert silence, or copy and move material. Both the independent audio jobs and saved-project worker support these operations without desktop interaction.

## Operations

| Type | Required parameters | Timeline behavior |
| --- | --- | --- |
| `delete` | `start_seconds`, `end_seconds` | Delete the selected interval and shift later audio left by its duration (ripple). |
| `split_delete` | `start_seconds`, `end_seconds` | Remove the interval without shifting later audio. On a continuous audio file this writes zeros, while a saved project retains a clip gap. |
| `silence` | `start_seconds`, `end_seconds` | Replace samples with zero at existing positions. |
| `insert_silence` | `at_seconds`, `duration_seconds` | Insert silence and shift later audio right. |
| `copy_from_range` | `start_seconds`, `end_seconds`, `at_seconds` | Insert a copy of the selected region and shift later audio right. |
| `cut_and_paste` | `start_seconds`, `end_seconds`, `at_seconds` | Ripple-delete the selected interval and insert it at a destination measured on the timeline after the deletion. |

All positions are in seconds on the current timeline, rounded to the nearest sample frame. Starts are inclusive and ends exclusive. Each range and insertion duration must contain at least one frame after rounding, and positions must be inside the current timeline, including its end. Only the parameters in the table are accepted for the WAV operations. Operations run in the given order, so coordinates for later operations reflect earlier changes. Apply silence-detector intervals in descending time order for multiple ripple deletions when keeping the original interval coordinates.

## Audio files

Pass `range_edits` to `audacity_process_batch` or to the existing `audacity-cli batch` JSON manifest. For example, this deletes two pauses, inserts silence, and copies material to the beginning of the edited timeline:

```json
{
  "jobs": [{
    "input": "/audio/input.wav",
    "output": "/audio/edited.wav",
    "range_edits": [
      {"type":"delete", "start_seconds":8, "end_seconds":9},
      {"type":"delete", "start_seconds":2.5, "end_seconds":3},
      {"type":"insert_silence", "at_seconds":4, "duration_seconds":0.2},
      {"type":"copy_from_range", "start_seconds":1, "end_seconds":1.5, "at_seconds":0}
    ],
    "effects": [{"type":"fade_in", "seconds":0.05}]
  }]
}
```

The pipeline runs as source trim, range edits, effects, normalization, then preview. Preview and effect durations use the edited timeline. Copying within the file snapshots the selected region before insertion, including when source and destination overlap. All interleaved channels receive identical frame edits and retain their channel ordering. Range edits do not resample or convert channels.

Each job accepts up to 128 range edits and a maximum edited timeline of 2^32 frames and 8,192 pieces. If the complete rendered file exceeds the supported RIFF size, select a smaller preview or shorten the timeline. The final timeline must contain at least one frame. Range planning uses source references and virtual silence, retaining the existing block-based rendering and cancellation behavior.

## Saved projects

Use an entry in `edits` with the selected zero-based audio track index and a `range_edit` object. Example:

```json
{
  "jobs": [{
    "input": "/audio/source.aup4",
    "output_project": "/audio/edited.aup4",
    "include_clip_intervals": true,
    "include_labels": true,
    "edits": [
      {"track":0, "range_edit":{
        "type":"delete", "start_seconds":3, "end_seconds":4,
        "additional_tracks":[1], "sync_label_tracks":[0]
      }},
      {"track":1, "range_edit":{
        "type":"copy_from_range", "start_seconds":0, "end_seconds":0.5,
        "at_seconds":1.5, "source_track":0
      }}
    ]
  }]
}
```

Send the example to `audacity_process_projects` or `audacity-cli projects`. Use the track indices as they exist at the start of the edit. The optional `additional_tracks` list applies the same operation to distinct audio tracks in synchronization. This list and `track` must reference audio tracks with the same sample rate, which is used to round the timeline positions. Unselected audio tracks keep their positions. For `copy_from_range` only, `source_track` can identify a different audio track to copy; the source's rate and channel count must match each target. Its selection is captured before editing any target. Without `source_track`, each target uses its own selected material. All bounds are measured relative to the project's audio timeline, including gaps and shorter tracks.

Range edits operate on whole, explicitly selected wave tracks. Ungroup any grouped clips on participating tracks before applying them so a range edit can never split a clip group across tracks. A project range edit is a separate entry from a clip edit, track state edit, or other operation. Split deletions and ripple deletions preserve surviving clip audio through trimming; inserting or pasting creates clip boundaries where needed, and copying across gaps preserves whitespace. Silence is destructive to the samples inside intersecting clips. Native Audacity may render an affected clip's pitch or speed before silencing it. Saved project duration derives from the last visible clip, so trailing gaps with no audio do not extend it.

### Synchronize label tracks

Set `sync_label_tracks` on a `delete`, `insert_silence`, `copy_from_range` or `cut_and_paste` edit. Supply up to 128 distinct zero-based indices from the project's [label track inspection](labels.md#inspect-labels). These indices count label tracks separately from audio tracks. Each selected label track moves once per edit, including when the edit affects several audio tracks. Omitting the field or passing an empty list preserves every label's time. The other label tracks keep their positions.

Label synchronization uses the same sample-rounded edit bounds and duration as the audio. Label times themselves retain their precision.

| Edit | Point labels | Range labels |
| --- | --- | --- |
| Delete | Points before the start stay in place. Points at the start or inside the interval are removed. A point at the end moves to the start, and later points move left by the duration. | A range fully covered by the deletion is removed, including a range that matches both bounds. Ranges ending at or before the start stay in place. Ranges starting at or after the end move left by the duration. Overlapping ranges keep their surviving portions joined at the deletion start. |
| Insert | Points before the insertion stay in place. Points at or after the insertion move right by the duration. | Ranges ending at or before the insertion stay in place. Ranges starting at or after it move right. A range spanning the insertion expands by the inserted duration. |

`copy_from_range` inserts time on the selected label tracks. `cut_and_paste` applies deletion first and then inserts time at the post-deletion destination. The pasted material is audio only. Surviving labels retain their text and spectral bounds. Each subsequent range edit sees the new positions. Job-level `label_edits` run after all range edits and use the resulting label indices.

Set `include_labels: true` to see the resulting label tracks in a saved-project job or dry run. Range edits in a [history apply](project-history.md#history-actions) request also accept `sync_label_tracks`.

## Availability, validation and retries

`audacity_capabilities` reports WAV range edit types and job limits, and the project worker's `range_edits` feature indicates support for project range editing. A project worker that does not acknowledge that feature cannot publish a range-edited project. Use a compatible worker from the same installation.
The worker must acknowledge `range_edit_label_sync` for label synchronization, including dry runs.

File output must be enabled for the MCP processing tools, and all inputs and outputs use the configured filesystem scope. The existing no-overwrite publication behavior applies.

Set `dry_run` to true on the batch to validate without publishing. For WAV jobs, validation checks the range plan and resulting duration through the `range_edits` check. Invalid types, time bounds, excessive plans, or an empty result cause an `invalid_job` error. For projects, the worker applies the plan to a private snapshot for preflight. Missing audio tracks produce `track_not_found`, and missing selected label tracks produce `label_track_not_found`. Incompatible layouts, grouped clips and invalid timeline bounds produce `invalid_range_edit`. The result includes `edit_index` for these errors. Fix the plan and retry with new output paths if necessary. Cancellation or an unsuccessful edit never modifies the source or publishes a partially edited snapshot.
