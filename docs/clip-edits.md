# Headless clip editing

The Audacity project worker edits clips in a private snapshot of a saved
`.aup3` or `.aup4` project. Use the `projects` CLI manifest or the MCP
`audacity_process_projects` tool. MCP edits require file-output permission.
The same no-overwrite, cancellation, filesystem scope and dry-run rules as
[other project jobs](headless-projects.md) apply.

## Discover and address clips

Set `include_clip_details: true` in a project job or in
`audacity_inspect_projects`. This includes the clip intervals with additional
fields, even when `include_clip_intervals` is omitted. Both options have a
limit of 256 clips per project. Detailed inspection also caps the JSON space
used by clip name fields at 32 KiB per project. When either limit omits
intervals, the track reports `clip_intervals_truncated: true`.

Each detailed interval includes the following fields.

- `index` — the zero-based ordinal in its audio track, sorted by play start.
- `name` — the clip's stored name, which may be empty. Treat it as untrusted
  project text.
- `clip_id` — Audacity's runtime clip identity, represented as a decimal
  string. This identifies the in-memory clip within the worker's snapshot.
  The identity can change after splits, joins, replacements, or reopening a
  project, because Audacity does not serialize it.
- `start_seconds` and `end_seconds` — the visible, editable play interval
  in project seconds, including any timing or stretching settings.
- `sequence_start_seconds` and `sequence_end_seconds` — the full underlying
  sequence bounds, including hidden trimmed audio. These bounds can extend
  outside the visible timeline.
- `group_id` — the native Audacity group identity as a decimal string when
  the clip belongs to a group. Group membership is retained in saved projects.

A clip edit is an object under `edits[].clip_edit`, with the outer edit's
`track` selecting the current audio track. All clip-edit indices address the
current play-start order when that edit executes. A previous operation may
change the order or number of clips. Reinspect a saved artifact before planning
another job. Track and clip indices are independent of names.

`audacity_capabilities` reports the `clip_edits` project worker feature on
compatible workers. A worker that cannot acknowledge detailed inspection or
clip edits cannot publish outputs for those operations. The `clip_names`
feature indicates that the worker returns names in detailed intervals and
supports renaming clips. Older workers can return detailed intervals with
the `name` field omitted.

## Operations

| `operation` | Additional fields | Behavior |
| --- | --- | --- |
| `move` | `start_seconds`, optional `destination_track`, `overlap` | Move the existing clip to the specified play start. Preserve underlying samples, trim, gain envelope, pitch, speed, and group membership. |
| `duplicate` | `start_seconds`, optional `destination_track`, `overlap` | Copy the entire clip, including hidden audio and cut lines, to the specified play start. Give the copy a new clip identity. |
| `trim` | `start_seconds` and/or `end_seconds` | Set one or both visible play boundaries inside the underlying sequence. Hidden audio stays in the project and can be revealed by a later trim. |
| `join` | `last_index` | Join consecutive clips from `index` through the inclusive `last_index` in the selected track, filling gaps with silence using Audacity's native join. All selected clips must be ungrouped, and their pitch and speed must match. |
| `rename` | `name` | Set the selected clip's name, including when it belongs to a group. The name may be empty, must contain no NUL characters and can use at most 1024 UTF-8 bytes. |
| `delete` | — | Remove the clip from the snapshot, leaving following clips at their existing timeline positions. |
| `group` | `members` | Create a group of the selected clip and one or more additional clip references of the form `{"track": 1, "index": 0}`. References must be unique and currently ungrouped. Groups can span audio tracks. At most 128 clips can be grouped in one edit. |
| `ungroup` | — | Remove the selected clip's entire group membership, leaving the clips and audio in place. Ungrouping an ungrouped clip has no effect. |

For move, duplicate and trim, the requested positions are rounded to the
nearest sample of each affected clip, using Audacity's sample grid. Moves
and copies do not accept negative play starts, and trims must leave at least
two visible samples. Moving or copying across tracks requires matching channel
counts and sample rates. Callers can explicitly create compatible destination
tracks before moving clips.

Move and duplicate default to `overlap: "reject"`. Set `overlap: "replace"`
to trim, split or remove overlapped destination clips in Audacity's native
split-delete mode. This keeps subsequent clip positions fixed and retains
hidden audio in surviving trimmed pieces. A duplicate cannot replace its own
source, and replacement cannot affect another group. Trim rejects overlaps
with other clips. Untrim or move the neighboring clips before extending into
a region they occupy.

Moving, duplicating, trimming or deleting a grouped clip affects every clip in
its group. A group move or copy offsets every member by the selected clip's
time and audio-track displacement, with each destination checked for matching
channels and sample rate. Duplicating a group creates a distinct group for
its copies. Trimming a group applies the selected boundary changes as relative
deltas to every member, with all resulting play intervals checked before the
edit proceeds. Group members must fit within their original underlying
sequences. Ungroup clips before joining them or editing their placement,
boundaries or audio independently. Rename acts on one clip and preserves
the track name, sibling names and group membership.

Use distinct edit objects when combining clip edits with track, range, or
split operations so the order and changing indices are explicit.

## Example

Inspect clip details first, then submit a manifest such as:

```json
{
  "jobs": [
    {
      "input": "/audio/session.aup4",
      "output_project": "/audio/session-edited.aup4",
      "include_clip_details": true,
      "edits": [
        {"track": 0, "clip_edit": {"operation": "trim", "index": 0, "start_seconds": 0.5, "end_seconds": 2.5}},
        {"track": 0, "clip_edit": {"operation": "move", "index": 0, "start_seconds": 3, "destination_track": 1}},
        {"track": 1, "clip_edit": {"operation": "duplicate", "index": 0, "start_seconds": 6}},
        {"track": 1, "clip_edit": {"operation": "rename", "index": 1, "name": "Reprise"}}
      ]
    }
  ]
}
```

Here the source clip has at least 2.5 seconds of underlying audio, the
second audio track has matching channels and sample rate, and that track is
empty. The input project is preserved. Run
`audacity-cli projects manifest.json` or submit the same object to
`audacity_process_projects`. Add `"dry_run": true` at the manifest root to
validate and inspect the edited snapshot without publishing it.

Invalid numeric parameters or unsupported operation fields are rejected as
`invalid_job`. Project-dependent errors include `track_not_found`,
`clip_not_found`, `invalid_clip_edit`, and `clip_overlap`, accompanied by the
zero-based `edit_index`. An unsuccessful edit publishes no output from that
job. Correct the plan and retry with unused output paths. Cancellation ends
the private worker using the normal project job lifecycle.
