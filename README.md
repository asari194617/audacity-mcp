# Audacity MCP

A macOS CLI and local MCP server for headless audio processing with optional
Audacity 4 desktop controls. Process WAV files or use the bundled worker to
inspect, edit and export saved Audacity projects. Both workflows run independent
jobs in parallel without the Audacity desktop app or macOS Accessibility
permission.

The executable (`audacity-desktop-mcp`) provides both the CLI and the MCP
server. It includes the Butterworth DSP used by Audacity Classic Filters.
The executable name is retained for compatibility with existing installations
and MCP configurations.

This project is independent of Audacity, Muse Group, and OpenAI.

## Install

### Homebrew on macOS

The cask installs the [`v0.4.1` prerelease](https://github.com/asari194617/audacity-mcp/releases/tag/v0.4.1)
with the Audacity project worker on Apple Silicon and Intel. Add the tap first.

```sh
brew tap asari194617/audacity-mcp https://github.com/asari194617/audacity-mcp.git
```

If Homebrew 7 requires approval, review the [cask](Casks/audacity-mcp.rb)
before trusting it. Older Homebrew versions can skip this step.

```sh
brew trust --cask asari194617/audacity-mcp/audacity-mcp
```

Install the cask and check the executable at the stable Homebrew path.

```sh
brew install --cask asari194617/audacity-mcp/audacity-mcp
"$(brew --prefix)/bin/audacity-desktop-mcp" --version
"$(brew --prefix)/bin/audacity-desktop-mcp" effects
```

Check for `"version": "v0.4.1"` and `"project_runtime_bundled": true`, then
try the [WAV quick start](#process-wav-files-without-the-gui) or
[inspect a project](#open-edit-and-export-audacity-projects-without-the-gui).

To upgrade an existing installation of the CLI and MCP server, run the
following commands.

```sh
brew update
brew upgrade --cask asari194617/audacity-mcp/audacity-mcp
"$(brew --prefix)/bin/audacity-desktop-mcp" --version
```

Restart your MCP client after upgrading so it starts the new executable.

### Check which build you use

Compare `command -v audacity-desktop-mcp` with the absolute path in your
MCP client configuration. Run that exact executable with `--version` to
identify the build without starting the worker. The older `v0.2.0` lacks
this flag. Use `brew list --cask --versions audacity-mcp` to check the
installed cask and `--help` to list commands on your version.

| Build | CLI commands | Write flags for `serve` |
| --- | --- | --- |
| Homebrew `v0.4.1` and release `v0.4.0` | `--version`, `effects`, `probe`, `analyze`, `waveform`, `spectrogram`, `detect-silence`, `formats`, `export-formats`, `plugins`, `audio-unit-info`, `apply-audio-unit`, `record-devices`, `record`, `transport`, `batch`, `projects`, `stems`, `project-history`, `project-licenses`, `status`, `menu`, `invoke`, `serve` | `--enable-file-output` and `--enable-desktop-writes` separately or together, or `--enable-writes` for both |
| Earlier [`v0.3.0`](https://github.com/asari194617/audacity-mcp/releases/tag/v0.3.0) | `--version`, `effects`, `probe`, `analyze`, `detect-silence`, `batch`, `projects`, `stems`, `project-licenses`, `status`, `menu`, `invoke`, `serve` | `--enable-file-output` and `--enable-desktop-writes` separately or together, or `--enable-writes` for both |
| Legacy [`v0.2.0`](https://github.com/asari194617/audacity-mcp/releases/tag/v0.2.0) | `effects`, `batch`, `status`, `menu`, `invoke`, `serve` | `--enable-writes` enables both WAV output and desktop dispatch |

The `--version` JSON includes `version` (a release tag, Go development
pseudo-version or `devel`), `revision` (source commit or `unknown`), and
`project_runtime_bundled`. A portable build includes the project runtime.
A development launcher needs a separate worker for `projects` and `stems`
and has no embedded notices. The bundle flag stays the same if you override
the worker.

### Download or build from source

Download `audacity-mcp-macos-universal.tar.gz` from the
[`v0.4.1` prerelease](https://github.com/asari194617/audacity-mcp/releases/tag/v0.4.1).
[Verify the download](docs/release-provenance.md#verify-a-download) before
extracting it. The archive contains license notices and the same ad-hoc
signed universal executable as the cask, including the
[Audacity project worker](docs/headless-projects.md), Qt and native libraries.

```sh
tar -xzf audacity-mcp-macos-universal.tar.gz
./audacity-desktop-mcp --version
```

Use `./audacity-desktop-mcp project-licenses` to read the embedded notices.
Substitute your executable's path in the examples below.

To build from source on macOS 13 or later, follow the
[portable build instructions](docs/headless-projects.md#build-on-macos).
The release includes the corresponding Go, Audacity and Qt sources.
Development builds are available from successful `main` runs in
[GitHub Actions](https://github.com/asari194617/audacity-mcp/actions/workflows/ci.yml).

## Process WAV files without the GUI

This quick start works with `v0.4.1`, `v0.4.0`, `v0.3.0`, and `v0.2.0`. In a
writable directory, use a PCM16 `source.wav` at 44.1 or 48 kHz at least
one second long. Choose fresh paths for `voice.wav` and `low-band.wav`.

```sh
audacity-desktop-mcp effects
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

You can also save the JSON as `manifest.json` and run
`audacity-desktop-mcp batch manifest.json` with new output paths.

Each job trims the requested time range and applies its effects in order.
Supported inputs are RIFF/WAVE PCM 16-, 24-, and 32-bit or IEEE float 32-bit
with one to eight channels. Outputs are float 32-bit WAV at the source sample
rate and keep the source channel order. Effects include Butterworth low-pass
and high-pass, amplify, invert, linear fades, notch and peaking EQ, compressor,
limiter, reverb, and profile-based noise reduction. Consult `effects` and
[headless destructive effects](docs/destructive-effects.md) for typed parameters
and per-effect ranges.

[Generate tone, noise, and silence](docs/generation.md) as new WAV files by
using a `generator` object in place of the input path.

### Optional compressed audio formats

MP3, FLAC, Ogg Vorbis/Opus and AAC/M4A processing and project mix export
are available with an optional FFmpeg installation. Run
`audacity-desktop-mcp formats` or inspect `audio_codecs` in MCP capabilities
to discover supported codec combinations. See [audio formats](docs/audio-formats.md)
for installation, examples, defaults and format limitations.

### WAV inspection and output in v0.4.1

Check the format, [measure levels](docs/audio-analysis.md)
and [find pauses](docs/silence.md). Read [waveform envelopes and spectrogram data](docs/waveform-spectrogram.md) for visualization. These commands leave the file unchanged.
Apply [ordered range edits](docs/range-editing.md) to remove pauses, move or copy material, and insert silence in audio files or saved projects.

```sh
audacity-desktop-mcp probe source.wav
audacity-desktop-mcp analyze source.wav
audacity-desktop-mcp detect-silence --threshold-dbfs -40 --min-duration-seconds 0.5 source.wav
audacity-desktop-mcp waveform --bins 256 source.wav
audacity-desktop-mcp spectrogram --fft-size 1024 --hop-frames 512 source.wav
```

To hear a short section before rendering a full edit, add a
[`preview`](docs/preview.md) range to the WAV job. With
[`normalization`](docs/normalization.md), the gain depends on the entire
trimmed clip after effects. This example targets −16 LUFS with a −1 dBFS
sample peak ceiling and writes the first second. Omit `preview` and choose
a new output path to render the whole clip.

```sh
audacity-desktop-mcp batch - <<'JSON'
{
  "jobs": [{
    "input": "source.wav",
    "output": "preview.wav",
    "normalization": {"mode": "lufs", "target": -16, "peak_ceiling_dbfs": -1},
    "preview": {"start_seconds": 0, "end_seconds": 1}
  }]
}
JSON
```

Both `probe` and `batch` accept an odd-sized final `data` chunk without a pad
byte when its complete audio payload ends exactly at the RIFF boundary.

Classic mono and stereo inputs keep a classic WAV header. Multichannel or
WAVE_FORMAT_EXTENSIBLE inputs produce extensible float WAV. A source speaker
mask is preserved when it assigns each channel to a defined WAV speaker
position. Missing or invalid masks produce an unspecified layout. The renderer
writes new headers and audio data, dropping source ancillary RIFF chunks such
as cue points, broadcast metadata, and INFO tags. Use
[export settings](docs/export-settings.md) for an alternate sample rate,
channel mapping, WAV PCM encoding or caller-supplied metadata.

The default is up to four workers per batch. The server shares a
process-wide limit across requests, capped at 16 or the available Go CPU
parallelism, whichever is lower. Jobs return in input order with a status,
error code when applicable, and the outputs they published. Each output path
must be new and on a filesystem that supports hard links. Submit a stage that
uses an earlier batch's output as a separate request. See
[batch outcomes and retries](docs/batch-outcomes.md) and
[headless limits and timeouts](docs/headless-projects.md#headless-limits-and-timeouts).

Set `"dry_run": true` beside `jobs` in either a WAV or project batch to
[check a plan](docs/dry-run.md) without publishing files or reserving paths.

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

Third-party plugin hosting and interactive dialogs use the desktop workflow.

## Record audio input without the GUI

Use `record-devices` to discover macOS audio inputs and `record` to capture a
new WAV without launching Audacity. MCP clients can use `audacity_list_audio_inputs`,
`audacity_recording_status`, and the file-output-enabled `audacity_record_audio`
tool for explicit recording, monitoring, pause/resume, stop and cancellation.
See the [headless recording guide](docs/headless-recording.md).

## Open, edit, and export Audacity projects without the GUI

In `v0.4.1`, the `projects` command and its MCP tools use the bundled
[Audacity 4.0.2 project worker](docs/headless-projects.md). They accept both
`.aup3` and `.aup4` inputs. Audacity saves edited copies as `.aup4` and exports
a mixed PCM WAV file with supported built-in realtime effects. Each job can
rename audio tracks, set gain, pan or mute, and split clips. A read-only job
returns audio tracks, label counts, export eligibility and optional clip intervals
when the worker supports those details.

To inspect a saved project, replace `project.aup3` with its path.

```sh
audacity-desktop-mcp projects - <<'JSON'
{"jobs":[{"input":"project.aup3"}]}
JSON
```

Use [export settings](docs/export-settings.md) to choose a source timeline
range, sample rate, channels, encoding and metadata for a project mix.

For separate, synchronized WAVs, use [`stems`](docs/stems.md) with one new
output path per selected audio track. Use [`project-history`](docs/project-history.md)
for guarded undo and redo of saved-project edits across CLI and MCP requests.

The launcher unpacks the signed worker and its libraries into a private
temporary directory when first needed. It runs a worker process per project
job and removes the runtime directory when it exits.

## Headless playback

Use [headless transport](docs/headless-transport.md) to load a WAV or saved
project mix and play, pause, seek or loop a timeline interval through the
default macOS audio output. The CLI provides an interactive JSON-lines
session with `audacity-desktop-mcp transport`. MCP playback control uses
`--enable-file-output`.

## Codex and other MCP clients

For Homebrew `v0.4.1`, register the stable path as a local stdio server.
This example enables WAV and project output while keeping desktop dispatch
disabled. For a manual installation, substitute the executable's absolute path.

```sh
codex mcp add audacity-files -- "$(brew --prefix)/bin/audacity-desktop-mcp" serve --enable-file-output
```

The releases default to inspection only. In `v0.4.1`, use
`--enable-desktop-writes` to enable menu dispatch. The two flags can be
combined. These flags apply to MCP tools. Standalone CLI commands run
when invoked directly.

If you still use `v0.2.0`, its only write flag enables both WAV output and
desktop dispatch. This registration also works after upgrading.

```sh
codex mcp add audacity -- "$(brew --prefix)/bin/audacity-desktop-mcp" serve --enable-writes
```

If a registration points to a different installation, remove that registration
with `codex mcp remove <name>` and carry over any custom arguments or environment
variables when adding the new path.

Start a fresh Codex session and use `/mcp` to see the registration. The tool
list and scoped access example below apply to `v0.4.1`. Call
`audacity_capabilities` before selecting a workflow. Check `tools/list`
for batch schemas, WAV effect parameters, and project edit constraints. Use
absolute paths for file tools. The [MCP setup guide](docs/mcp-setup.md) includes
full configurations, worker environment setup, and requests for each workflow.

| Tool | What it does |
| --- | --- |
| `audacity_capabilities` | Reports workflow availability, formats, limits, Accessibility, worker compatibility, and the active filesystem scope |
| `audacity_list_effects` | Lists available headless effects |
| `audacity_list_plugins` | [Inspects VST3 and Audio Unit plug-in inventory](docs/plugins.md) |
| `audacity_audio_unit_info` | Discovers parameters and factory presets for a selected installed Audio Unit |
| `audacity_apply_audio_unit` | Applies a selected installed Audio Unit to a new WAV with file output enabled |
| `audacity_probe_wav` | Reads WAV header metadata from an absolute `path` |
| `audacity_analyze_audio` | Measures integrated loudness, RMS, sample peaks and clipping |
| `audacity_detect_silence` | Finds pauses by threshold and minimum duration |
| `audacity_waveform` | Reads a downsampled, per-channel waveform envelope |
| `audacity_spectrogram` | Reads a bounded page of per-channel time-frequency spectra |
| `audacity_process_batch` | Processes independent WAV jobs with file output enabled |
| `audacity_inspect_projects` | Inspects saved project snapshots and reports audio tracks, labels and available project details |
| `audacity_process_projects` | Edits and exports independent project snapshots with file output enabled |
| `audacity_export_stems` | [Exports aligned WAVs](docs/stems.md) for selected tracks with file output enabled |
| `audacity_transport_status` | Inspects the independent headless playback cursor, selection, and loop |
| `audacity_transport` | Controls headless WAV or saved-project playback with file output enabled |
| `audacity_status` | Reports desktop status, Accessibility and window observations |
| `audacity_list_menu` | Lists exact menu paths, enabled states and the current desktop observation |
| `audacity_invoke_menu` | Dispatches a menu command with desktop writes enabled |

For headless batches, clients can opt into
[MCP progress and cancellation](docs/architecture.md#mcp-batch-progress-and-cancellation).
For privacy controls and handling of returned paths and titles, see
[text and visibility](docs/architecture.md#text-and-visibility).

### Restrict headless MCP file access

Pass repeatable `--read-root` and `--output-root` options at launch. In this
file-output example, the recordings and exports directories must already exist.

```sh
codex mcp add audacity-scoped -- "$(brew --prefix)/bin/audacity-desktop-mcp" serve \
  --enable-file-output --read-root /audio/recordings --output-root /audio/exports
```

Either option enables restricted mode. A missing list denies that type of
access. Roots and job paths must be absolute and omit `..` components. Relative
symbolic links can resolve within their root. Absolute links and links that
escape a root are disallowed. A scoped project path must name the database
directly so the server can check for SQLite sidecars.

Output parents must exist, and publication requires hard links on that
filesystem. The capability report shows the active policy and configured
roots. Unconfigured MCP servers and standalone CLI commands use ordinary
host filesystem access. See [scoped project file handling](docs/headless-projects.md#file-handling-and-scope)
and the [local trust boundary](SECURITY.md#local-mcp-filesystem-scope).

## Audacity desktop compatibility

The desktop tools require a running Audacity 4 app and macOS Accessibility
permission for the host. Open **System Settings → Privacy & Security →
Accessibility** if access is missing. The CLI can request the prompt.

```sh
audacity-desktop-mcp status --request-access
audacity-desktop-mcp menu Edit Clip
audacity-desktop-mcp invoke --expect-window 'Sample Project' Edit Clip Split
```

For MCP dispatch in `v0.4.1`, keep Audacity in the foreground. Use the exact
path from `audacity_list_menu` and its `desktop.observation_id` from the
same MCP server.
The observation ties the command to a specific Audacity process and
Accessibility window. A detected focus change or dispatch attempt invalidates
it. Read the current menus again if the ID is missing or stale.

A `dispatched` outcome means macOS acknowledged the press. Read the status
or menus again to verify the edit or any dialog. A `rejected` outcome means
the command was refused. An `unknown` outcome means the press may have taken
effect. Check the UI and get a fresh observation before retrying. The optional
`after` snapshot can precede a delayed edit or dialog.

The CLI and MCP compatibility guard uses the window title. Titles can repeat,
and independent CLI invocations cannot share observation IDs. The CLI prints
the outcome as JSON and exits with status 1 for `rejected` or `unknown`. Follow
the [manual desktop smoke test](docs/manual-smoke-test.md#desktop) with a
disposable project.

## Development

```sh
gofmt -l cmd internal
go vet ./...
go test -race -covermode=atomic -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
scripts/build-macos.sh
```

This local build produces a universal development launcher. For a build with
the bundled headless project worker, follow the
[portable build instructions](docs/headless-projects.md#build-on-macos).

The protected `Quality` job runs lint, formatting, race-enabled tests, coverage,
the universal build, and the E2E suites on pull requests. Merging to `main`
requires at least 80% overall Go statement coverage. The run summary reports
coverage, and the workflow uploads the HTML report and raw profile.

| E2E suite | Checks through the built CLI and MCP stdio |
| --- | --- |
| CLI, MCP and WAV | CLI exit codes and malformed manifests, MCP initialization, capability discovery and separate write permissions, argument errors, filtered audio, partial batch failure, and no-clobber writes across processes. |
| Audacity project engine | `.aup3` and `.aup4` input, edits, WAV export, `.aup4` save and reopen, SQLite WAL snapshots, bad inputs and edits, scope checks, progress, and unsafe output paths. |
| Audacity desktop | App unavailable, Accessibility denial when applicable, invalid paths and disabled commands, stale window titles and consumed observation IDs, and track creation and Undo confirmed through the app's live history. |

The desktop step launches the pinned Audacity 4.0.2 GUI in the hosted macOS
runner's Terminal session. The CI app process runs without system audio devices
or Audio Unit discovery, so device startup and first-run plugin validation
cannot stall the menu tests. If Accessibility is
unavailable, CI verifies that both entry points reject GUI operations and
records the restricted coverage in the run summary. Run the workflow with
`require_desktop` enabled to require the GUI operations to succeed.

To run the desktop suite locally, use an English-language Audacity 4 on a
logged-in macOS desktop. Dismiss Audacity's first-run dialogs, quit the app,
and grant Accessibility to the Terminal hosting the test. Pass a saved
`.aup4` project with a clean undo history. The suite opens a temporary copy
and closes the Audacity process it starts.

```sh
python3 scripts/test-cli-mcp.py --cli dist/audacity-desktop-mcp
python3 scripts/test-desktop.py --cli dist/audacity-desktop-mcp \
  --app '/Applications/Audacity 4.app' --project /path/to/fixture.aup4
```

See [architecture](docs/architecture.md), [manual macOS smoke test](docs/manual-smoke-test.md),
and [runtime benchmark](docs/benchmark.md).

## License

The complete executable and its combined source are distributed under GPLv3.
See the [distribution notice](LICENSES/Distribution.txt),
[upstream license](LICENSES/Audacity.txt), and
[vendored filter provenance](internal/filters/UPSTREAM.md).
The original Go code is also available under [MIT](LICENSE). The native
project worker is available under GPLv3, as documented in its source.
