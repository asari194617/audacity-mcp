# Audacity Desktop MCP

A macOS CLI and local MCP server for parallel WAV jobs, parallel Audacity
project jobs, and standard Audacity 4 desktop controls. It includes the
Butterworth DSP used by Audacity Classic Filters. The same binary provides
the CLI and the local MCP server.

This project is independent of Audacity, Muse Group, and OpenAI.

## Install

### Homebrew on macOS

Add this repository as a tap and install the shared CLI and MCP executable:

```sh
brew tap asari194617/audacity-mcp https://github.com/asari194617/audacity-mcp.git
brew install --cask asari194617/audacity-mcp/audacity-mcp
audacity-desktop-mcp effects
```

To update both the CLI and MCP server, run:

```sh
brew update
brew upgrade --cask asari194617/audacity-mcp/audacity-mcp
```

Restart your MCP client after upgrading so it starts the new executable.
The Homebrew cask currently installs the
[`v0.2.0` prerelease](https://github.com/asari194617/audacity-mcp/releases/tag/v0.2.0).

### Download or build from source

Download `audacity-mcp-macos-universal.tar.gz` from
[GitHub Releases](https://github.com/asari194617/audacity-mcp/releases) and use
the README for that release. The `v0.2.0` prerelease supports headless WAV jobs
and desktop controls.

For saved-project commands, download the `audacity-mcp-macos-universal`
artifact from a successful `main` run in
[GitHub Actions](https://github.com/asari194617/audacity-mcp/actions/workflows/ci.yml)
and extract `audacity-mcp-macos-universal.tar.gz`. The archive contains license
notices and an ad-hoc signed executable for Apple Silicon and Intel running
macOS 13 or later. The executable includes the Audacity worker, Qt and the
native libraries needed by the project commands.

The Actions run also provides corresponding Go, Audacity and Qt source.
Use `audacity-desktop-mcp project-licenses` to read the embedded runtime notices.
See [portable build instructions](docs/headless-projects.md#build-on-macos)
to build the executable from source. Use the path to your executable in the
examples below when running a manual download or build.

## Process WAV files without the GUI

```sh
audacity-desktop-mcp effects
audacity-desktop-mcp batch manifest.json
# With an existing source.wav, a two-file parallel example:
audacity-desktop-mcp batch - <<'JSON'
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

Third-party plugin hosting and interactive dialogs use the desktop workflow.

## Open, edit, and export Audacity projects without the GUI

The `projects` command and its MCP tools use the bundled
[Audacity 4.0.2 project worker](docs/headless-projects.md). They accept both
`.aup3` and `.aup4` inputs. Audacity saves edited copies as `.aup4` and exports
a mixed PCM WAV file with supported built-in realtime effects. Each job can
rename audio tracks, set gain, pan or mute, and split clips. A read-only job
returns the audio tracks and label count.

```sh
audacity-desktop-mcp projects manifest.json
```

The launcher unpacks the signed project worker and its libraries into a
private temporary directory on the first project request. One worker process
runs per job against a private SQLite snapshot. The launcher removes the
runtime directory at shutdown.

## Codex and other MCP clients

Register the Homebrew executable as a local stdio server:

```sh
codex mcp add audacity -- "$(brew --prefix)/bin/audacity-desktop-mcp" serve --enable-writes
```

For a manual download or source build, substitute the absolute path to the
executable. If an existing `audacity` entry points to a different install,
run `codex mcp remove audacity` before adding it again and carry over any
custom arguments or environment variables. The Homebrew path stays the same
across upgrades, so you only need to register it once.

Start a fresh Codex session and use `/mcp` to see the configured server.
Omit `--enable-writes` for read-only access. Use absolute input and output paths
when calling the batch tool. The transport is local stdio.

| Tool | What it does |
| --- | --- |
| `audacity_list_effects` | Lists available headless effects |
| `audacity_process_batch` | Processes independent WAV jobs in parallel with writes enabled |
| `audacity_inspect_projects` | Opens saved project snapshots and reports audio tracks and label counts |
| `audacity_process_projects` | Edits and exports independent project snapshots with writes enabled |
| `audacity_status` | Reports desktop status and Accessibility access |
| `audacity_list_menu` | Lists exact menu titles and enabled states |
| `audacity_invoke_menu` | Dispatches a desktop menu command with writes enabled |

## Audacity desktop compatibility

The desktop tools require a running Audacity 4 app and macOS Accessibility
permission for the host. Headless batch processing does not require these.
Open **System Settings → Privacy & Security → Accessibility** if the status
shows that access is missing. The request command can show the system prompt.

```sh
audacity-desktop-mcp status --request-access
audacity-desktop-mcp menu Edit Clip
audacity-desktop-mcp invoke --expect-window 'Sample Project' Edit Clip Split
```

Use the exact menu path and focused window title reported on your Mac.
Desktop dispatch is serialized because commands act on the current GUI state.
A dispatch can open a dialog. Confirm the result in Audacity.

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
requests. Merging to `main` requires at least 80% overall Go statement coverage.
The run summary reports coverage, and the workflow uploads the HTML report and
raw profile. See
[architecture](docs/architecture.md), [manual macOS smoke test](docs/manual-smoke-test.md),
and [runtime benchmark](docs/benchmark.md).

## License

The complete executable and its combined source are distributed under GPLv3.
See the [distribution notice](LICENSES/Distribution.txt),
[upstream license](LICENSES/Audacity.txt), and
[vendored filter provenance](internal/filters/UPSTREAM.md).
The original Go code is also available under [MIT](LICENSE). The native
project worker is available under GPLv3, as documented in its source.
