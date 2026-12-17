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
./audacity-desktop-mcp probe source.wav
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
rate and keep the source channel order. Effects include Butterworth low-pass
and high-pass, amplify, invert, and linear fades. Consult `effects` for
parameters.

Classic mono and stereo inputs keep the classic WAV header. Multichannel or
WAVE_FORMAT_EXTENSIBLE inputs produce WAVE_FORMAT_EXTENSIBLE float output.
The output preserves a source speaker mask when it assigns each channel to a
defined WAV speaker position. Missing masks, masks with reserved speaker
bits, and masks with a speaker count that differs from the channel count
produce an unspecified layout (a zero mask in extensible output).

The batch renderer writes new WAV headers and audio data. It drops ancillary
RIFF chunks such as cue points, broadcast metadata, and INFO tags.

The default is up to four workers per batch. The server shares a
process-wide limit across requests, capped at 16 or the available Go CPU
parallelism, whichever is lower. Jobs return one result each in input order.
Failures are reported per job. The CLI exits with status 1 if any job fails.
Each output is published only when complete and must use a new path. Outputs
require a filesystem that supports hard links. A job never rewrites the source.
Start and end times are in seconds and are rounded to sample frames.

The `probe` command and `audacity_probe_wav` MCP tool report `frames`,
`duration_seconds`, `sample_rate`, `channels`, `encoding` (`pcm` or `ieee_float`),
and `bit_depth` using the same supported WAV formats as batch processing.
The probe reports a nonzero WAVE_FORMAT_EXTENSIBLE speaker mask as
`channel_mask`. If the mask identifies every speaker, it also reports
`channel_layout` in interleaved channel order. The probe skips sample data
and can inspect source files and finished WAVs with writes disabled.
See Microsoft's [WAVEFORMATEXTENSIBLE reference](https://learn.microsoft.com/en-us/windows/win32/api/mmreg/ns-mmreg-waveformatextensible)
for the speaker mask values.

Set `start_seconds` and `end_seconds` between zero and `duration_seconds`,
inclusive, with the rounded end at least one sample frame after the rounded
start. To get a bound from a frame index, divide the index by `sample_rate`.
For either filter, choose `cutoff_hz` strictly between zero and half of
`sample_rate`.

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

Register the executable as a local stdio server using an absolute path. Choose
the registration that matches the session's workflow.

For a session that creates WAV files or edits and exports project snapshots,
enable file output. Desktop status and menus remain available for inspection.

```sh
codex mcp add audacity-files -- /absolute/path/audacity-desktop-mcp serve --enable-file-output
```

For a session that dispatches Audacity menu commands, enable desktop writes.
Desktop commands act on the current GUI and can edit, save, or export from
Audacity through its menus.

```sh
codex mcp add audacity-desktop -- /absolute/path/audacity-desktop-mcp serve --enable-desktop-writes
```

Start a fresh Codex session and use `/mcp` to see the configured server. A
session with both registrations can use the tools from either server. Use
absolute paths for headless inputs and outputs.

`serve` without flags exposes inspection tools. The flags are additive. Pass
both flags for both permissions or keep using `--enable-writes`, the compatibility
flag that enables both. These flags apply to MCP tool exposure. The standalone
`batch`, `projects`, and `invoke` commands run on explicit invocation.

Project inspection in any profile uses a private temporary snapshot and may
create SQLite `-wal` and `-shm` sidecars alongside a source in WAL mode. The
source project database bytes are preserved. See the [project worker file handling](docs/headless-projects.md#file-handling-and-scope).

The `tools/list` response includes worker and batch limits, WAV effect
arguments, and project edit requirements. The batch tools accept the same job
fields as the CLI manifests. File-dependent requirements such as filter
cutoffs below the source Nyquist frequency and split points inside an audio
clip are checked during processing.

| Tool | What it does |
| --- | --- |
| `audacity_probe_wav` | Reads WAV header metadata from an absolute `path` |
| `audacity_list_effects` | Lists available headless effects |
| `audacity_process_batch` | Processes independent WAV jobs in parallel with file output enabled |
| `audacity_inspect_projects` | Opens saved project snapshots and reports audio tracks and label counts |
| `audacity_process_projects` | Edits and exports independent project snapshots with file output enabled |
| `audacity_status` | Reports desktop status and Accessibility access |
| `audacity_list_menu` | Lists exact menu titles and enabled states |
| `audacity_invoke_menu` | Dispatches a desktop menu command with desktop writes enabled |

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
