# Configure the local MCP server

Homebrew and the portable `v0.4.2` release include the
[Audacity 4.0.2 worker](headless-projects.md). WAV and saved-project tools
run over local stdio. Only live desktop tools need the Audacity app and
macOS Accessibility permission. For `v0.2.0`, use `audacity-desktop-mcp serve --enable-writes` to enable both write permissions.

Use the stable Homebrew executable path so the client picks up upgrades
when it restarts. Print the path and check the build before registering it.

```sh
printf '%s\n' "$(brew --prefix)/bin/audacity-mcp"
"$(brew --prefix)/bin/audacity-mcp" --version
```

Expect `audacity-mcp version v0.4.2`. Use `--version --json` to verify
`"project_runtime_bundled": true`. When migrating from `v0.4.1` or earlier,
replace `audacity-desktop-mcp` with `audacity-mcp` and remove `serve`
from the argument list.
For a manual installation, substitute the executable's absolute path in
the examples below. Set `AUDACITY_PROJECT_WORKER` in the MCP environment
only when using a separate worker.

## Codex configuration

For inspection, register the default profile.

```sh
codex mcp add audacity -- "$(brew --prefix)/bin/audacity-mcp"
```

For WAV or project outputs, enable file output. The default profile also
supports read-only project inspection when the worker is available. The
portable executable configures its bundled worker automatically.

```sh
codex mcp add audacity-files -- "$(brew --prefix)/bin/audacity-mcp" --enable-file-output
```

For a desktop session that dispatches menu commands, enable desktop writes.

```sh
codex mcp add audacity-desktop \
  -- "$(brew --prefix)/bin/audacity-mcp" --enable-desktop-writes
```

Start a new Codex session after registration. Use one or more registrations
as needed. A single server can enable both permissions with both flags.
Existing configurations can continue to use `--enable-writes` to enable both.

## JSON configuration for other clients

