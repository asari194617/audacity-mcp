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
| `audacity_filesystem_scope` | Reports the active headless filesystem policy and configured paths |
| `audacity_process_batch` | Processes independent WAV jobs in parallel with writes enabled |
| `audacity_inspect_projects` | Opens saved project snapshots and reports audio tracks and label counts |
| `audacity_process_projects` | Edits and exports independent project snapshots with writes enabled |
| `audacity_status` | Reports desktop status and Accessibility access |
| `audacity_list_menu` | Lists exact menu titles and enabled states |
| `audacity_invoke_menu` | Dispatches a desktop menu command with writes enabled |

### Restrict headless MCP file access

Supply one or more `--read-root` and `--output-root` directories when
registering the server. For example, all three directories must already exist
in this setup.

```sh
codex mcp add audacity -- /absolute/path/audacity-desktop-mcp serve --enable-writes \
  --read-root /audio/recordings --read-root /audio/projects \
  --output-root /audio/exports
```

Either flag enables scoped mode. A missing read or output list denies that
type of access. Roots and job paths must be absolute and omit `..` path
components. The server opens the configured directories at startup. It
accepts both the configured spelling and its resolved path. Inside a root,
relative symbolic links can resolve within that same root. Absolute links and
links that escape the root are disallowed. Scoped project filenames must
refer directly to the database file so its SQLite sidecars can be identified
in the same directory.

Unconfigured MCP servers and standalone CLI commands use ordinary host
filesystem access. Scoped output parents must exist, and destinations must
be new. External volumes can be configured as roots and mounted subtrees are
included. Publication uses a hard link on the destination filesystem, which
must support hard links.

The project worker copies closed, checkpointed inputs to private system
scratch space in scoped mode. See [project file handling](docs/headless-projects.md#file-handling-and-scope)
for temporary files and the [local trust boundary](SECURITY.md#local-mcp-filesystem-scope).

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
