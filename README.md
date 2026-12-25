# Audacity Tools

English · [日本語](README.ja.md)

A macOS CLI and local MCP server for headless audio processing. Process WAV
files or use the bundled worker to inspect, edit and export saved Audacity
projects. Both workflows run independent jobs in parallel without the
Audacity app or macOS Accessibility permission.

The `audacity-cli` command runs CLI operations and `audacity-mcp` serves
MCP over stdio. Both use the same audio and project engines, including the
Butterworth DSP used by Audacity Classic Filters.

This project is independent of Audacity, Muse Group, and OpenAI.

## Contents

- [Install](#install)
- [Batch-export two Audacity projects to WAV](#batch-export-two-audacity-projects-to-wav)
- [Installation details](#installation-details)
- [Process WAV files](#process-wav-files-without-the-gui)
- [Record audio](#record-audio-input-without-the-gui)
- [Open, edit, and export Audacity projects](#open-edit-and-export-audacity-projects-without-the-gui)
- [Headless playback](#headless-playback)
- [Codex and other MCP clients](#codex-and-other-mcp-clients)
- [Development](#development)
- [License](#license)

## Install

### Homebrew on macOS

The cask installs the [`v0.6.0` prerelease](https://github.com/asari194617/audacity-tools/releases/tag/v0.6.0)
with both commands and the bundled Audacity project worker on Apple Silicon and Intel.

```sh
brew tap asari194617/audacity-tools https://github.com/asari194617/audacity-tools.git
```

If Homebrew 7 requires approval, review the [cask](Casks/audacity-tools.rb)
before trusting it. Older Homebrew versions can skip this step.

```sh
brew trust --cask asari194617/audacity-tools/audacity-tools
brew install --cask asari194617/audacity-tools/audacity-tools
audacity-cli --version
audacity-mcp --version
```

To upgrade an existing installation, download a release archive, or build
from source, see [installation details](#installation-details).

## Batch-export two Audacity projects to WAV

After [installing `audacity-cli`](#install) on macOS, paste this block into
your terminal. It downloads a short synthetic Audacity project, makes a
second copy, and exports both `.aup3` files to WAV in parallel without
launching Audacity.

```sh
(
  set -e
  demo_dir=$(mktemp -d "${TMPDIR:-/tmp}/audacity-tools-demo.XXXXXX")
  cd "$demo_dir"

  curl -fsSL -o episode-01.aup3 \
    https://raw.githubusercontent.com/asari194617/audacity-tools/v0.5.0/testdata/projects/tone.aup3
  cp episode-01.aup3 episode-02.aup3

  cat > manifest.json <<'JSON'
{
  "workers": 2,
  "jobs": [
    {"input": "episode-01.aup3", "output_wav": "episode-01.wav"},
    {"input": "episode-02.aup3", "output_wav": "episode-02.wav"}
  ]
}
JSON
  audacity-cli projects manifest.json

  printf '\nWAV files written to %s\n' "$PWD"
)
```

The printed directory contains `episode-01.wav` and `episode-02.wav` alongside
the two sample projects and the manifest. Each run uses a fresh temporary directory.

## Installation details

### Upgrade from an existing installation

The source repository and cask token were renamed in `v0.4.2`. Homebrew
follows the GitHub repository redirect and may retain the old tap name
because the tap uses a custom repository URL. Check the name with
`brew tap` after updating.

If the existing tap is still `asari194617/audacity-mcp`, migrate the cask
and upgrade using that tap. Homebrew 7 requires renewed cask trust after a
repository redirect.

```sh
brew update
brew trust --cask asari194617/audacity-mcp/audacity-tools
brew migrate --cask asari194617/audacity-mcp/audacity-mcp
brew upgrade --cask asari194617/audacity-mcp/audacity-tools
```

To switch the installation to the canonical tap name, reinstall the same
release from the new tap and remove the old tap.

```sh
brew tap asari194617/audacity-tools https://github.com/asari194617/audacity-tools.git
brew trust --cask asari194617/audacity-tools/audacity-tools
brew reinstall --cask asari194617/audacity-tools/audacity-tools
brew untap asari194617/audacity-mcp
```

If the canonical tap is already installed, use it directly for future updates.

```sh
brew update
brew upgrade --cask asari194617/audacity-tools/audacity-tools
audacity-cli -v
audacity-mcp -v
```

The previous `audacity-desktop-mcp` executable is removed by the upgrade.
Update your [MCP configuration](docs/mcp-setup.md#codex-configuration) to
use the new executable path and remove the `serve` argument. Starting with
`v0.5.0`, the desktop `status`, `menu` and `invoke` commands and their MCP
counterparts have been removed. Remove `--enable-desktop-writes` from any
existing registration. Restart your MCP client to connect to the updated
server.

### Check which build you use

Use `audacity-cli -v` or `audacity-cli --version` to identify the CLI
build, and `audacity-mcp --version` to identify the server build.
Both print a single line. Add `--json` for the machine-readable build
metadata. Neither command starts a worker or MCP session.

| Build | CLI and MCP entry points | Version flags |
| --- | --- | --- |
| `v0.6.0`, `v0.5.0`, and `v0.4.2` | `audacity-cli COMMAND`, `audacity-mcp [OPTIONS]` | `-v`, `--version`, `--version --json` |
| [`v0.4.1`](https://github.com/asari194617/audacity-tools/releases/tag/v0.4.1), `v0.4.0` and `v0.3.0` | `audacity-desktop-mcp COMMAND`, `audacity-desktop-mcp serve [OPTIONS]` | `--version` (JSON) |
| [`v0.2.0`](https://github.com/asari194617/audacity-tools/releases/tag/v0.2.0) | `audacity-desktop-mcp COMMAND`, `audacity-desktop-mcp serve [OPTIONS]` | No version flag |

The version JSON includes `version` (a release tag, Go development
pseudo-version or `devel`), `revision` (source commit or `unknown`), and
`project_runtime_bundled`. A portable build includes the project runtime.
A development launcher needs a separate worker for saved-project operations
and has no embedded notices. The bundle flag stays the same if you override
the worker.

### Download or build from source

Download `audacity-tools-macos-universal.tar.gz` from the
[`v0.6.0` release](https://github.com/asari194617/audacity-tools/releases/tag/v0.6.0).
[Verify the download](docs/release-provenance.md#verify-a-download) before
extracting it. The archive contains license notices and the same ad-hoc
signed universal executable as the cask, including the
[Audacity project worker](docs/headless-projects.md), Qt and native libraries.

```sh
tar -xzf audacity-tools-macos-universal.tar.gz
./audacity-cli --version
./audacity-mcp --version
```

Use `./audacity-cli project-licenses` to read the embedded notices.
Substitute your executable's path in the examples below.

To build from source on macOS 13 or later, follow the
[portable build instructions](docs/headless-projects.md#build-on-macos).
The release includes the corresponding Go, Audacity and Qt sources.
Development builds are available from successful `main` runs in
[GitHub Actions](https://github.com/asari194617/audacity-tools/actions/workflows/ci.yml).

## Process WAV files without the GUI

The two-file WAV example below works with `v0.2.0` through `v0.6.0`.
On `v0.4.1` and earlier, use `audacity-desktop-mcp` in place of
`audacity-cli` for the `effects` and `batch` commands. The other workflows
in this README describe the current release unless otherwise stated.
In a writable directory, use a PCM16 `source.wav` at 44.1 or 48 kHz at least
one second long. Choose fresh paths for `voice.wav` and `low-band.wav`.

```sh
audacity-cli effects
audacity-cli batch - <<'JSON'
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
`audacity-cli batch manifest.json` with new output paths.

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

MP3, FLAC, Ogg Vorbis/Opus and AAC/M4A inspection, processing and project
mix export are available with an optional FFmpeg installation. Run
`audacity-cli formats` or inspect `audio_codecs` in MCP capabilities
to discover supported codec combinations. See [audio formats](docs/audio-formats.md)
for installation, examples, defaults and format limitations.

### WAV inspection and output

Use `probe` to check a WAV header. [Measure levels](docs/audio-analysis.md),
[find pauses](docs/silence.md), and read
[waveform envelopes and spectrograms](docs/waveform-spectrogram.md) on WAV or
[supported compressed audio](docs/audio-formats.md#inspect-audio-files).
Use a WAV to [measure amplitude and recording quality at specified frequencies](docs/frequency-measurement.md).
Apply [ordered range edits](docs/range-editing.md) to remove pauses, move or copy material, and insert silence in audio files or saved projects.

```sh
audacity-cli probe source.wav
audacity-cli analyze source.wav
audacity-cli measure-frequency --frequency-hz 1004 --channel 0 --frame-count 4096 source.wav
audacity-cli detect-silence --threshold-dbfs -40 --min-duration-seconds 0.5 source.wav
audacity-cli waveform --bins 256 source.wav
audacity-cli spectrogram --fft-size 1024 --hop-frames 512 source.wav
```

To hear a short section before rendering a full edit, add a
[`preview`](docs/preview.md) range to the WAV job. With
[`normalization`](docs/normalization.md), the gain depends on the entire
trimmed clip after effects. This example targets −16 LUFS with a −1 dBFS
sample peak ceiling and writes the first second. Omit `preview` and choose
a new output path to render the whole clip.

```sh
audacity-cli batch - <<'JSON'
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

The bundled project worker supports built-in realtime effects.
Standalone [Audio Unit processing](docs/plugins.md) supports compatible
installed Audio Units.

## Record audio input without the GUI

Use `record-devices` to discover macOS audio inputs and `record` to capture a
new WAV without launching Audacity. MCP clients can use `audacity_list_audio_inputs`,
`audacity_recording_status`, and the file-output-enabled `audacity_record_audio`
tool for explicit recording, monitoring, pause/resume, stop and cancellation.
See the [headless recording guide](docs/headless-recording.md).

Use `measurement-ledger` to [track stepped-frequency experiments](docs/measurement-ledger.md)
across sessions, preserve WAVs and instrument readings from each attempt,
and export a CSV summary.

## Open, edit, and export Audacity projects without the GUI

The `projects` command and its MCP tools use the bundled
[Audacity 4.0.2 project worker](docs/headless-projects.md). They accept both
`.aup3` and `.aup4` inputs. Audacity saves edited copies as `.aup4` and exports
a mixed PCM WAV file with supported built-in realtime effects. Each job can
rename audio tracks, set gain, pan or mute, and split clips. A read-only job
returns audio tracks, label counts, export eligibility and optional clip intervals
when the worker supports those details.

To inspect a saved project, replace `project.aup3` with its path.

```sh
audacity-cli projects - <<'JSON'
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
macOS default output or an output selected by CoreAudio UID. Discover outputs
with `audacity-cli playback-devices` and control playback with `audacity-cli
transport`. Use [duplex sequences](docs/headless-duplex.md) to play supplied
stimulus WAVs and capture a response after each settling interval. MCP playback
and duplex control use `--enable-file-output`.

## Codex and other MCP clients

Register the stable path as a local stdio server. This example enables WAV
and project output, playback, and recording. For a manual installation,
substitute the executable's absolute path.

```sh
codex mcp add audacity-files -- "$(brew --prefix)/bin/audacity-mcp" --enable-file-output
```

The server defaults to inspection only. Enable file output with
`--enable-file-output`. The older `--enable-writes` flag is a compatibility
alias for file output. Standalone CLI commands run when invoked directly.
When upgrading a configuration that included `--enable-desktop-writes`,
remove that flag.

When upgrading from `v0.4.1` or earlier, replace the old executable path and
remove the `serve` argument. Remove the old registration
with `codex mcp remove <name>` and carry over any custom arguments or environment
variables when adding the new path.

Start a fresh Codex session and use `/mcp` to see the registration. The tool
list below describes the current source. Call
`audacity_capabilities` before selecting a workflow. Check `tools/list`
for batch schemas, WAV effect parameters, and project edit constraints. If the
client hides nested job fields, call `audacity_describe_batch` to retrieve
[batch schemas and examples directly](docs/mcp-setup.md#discover-batch-arguments).
This tool is available starting with `v0.5.0`.
Use absolute paths for file tools. The [MCP setup guide](docs/mcp-setup.md) includes
full configurations, worker environment setup, and requests for each workflow.

| Tool | What it does |
| --- | --- |
| `audacity_capabilities` | Reports workflow availability, formats, limits, worker compatibility, and the active filesystem scope |
| `audacity_describe_batch` | [Discovers batch argument schemas and examples](docs/mcp-setup.md#discover-batch-arguments) |
| `audacity_list_effects` | Lists available headless WAV effects |
| `audacity_list_plugins` | [Inspects VST3 and Audio Unit plug-in inventory](docs/plugins.md) |
| `audacity_audio_unit_info` | Discovers parameters and factory presets for a selected installed Audio Unit |
| `audacity_apply_audio_unit` | Applies a selected installed Audio Unit to a new WAV with file output enabled |
| `audacity_probe_wav` | Reads WAV header metadata from an absolute `path` |
| `audacity_analyze_audio` | Measures integrated loudness, RMS, sample peaks and clipping |
| `audacity_measure_frequency` | Measures exact-frequency amplitude and compares recording quality across WAV windows |
| `audacity_detect_silence` | Finds pauses by threshold and minimum duration |
| `audacity_waveform` | Reads a downsampled, per-channel waveform envelope |
| `audacity_spectrogram` | Reads a bounded page of per-channel time-frequency spectra |
| `audacity_process_batch` | Processes independent WAV jobs with file output enabled |
| `audacity_inspect_projects` | Inspects saved project snapshots and reports audio tracks, labels and available project details |
| `audacity_list_project_realtime_effects` | [Discovers native project effect factories and editable parameters](docs/realtime-effects.md#discover-native-effects) |
| `audacity_process_projects` | Edits and exports independent project snapshots with file output enabled |
| `audacity_export_stems` | [Exports aligned WAVs](docs/stems.md) for selected tracks with file output enabled |
| `audacity_project_history` | Manages saved-project edit history with file output enabled |
| `audacity_transport_status` | Inspects the independent headless playback cursor, selection, and loop |
| `audacity_transport` | Controls headless WAV or saved-project playback with file output enabled |
| `audacity_list_audio_outputs` | Lists available audio output devices |
| `audacity_list_audio_inputs` | Lists available audio input devices |
| `audacity_run_duplex` | [Plays stimuli and records per-step responses](docs/headless-duplex.md) with file output enabled |
| `audacity_recording_status` | Inspects the current recording or monitoring state |
| `audacity_record_audio` | Controls headless recording and monitoring with file output enabled |

For headless batches, clients can opt into
[MCP progress and cancellation](docs/architecture.md#mcp-batch-progress-and-cancellation).
For privacy controls and handling of returned paths and names, see
[text and visibility](docs/architecture.md#text-and-visibility).

### Restrict headless MCP file access

Pass repeatable `--read-root` and `--output-root` options at launch. In this
file-output example, the recordings and exports directories must already exist.

```sh
codex mcp add audacity-scoped -- "$(brew --prefix)/bin/audacity-mcp" \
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
| CLI, MCP and WAV | CLI exit codes and malformed manifests, MCP initialization, capability discovery and file-output permission, argument errors, filtered audio, partial batch failure, and no-clobber writes across processes. |
| Audacity project engine | `.aup3` and `.aup4` input, edits, WAV export, `.aup4` save and reopen, SQLite WAL snapshots, bad inputs and edits, scope checks, progress, and unsafe output paths. |

```sh
go run ./devtools/test-cli-mcp --cli dist/audacity-cli
go run ./devtools/test-mcp-workflows --cli dist/audacity-cli \
  --project testdata/projects/tone.aup3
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
