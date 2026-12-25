# Configure the local MCP server

Homebrew and the portable `v0.5.0` release include the
[Audacity 4.0.2 worker](headless-projects.md). The headless tools run over
local stdio without requiring the Audacity app or macOS Accessibility
permission.

Use the stable Homebrew executable path so the client picks up upgrades
when it restarts. Print the path and check the build before registering it.

```sh
printf '%s\n' "$(brew --prefix)/bin/audacity-mcp"
"$(brew --prefix)/bin/audacity-mcp" --version
```

Expect `audacity-mcp version v0.5.0`. Use `--version --json` to verify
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

Start a new Codex session after registration. Use one or more registrations
as needed. `--enable-writes` remains a compatibility alias for file output.
Remove `--enable-desktop-writes` from configurations using the current source.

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

Omit `--enable-file-output` for read-only file access. This example uses the
`output` subdirectory for all headless results.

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
| `wav.inspect.available` | Read WAV headers, analyze loudness, silence and exact-frequency amplitude, or read waveform and spectrogram data |
| `wav.process.available` | Process WAV files with `audacity_process_batch` |
| `wav.generate.available` | Generate new audio with `audacity_process_batch` |
| `projects.create.available` | Create a project and import audio with `audacity_process_projects` |
| `projects.inspect.available` | Inspect saved projects with `audacity_inspect_projects` |
| `projects.process.available` | Edit, save or export projects with `audacity_process_projects` |
| `projects.history.available` | Manage saved-project undo and redo with `audacity_project_history` |
| `projects.worker.features` contains `realtime_effect_catalog` | Discover [native realtime effect factories and parameters](realtime-effects.md#discover-native-effects) with `audacity_list_project_realtime_effects` |
| `transport.available` | Control [headless audio playback](headless-transport.md) with `audacity_transport` |
| `recording.record.available` | Control [headless recording](headless-recording.md) with `audacity_record_audio` |
| `duplex.available` | Run [stepped playback and capture](headless-duplex.md) with `audacity_run_duplex` |
| `measurement_ledger.inspect.available` | List pending points and attempt history in a [measurement ledger](measurement-ledger.md) |
| `measurement_ledger.update.available` | Initialize a measurement ledger, add or review captures, or export a CSV summary |

Unavailable operations report a machine-readable `reason` and a `setup_hint`.
After preparing the worker runtime, the capability check runs
`--protocol-version` with a one-second deadline that includes acquiring a
shared project slot. It reports `projects.worker.protocol_version` on success
and `projects.worker.timeout_ms` as 1000. It then runs `--features` with a
separate one-second deadline and reports recognized tokens in
`projects.worker.features`. A compatible older worker can report no features.
Worker paths and native output are excluded. The report also lists file formats, limits,
and the active `filesystem_scope`. Inspect each
job's outcome for file-specific results.

## Discover batch arguments

Some MCP clients reduce complex nested input schemas to generic job arrays.
Starting with `v0.5.0`, call `audacity_describe_batch` to retrieve the
argument schema and examples directly through MCP even when the client does
not display nested fields. The tool works with either file-output or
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
published audio. [`audacity_detect_silence`](silence.md) locates pauses. Use
[`audacity_waveform` and `audacity_spectrogram`](waveform-spectrogram.md)
for range-controlled visualization data. These scans work with WAV and
[supported compressed audio](audio-formats.md#inspect-audio-files) with file
output disabled. [`audacity_measure_frequency`](frequency-measurement.md)
measures exact-frequency amplitude and recording quality in WAV files. For
`audacity_process_batch`, each job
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

The project process example uses a progress token. See
[progress and cancellation](architecture.md#mcp-batch-progress-and-cancellation)
and [batch outcomes and retries](batch-outcomes.md).
