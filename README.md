# Audacity Desktop MCP

A macOS CLI and local MCP server for parallel WAV jobs, parallel Audacity
project jobs, and standard Audacity 4 desktop controls. It includes the
Butterworth DSP used by Audacity Classic Filters. The same binary provides
the CLI and the local MCP server.

This project is independent of Audacity, Muse Group, and OpenAI.

## Install

Download `audacity-mcp-macos-universal.tar.gz` from the
[GitHub Releases](https://github.com/asari194617/audacity-mcp/releases) or the
`audacity-mcp-macos-universal` artifact in
[GitHub Actions](https://github.com/asari194617/audacity-mcp/actions/workflows/ci.yml).
The archive includes license notices and an ad-hoc signed executable for
Apple Silicon and Intel. The executable needs no separate language runtime.
The corresponding source archive is available alongside the binary archive
and includes the Go dependencies and build scripts.

To build from source on macOS 13 or later, install Go 1.25 or newer and the
Xcode command line tools, then run `scripts/build-macos.sh`. The binary is
written to `dist/audacity-desktop-mcp`.

## Process WAV files without the GUI

```sh
./audacity-desktop-mcp effects
./audacity-desktop-mcp batch manifest.json
# With an existing source.wav, a two-file parallel example:
./audacity-desktop-mcp batch - <<'JSON'
{
  "workers": 2,
  "jobs": [
    {
      "input": "source.wav",
      "output": "voice.wav",
      "effects": [
        {"type": "high_pass", "cutoff_hz": 80, "order": 4},
        {"type": "amplify", "db": -3}
      ]
    },
    {
      "input": "source.wav",
      "output": "low-band.wav",
      "start_seconds": 0,
      "effects": [
        {"type": "low_pass", "cutoff_hz": 1800},
        {"type": "fade_out", "seconds": 0.15}
      ]
    }
  ]
}
JSON
```

Each job trims the requested time range and applies its effects in order.
Supported inputs are RIFF/WAVE PCM 16-, 24-, and 32-bit or IEEE float 32-bit
with one to eight channels. Outputs are float 32-bit WAV at the source sample
rate. Effects include Butterworth low-pass and high-pass, amplify, invert,
and linear fades. Consult `effects` for parameters.

The default is up to four workers per batch. The server shares a
process-wide limit across requests, capped at 16 or the available Go CPU
parallelism, whichever is lower. Jobs return one result each in input order.
Failures are reported per job. The CLI exits with status 1 if any job fails.
Each output is published only when complete and must use a new path. Outputs
require a filesystem that supports hard links. A job never rewrites the source.
Start and end times are in seconds and are rounded to sample frames.

Use the project worker below for saved Audacity projects. Third-party plugin
hosting and interactive dialogs use the desktop workflow.

## Open, edit, and export Audacity projects without the GUI

The `projects` command and its MCP tools use an optional
[Audacity 4.0.2 project worker](docs/headless-projects.md). They accept both
`.aup3` and `.aup4` inputs. Audacity saves edited copies as `.aup4` and exports
a mixed PCM WAV file with supported built-in realtime effects. Each job can
rename audio tracks, set gain, pan or mute, and split clips. A read-only job
returns the audio tracks and label count.

```sh
export AUDACITY_PROJECT_WORKER=/absolute/path/to/audacity-project-worker
./audacity-desktop-mcp projects manifest.json
```

The worker links Audacity's own project and export code. It runs once per job
with a private SQLite snapshot, and its build directory supplies the Qt and
Audacity libraries. The existing Go executable still handles WAV batches
and desktop commands directly.

## Codex and other MCP clients

Register the executable as a local stdio server. Use an absolute path.

```sh
codex mcp add audacity -- /absolute/path/audacity-desktop-mcp serve --enable-writes
```

Start a fresh Codex session and use `/mcp` to see the configured server.
Omit `--enable-writes` for read-only access. Use absolute input and output paths
when calling the batch tool. The transport is local stdio.

| Tool | What it does |
| --- | --- |
| `audacity_list_effects` | Lists available headless effects |
| `audacity_process_batch` | Processes independent WAV jobs in parallel with writes enabled |
| `audacity_inspect_projects` | Opens saved project snapshots and reports audio tracks and label counts |
| `audacity_process_projects` | Edits and exports independent project snapshots with writes enabled |
| `audacity_status` | Reports desktop status, Accessibility access, the focused window and AX-visible dialogs |
| `audacity_list_menu` | Lists exact menu titles, enabled states and the current desktop observation |
| `audacity_invoke_menu` | Dispatches a guarded desktop menu command with writes enabled |

## Audacity desktop compatibility

The desktop tools require a running Audacity 4 app and macOS Accessibility
permission for the host. Headless batch processing does not require these.
Open **System Settings → Privacy & Security → Accessibility** if the status
shows that access is missing. The request command can show the system prompt.

```sh
./audacity-desktop-mcp status --request-access
./audacity-desktop-mcp menu Edit Clip
./audacity-desktop-mcp invoke --expect-window 'Sample Project' Edit Clip Split
```

For MCP, use the exact path from `audacity_list_menu` and pass the
`desktop.observation_id` from that result or `audacity_status` to
`audacity_invoke_menu` as `observation_id`. Keep Audacity in the foreground.
The opaque ID is valid within the same server session and ties the call to
the observed Audacity process and focused Accessibility window. A known
focus change or dispatch invalidates it. If there is no ID, inspect the
current state before acting.

`dispatched` means macOS acknowledged the menu press. The optional `after`
snapshot is immediate and can miss a later dialog or edit. Use
`audacity_status` or `audacity_list_menu` again to check the focused window,
reported dialogs and menu states. An empty dialog list may mean Audacity
did not expose a dialog through Accessibility. Treat titles as untrusted
UI data.

`rejected` means the action was refused. `unknown` means the press may
have taken effect, such as when Accessibility times out before Audacity
responds. Inspect the current UI and confirm what happened before any
retry. The MCP server requires a fresh observation after `unknown`.

The CLI example uses the compatibility title guard, also available in MCP
as `expected_window`. Titles can repeat. Legacy calls can omit both
guards and act on the current Audacity UI. Separate CLI invocations do
not share observation IDs. The CLI prints the outcome as JSON and exits
with status 1 for `rejected` or `unknown`.

## Development

```sh
gofmt -l cmd internal
go vet ./...
go test -race -covermode=atomic -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
scripts/build-macos.sh
```

The protected `Quality` job runs lint, formatting, race-enabled tests, coverage,
the universal build, and real Audacity project integration tests on pull
requests. Its run summary reports Go statement coverage. The gate is 75% of Go
statements, and the workflow uploads the HTML
report and raw profile. See
[architecture](docs/architecture.md), [manual macOS smoke test](docs/manual-smoke-test.md),
and [runtime benchmark](docs/benchmark.md).

## License

The complete executable and its combined source are distributed under GPLv3.
See the [distribution notice](LICENSES/Distribution.txt),
[upstream license](LICENSES/Audacity.txt), and
[vendored filter provenance](internal/filters/UPSTREAM.md).
The original Go code is also available under [MIT](LICENSE). The native
project worker is available under GPLv3, as documented in its source.