Clients that use an `mcpServers` object can register the headless file workflows
on a single local stdio server as shown here. Replace `command` with the
absolute path printed above. Use the literal path in JSON. The root
directories must already exist.
Omit both root flags for ordinary host filesystem access, or see
[filesystem scoping](../README.md#restrict-headless-mcp-file-access) to choose
which directories and kinds of access to allow.

```json
{
  "mcpServers": {
    "audacity": {
      "command": "/opt/homebrew/bin/audacity-mcp",
      "args": [
        "--enable-file-output",
        "--read-root", "/absolute/path/audio",
        "--output-root", "/absolute/path/audio/output"
      ]
    }
  }
}
```

Add `--enable-desktop-writes` to enable optional desktop dispatch on the same
server. Omit `--enable-file-output` for read-only file access. This example
uses the `output` subdirectory for all headless results.

## Choose a workflow

Call `audacity_capabilities` after connecting. Clients handle initialization
automatically. If sending raw stdio messages, send each JSON object on one
line. Wait for the `initialize` response before sending
`notifications/initialized` and tool requests.

```jsonl
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"example","version":"1.0.0"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"audacity_capabilities","arguments":{}}}
```

Read the report in `result.structuredContent`.

| Report field | Operation |
| --- | --- |
| `wav.inspect.available` | Read WAV headers, analyze loudness and silence, or read waveform and spectrogram data |
| `wav.process.available` | Process WAV files with `audacity_process_batch` |
| `projects.inspect.available` | Inspect saved projects with `audacity_inspect_projects` |
| `projects.process.available` | Edit, save or export projects with `audacity_process_projects` |
| `transport.available` | Control [headless audio playback](headless-transport.md) with `audacity_transport` |
| `desktop.inspect.available` | Browse menus with `audacity_list_menu` |
| `desktop.invoke.available` | Dispatch commands with `audacity_invoke_menu` |

The report evaluates each workflow independently. A desktop reason such as
`audacity_not_running` can coexist with available WAV and project tools.

Unavailable operations report a machine-readable `reason` and a `setup_hint`.
The worker check passes only `--protocol-version` and has five seconds to
acquire a shared project slot and receive a compatible version response.
It reports `projects.worker.protocol_version` on success. Worker paths and
native output are excluded. The report also lists file formats, limits,
desktop Accessibility, and the active `filesystem_scope`. Inspect each
job's outcome for file-specific results.

## Discover batch arguments

Some MCP clients reduce complex nested input schemas to generic job arrays.
For server builds exposing `audacity_describe_batch` in `tools/list`, retrieve
the argument schema and examples directly through MCP even when the client
does not display nested fields. The tool works with either file-output or
read-only registration and does not open any files.

```jsonl
{"jsonrpc":"2.0","id":"batch-arguments","method":"tools/call","params":{"name":"audacity_describe_batch","arguments":{"tool":"audacity_process_batch"}}}
{"jsonrpc":"2.0","id":"generator-fields","method":"tools/call","params":{"name":"audacity_describe_batch","arguments":{"tool":"audacity_process_batch","field":"jobs.generator"}}}
{"jsonrpc":"2.0","id":"clip-members","method":"tools/call","params":{"name":"audacity_describe_batch","arguments":{"tool":"audacity_process_projects","field":"jobs.edits.clip_edit.members"}}}
```

Parse `result.structuredContent.schema_json` as JSON to read the same schema
that `tools/list` advertises. Both this field and each example's
`arguments_json` are strings, so clients with limited nested-schema support
can retain the full JSON. Omit `field` to return the entire argument schema
and example requests. For a smaller response, choose a dot-separated property
path; the tool traverses array items automatically. Constraints on enclosing
objects can still apply, so consult the complete schema for cross-field
requirements.

Replace the absolute paths in the examples with paths appropriate to the
session. Use `file_output_enabled` to see whether the batch tools are
registered and `audacity_capabilities` to check worker, codec and scope
availability. Use `dry_run` to validate the resulting batch before publishing
outputs.

## WAV processing

When `wav.inspect.available` is true, probe the source for its sample rate and
duration. Call `audacity_list_effects` for typed [effect parameters and ranges](destructive-effects.md). With
`wav.process.available` true, use an absolute path for the input and a new output
path.

```jsonl
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"audacity_probe_wav","arguments":{"path":"/absolute/path/audio/source.wav"}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"audacity_list_effects","arguments":{}}}
{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"audacity_process_batch","arguments":{"workers":2,"jobs":[{"input":"/absolute/path/audio/source.wav","output":"/absolute/path/audio/output/voice.wav","effects":[{"type":"high_pass","cutoff_hz":80},{"type":"amplify","db":-3}]}]}}}
```

Use [`audacity_analyze_audio`](audio-analysis.md) to measure the source and
published WAV. [`audacity_detect_silence`](silence.md) locates pauses. Use
[`audacity_waveform` and `audacity_spectrogram`](waveform-spectrogram.md)
for range-controlled visualization data. These scans work with file output
disabled. For `audacity_process_batch`, each job
can set a [normalization target](normalization.md) after effects and select
a [preview interval](preview.md) on the trimmed timeline.

## Saved Audacity projects

When `projects.inspect.available` is true, use the first request to inspect a
saved project. Use the returned track indices to construct edits. When
`projects.process.available` is true, use the second request to save an edited
copy and export audio to new paths.

```jsonl
{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"audacity_inspect_projects","arguments":{"inputs":["/absolute/path/audio/legacy.aup3"],"include_clip_intervals":true}}}
{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"audacity_process_projects","_meta":{"progressToken":"edit-project-1"},"arguments":{"jobs":[{"input":"/absolute/path/audio/legacy.aup3","output_project":"/absolute/path/audio/output/edited.aup4","output_wav":"/absolute/path/audio/output/edited.wav","edits":[{"track":0,"gain_db":-4}]}]}}}
```

To [validate a plan](dry-run.md), set `"dry_run": true` beside `jobs` in
the arguments of `audacity_process_batch` or `audacity_process_projects`.
Keep file output enabled. Check each job for skipped or failed checks
before submitting the same plan without `dry_run`.

For [time-aligned stems](stems.md), choose one new WAV destination per
track. Enable file output and use a worker with stem support. The protocol
version check alone cannot confirm this extension. Older v1 workers return
an inspection without the required acknowledgement, which the server reports
as `worker_unavailable`.

```jsonl
{"jsonrpc":"2.0","id":"stems","method":"tools/call","params":{"name":"audacity_export_stems","arguments":{"input":"/absolute/path/audio/legacy.aup3","stems":[{"track":0,"output_wav":"/absolute/path/audio/output/track-0.wav"}]}}}
```

## Desktop commands

Open one Audacity 4 instance and grant the MCP host macOS Accessibility access.
Use `audacity_list_menu` to confirm the exact path and the command's enabled
state. When `desktop.invoke.available` is true, replace the sample
`observation_id` with the value from `result.structuredContent.desktop.observation_id`
of the preceding read. Substitute the menu path reported by Audacity and keep
the observed window in the foreground. Read the status again after dispatch.

```jsonl
{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"audacity_status","arguments":{}}}
{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"audacity_list_menu","arguments":{"path":["Edit","Clip"]}}}
{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"audacity_invoke_menu","arguments":{"path":["Edit","Clip","Split"],"observation_id":"OBSERVATION_ID_FROM_MENU_RESULT"}}}
```

The project process example uses a progress token. See
[progress and cancellation](architecture.md#mcp-batch-progress-and-cancellation)
and [batch outcomes and retries](batch-outcomes.md).
