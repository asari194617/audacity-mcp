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

Pass `range_edits` to `audacity_process_batch` or to the existing `audacity-desktop-mcp batch` JSON manifest. For example, this deletes two pauses, inserts silence, and copies material to the beginning of the edited timeline:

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
    "edits": [
      {"track":0, "range_edit":{
        "type":"delete", "start_seconds":3, "end_seconds":4, "additional_tracks":[1]
      }},
      {"track":1, "range_edit":{
        "type":"copy_from_range", "start_seconds":0, "end_seconds":0.5,
        "at_seconds":1.5, "source_track":0
      }}
    ]
  }]
}
```

Send the example to `audacity_process_projects` or `audacity-desktop-mcp projects`. Use the track indices as they exist at the start of the edit. The optional `additional_tracks` list applies the same operation to distinct audio tracks in synchronization. This list and `track` must reference audio tracks with the same sample rate, which is used to round the timeline positions. Unselected tracks and label tracks keep their positions. For `copy_from_range` only, `source_track` can identify a different audio track to copy; the source's rate and channel count must match each target. Its selection is captured before editing any target. Without `source_track`, each target uses its own selected material. All bounds are measured relative to the project's audio timeline, including gaps and shorter tracks.

Range edits operate on whole, explicitly selected wave tracks. Ungroup any grouped clips on participating tracks before applying them so a range edit can never split a clip group across tracks. A project range edit is a separate entry from a clip edit, track state edit, or other operation. Split deletions and ripple deletions preserve surviving clip audio through trimming; inserting or pasting creates clip boundaries where needed, and copying across gaps preserves whitespace. Silence is destructive to the samples inside intersecting clips. Native Audacity may render an affected clip's pitch or speed before silencing it. Saved project duration derives from the last visible clip, so trailing gaps with no audio do not extend it.

## Availability, validation and retries

`audacity_capabilities` reports WAV range edit types and job limits, and the project worker's `range_edits` feature indicates support for project range editing. A project worker that does not acknowledge that feature cannot publish a range-edited project. Use a compatible worker from the same installation.

File output must be enabled for the MCP processing tools, and all inputs and outputs use the configured filesystem scope. The existing no-overwrite publication behavior applies. No desktop-write permission is needed.

Set `dry_run` to true on the batch to validate without publishing. For WAV jobs, validation checks the range plan and resulting duration through the `range_edits` check. Invalid types, time bounds, excessive plans, or an empty result cause an `invalid_job` error. For projects, the worker applies the plan to a private snapshot for preflight. Invalid track indices produce `track_not_found`; incompatible layouts, grouped clips, and invalid timeline bounds produce `invalid_range_edit`. The result includes the edit index for runtime edit validation errors. Fix the plan and retry with new output paths if necessary. Cancellation or an unsuccessful edit never modifies the source or publishes a partially edited snapshot.
