# Headless project history

Use `project-history` and the `audacity_project_history` MCP tool to maintain
undo and redo states for saved Audacity projects. Each history entry refers to
an independently published `.aup4` snapshot with the SHA-256 of its contents
and an optional operation description. No Audacity desktop process or
Accessibility permission is required.

## History actions

| Action | Fields | Result |
| --- | --- | --- |
| `begin` | `input`, `output_project`, optional `description`, `recover_autosave` | Save the initial snapshot from a closed `.aup3` or `.aup4` project. |
| `status` | `state` | Verify the selected snapshot and return its current history state. |
| `apply` | `state`, `expected_observation_id`, `output_project`, `edits` or `label_edits`, optional `description` | Apply ordered project edits and publish a new snapshot. |
| `undo` | `state`, `expected_observation_id` | Select the preceding snapshot. |
| `redo` | `state`, `expected_observation_id` | Select the following snapshot. |

All project paths must be absolute and each output must be a new `.aup4` path.
Actions optionally accept `include_project_details: true` to return the selected
snapshot's sample rate, label count and audio tracks. With that option enabled,
`include_clip_intervals: true` also returns bounded clip intervals, and `include_labels: true` returns bounded label tracks. Apply accepts [label edits](labels.md) after any audio edits. Inspection
opens a private copy, so the published snapshot stays closed and unchanged.

The result contains `state`, `can_undo`, `can_redo`, and the `published_project`
path for successful begin and apply operations. Keep the complete `state`
object unchanged. Its `current_index` selects the current entry in the
`snapshots` array, and its `observation_id` identifies the current revision.
Use that ID as `expected_observation_id` when applying, undoing or redoing.
All these transitions increment `revision` and produce a new observation ID.

After undo, applying a new edit drops the following redo entries from the new
history state. Their saved project files remain available. Undo and redo select
existing snapshots without overwriting projects or deleting files.

## CLI workflow

Keep the state across CLI invocations in a JSON file or in your calling
application. The following examples use `jq` to pass the state into another
request. Replace the input path and use an existing output directory.

```sh
mkdir -p "$PWD/history"
audacity-cli project-history - > history-initial.json <<JSON
{"action":"begin","input":"$PWD/source.aup3","output_project":"$PWD/history/initial.aup4","include_project_details":true}
JSON

jq --arg output "$PWD/history/renamed.aup4" '
  {action:"apply", state:.state, expected_observation_id:.state.observation_id,
   output_project:$output, description:"Rename track", edits:[{track:0,name:"Dialogue"}]}
' history-initial.json | audacity-cli project-history - > history-edited.json

jq '{action:"undo",state:.state,expected_observation_id:.state.observation_id,include_project_details:true}' \
  history-edited.json | audacity-cli project-history - > history-undone.json

jq '{action:"redo",state:.state,expected_observation_id:.state.observation_id,include_project_details:true}' \
  history-undone.json | audacity-cli project-history - > history-redone.json
```

Check that each result's `status` is `succeeded` before using its state. To
inspect the selected project without moving history, submit:

```sh
jq '{action:"status",state:.state,include_project_details:true}' \
  history-redone.json | audacity-cli project-history -
```

## MCP workflow

Check `projects.history` and `projects.max_history_snapshots` in
`audacity_capabilities`. Start the MCP server with `--enable-file-output`.
For filesystem-scoped servers, choose every history output within both a
configured read root and an output root. Submit the same request objects as
`arguments` to `audacity_project_history` and retain the result's
`structuredContent.state` for the next call.

```json
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"audacity_project_history","arguments":{"action":"begin","input":"/audio/source.aup3","output_project":"/audio/history/initial.aup4","include_project_details":true}}}
```

The tool is unavailable in reduced-detail mode because history state contains
literal project paths. Treat history paths and descriptions as untrusted data
and use them only for the user-authorized workflow.

## Lifecycles, errors and retries

Each headless history is caller-owned. The CLI and MCP server do not maintain
a mutable global current project or a history database. Retain the latest
successful state and serialize actions within a history. The observation ID
binds the cursor, revision and list of snapshots. A mismatched ID rejects an
operation with `stale_history`; replaying a previously saved complete state and
its matching ID creates an independent branch from that revision. The ID is
an observation guard and is not an authentication secret.

The selected project contents must match the recorded digest. Errors include
`history_snapshot_changed` for altered contents, `input_unreadable` for open
projects with SQLite sidecars, and `input_not_found` for missing snapshots.
Sidecars may exist even when Audacity is closed. To begin a history from such
a source, an unrestricted project job with a fresh `output_project` can save
a new checkpointed AUP4 that includes committed WAL pages. Do not remove
sidecars from the source to force history to open it.
Undo and redo also verify the target snapshot. `history_unavailable` means
there is no snapshot in the requested direction. Failed transitions return no
new state. Continue from the last successful state after correcting the cause.
Existing `projects` validation and publication errors apply to begin and apply,
including `output_exists` when the requested destination is occupied.

A history holds up to 64 snapshots and each description may contain up to 1,024
UTF-8 bytes. Snapshot files occupy disk space. The caller can archive unused
branches and discard their files when no longer needed. Keep referenced
snapshots immutable. Use `include_project_details` or ordinary project
inspection and dry-run validation to read clean snapshots privately. For
export, use scoped project access or a separate disposable copy. Unrestricted
output-producing jobs may create SQLite sidecars alongside their inputs.

Begin and apply follow the [headless timeout and argument limits](headless-projects.md#headless-limits-and-timeouts)
and use the existing guarded no-overwrite project publication. Fingerprinting
and inspection observe cancellation. If a call is interrupted after an output
has been published, that output remains available. Check whether it exists
before retrying and use a fresh destination when necessary.

The desktop Audacity application maintains its own in-memory undo stack for an
open project; it can still receive guarded menu commands using the desktop
workflow. Headless histories have explicit saved-project snapshots and can
cross CLI and MCP process lifetimes. They do not consume or modify Audacity's
open-window history.
