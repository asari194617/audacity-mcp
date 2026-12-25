# Headless Audacity projects

Homebrew and the portable release include the pinned Audacity
console worker and Qt runtime. The worker opens, edits and exports saved
projects without the Audacity desktop app or macOS Accessibility permission.

Run `audacity-cli projects manifest.json` or register the executable
for local MCP. Project jobs run in separate processes and share a private,
per-launcher copy of the native runtime. The launcher extracts it on the first
project request or capability probe and removes it when the CLI command or MCP
server exits. For Homebrew, use the stable executable path shown below.
For a manual installation, substitute the absolute path to your executable.

```sh
codex mcp add audacity-files -- "$(brew --prefix)/bin/audacity-mcp" --enable-file-output
```

For saved-project undo, redo and guarded history snapshots, see
[headless project history](project-history.md).

## Build on macOS

Install Git, Go, CMake, Ninja and the Xcode command line tools. The worker
build uses Qt Core from the official Qt 6.10.1 macOS Qt Base SDK. The
Audacity engine downloads its additional dependencies during configuration.

CI provisions CMake and Ninja with `scripts/install-macos-build-tools.sh` and
downloads and verifies Qt Base with `scripts/install-qt-macos.sh 6.10.1 QT_PREFIX`.
Use a fresh build directory when switching from an earlier worker CMake configuration.

### Rebuild from the release archives

Download the contents of `audacity-tools-macos-universal` and
`audacity-tools-native-source` from the same CI run or release into an empty
directory. [Authenticate both checksum lists](release-provenance.md#verify-a-download)
before using the archives. Run these commands from that directory.

```sh
shasum -a 256 -c SHA256SUMS
shasum -a 256 -c NATIVE-SHA256SUMS
tar -xzf audacity-tools-source.tar.gz
mkdir audacity-upstream
tar -xzf audacity-4.0.2-source.tar.gz -C audacity-upstream
cd audacity-tools-source
qt=/absolute/path/to/Qt/6.10.1/macos
scripts/build-project-worker.sh ../audacity-upstream ../audacity-build "$qt"
../audacity-build/project-worker/audacity-project-worker --protocol-version
```

The worker should print `1`. The build checks the extracted file names,
executable bits and contents against a SHA-256 digest pinned in
`scripts/native-dependencies.json` for the Audacity revision in `README.txt` and its
recursive submodules. Keep the extraction separate from the build directory. If the
check fails, verify the downloads and extract into a new empty directory.

To rebuild the portable launcher too, stay in `audacity-tools-source` and pass
the directory containing the two Qt source archives. Those archives supply
license texts for packaging. The worker still needs the installed Qt SDK.

```sh
scripts/build-macos-portable.sh ../audacity-build/project-worker/audacity-project-worker \
  "$qt" .. dist/audacity-cli
```

### Build from a Git checkout

From an Audacity Tools checkout, clone the pinned Audacity release and its
submodules. The build checks the checkout's own Git revision.

```sh
git clone --branch Audacity-4.0.2 --depth 1 https://github.com/audacity/audacity.git audacity-upstream
git -C audacity-upstream submodule update --init --recursive --depth 1
qt=/absolute/path/to/Qt/6.10.1/macos
scripts/build-project-worker.sh audacity-upstream audacity-build "$qt"
scripts/build-macos-portable.sh audacity-build/project-worker/audacity-project-worker \
  "$qt" dist/qt-source dist/audacity-cli
```

This builds one executable for the host's architecture. GitHub Actions builds
and tests both architectures on native runners, then combines the tested
launchers into one universal binary. It also publishes the corresponding Go,
Audacity and Qt source archives. Use `project-licenses` to display the embedded
notices.

A plain build makes a development launcher. The two command names use
the same executable.

```sh
mkdir -p dist
scripts/build-launcher.sh -o dist/audacity-cli
ln -sfn audacity-cli dist/audacity-mcp
```
Set `AUDACITY_PROJECT_WORKER` to the worker path to use a separately built
worker and its libraries with either launcher. The plain build also looks
for `audacity-project-worker` beside the launcher when the variable is unset.
Keep the build directory and Qt libraries in place when using this override.

## Manifest

```json
{
  "workers": 2,
  "jobs": [
    {
      "input": "/audio/legacy.aup3",
      "output_project": "/audio/edited.aup4",
      "output_wav": "/audio/edited.wav",
      "edits": [
        {"track": 0, "name": "Dialogue", "gain_db": -4, "pan": -0.1},
        {"track": 0, "split_at_seconds": 2.5}
      ]
    },
    {"input": "/audio/second.aup4", "include_clip_intervals": true}
  ]
}
```

Run `audacity-cli projects manifest.json` or pass the same object to
`audacity_process_projects` with file output enabled. A job with all outputs
omitted inspects the saved project. The read-only `audacity_inspect_projects`
tool accepts an `inputs` array and optional `workers`, `recover_autosave` and
`include_clip_intervals`. Set `include_clip_intervals` per manifest job or for
all inputs to the inspection tool.

### Create a new project and import audio

An updated worker advertises `create_import` in `audacity_capabilities` under
`projects.worker.features`. The `projects.create` capability reports whether
creation and file output are available. Use this feature with the `projects`
command or `audacity_process_projects` (file output must be enabled for MCP).

```json
{
  "jobs": [
    {
      "create_sample_rate": 48000,
      "output_project": "/audio/new.aup4",
      "output_wav": "/audio/new.wav",
      "imports": [
        {"input": "/audio/dialogue.wav", "name": "Dialogue"},
        {"input": "/audio/music.wav", "start_seconds": 0.5, "name": "Music"},
        {"input": "/audio/dialogue-2.wav", "track": 0, "start_seconds": 6}
      ],
      "edits": [{"track": 1, "gain_db": -6}],
      "include_clip_intervals": true
    }
  ]
}
```

Set `create_sample_rate` to an integer from 1000 to 768000 Hz to create a
project. Omit `input` and `recover_autosave`. A new `.aup4` can contain no
tracks. An empty project has `no_audio` export eligibility until audio is added.
Alternatively, specify `input` instead of `create_sample_rate` to import clips
into a saved project's snapshot. Creation jobs require a new project, audio
or label text output. Audio imports require a project or audio output, even
during dry runs.

Up to 128 `imports` run in array order before all `edits`. An import without
`track` appends a mono or stereo track at the source sample rate. To insert a
clip into an existing track, use its zero-based audio track index after previous
imports. The track and source must have matching channel counts. Imported audio
is resampled to the selected track's rate when necessary. `start_seconds`
defaults to zero and is rounded to the nearest sample at the destination track
rate. Playable audio must not overlap existing clips, and later clips are not
moved. `name` changes the imported clip name and, for a new track, its track
name. By default, the audio file's basename without its extension is used.
Project WAV export continues to use the project sample rate.

Imports accept readable mono or stereo WAV audio with finite samples. MP3,
FLAC, Ogg Vorbis/Opus, AAC and M4A sources can also be imported when the
optional FFmpeg decoder for their format is available. The coordinator
decodes those sources into private float32 WAV files before native import. It
reads each input through the configured read roots if filesystem scope is
restricted. All audio sources are copied to private staging files before the
worker opens them. Source project and audio files are preserved. The launcher
also rejects batch dependencies between import source paths and output paths.

Set `dry_run: true` on the batch to validate import positions, track indices,
edit eligibility and output destinations on a disposable project. For a failed
import, the result includes its zero-based `import_index`. `invalid_import_audio`
identifies an unreadable or unsupported WAV, `invalid_import_track` a missing
track or incompatible channel count, and `import_overlap` an occupied
position. Missing or forbidden source paths report the usual input errors.
A job with a rejected import publishes no project or audio output. Fix the source
or the position and retry the job with a new destination if necessary.

### Edit saved projects

Edits use zero-based audio track indices in the current track order,
excluding label tracks. Apply a name, absolute gain from −60 to 36 dB, pan
from −1 to 1, mute, solo, or a split. Choose a nonnegative point
strictly between a clip's start and end for splitting. Audacity snaps the split
to a sample and applies edits in manifest order. The optional `clip_intervals`
array reports trimmed playable boundaries in project timeline seconds. The
start is inclusive and the end is exclusive for playback. The worker returns
the earliest clips in each track, in track order, up to 256 intervals per
project. The full count is always available as `clip_count`. A track with
omitted clips has `clip_intervals_truncated: true`, even with an empty array.

To change the track list, use ordered edits like these.

```json
{
  "jobs": [
    {
      "input": "/audio/session.aup4",
      "output_project": "/audio/arranged.aup4",
      "edits": [
        {"track": 0, "duplicate": true},
        {"track": 1, "move_to": 0},
        {"track": 0, "name": "Alternate take", "solo": true},
        {"track": 1, "delete": true},
        {"create_channels": 2, "name": "New stereo track"}
      ]
    }
  ]
}
```

- `create_channels` appends a new empty track at the project rate with one
  or two channels. Omit `track`. Optional `name`, `gain_db`, `pan`, `mute`
  and `solo` set initial properties. Audacity chooses a unique default name
  if `name` is omitted.
- `delete: true` removes the specified track and its clips from the new
  project. `duplicate: true` inserts an independent copy just after the
  selected track, retaining its name, clips, properties and supported
  effects. Copied clip groups entirely contained in the duplicated track
  receive new group IDs; copied clips from groups spanning other tracks
  are ungrouped.
- `move_to` places a track at the given final audio-track index, from zero
  through the last existing audio track. Reordering preserves label-track
  positions within the full track list. Use separate edits for deletion,
  duplication and ordering.

Indices reflect preceding edits within the same job. After a deletion,
following audio track indices decrease by one. After duplication, following
indices increase by one. Names need not be unique and indices can change
between saves, so inspect the source again before planning subsequent jobs.

Inspection includes `solo` and `mute` as independent boolean states. If
any audio tracks are soloed, mix export uses those tracks, even if they are
also muted. Otherwise muted tracks are excluded. [Stem exports](stems.md)
clear solos and mute all tracks except the requested stem on each private copy.
Older v1 workers may omit `solo`. Use the `track_edits` token in
`audacity_capabilities.projects.worker.features` to discover support. The
coordinator requires acknowledgement of these edits before publishing any
output; a worker without support returns `worker_unavailable` or marks
the edits skipped during a dry run.

Use `include_envelopes` and `envelope_edit` to [inspect and edit clip gain
automation](project-envelopes.md) on a saved project.

For a missing audio track, invalid destination index or invalid split point,
the job reports `track_not_found`, `invalid_track_position` or
`invalid_split_point` and a zero-based `edit_index`.
See [how to correct a project edit](batch-outcomes.md#correct-a-project-edit)
for retry steps and older worker behavior.

The Audacity PCM exporter produces 16-bit WAV at the project rate. When no
audio tracks enter the mix and the project has a positive duration, it writes
silence through the end of the project. The default is two processes per
batch. The shared project limit is eight or the available Go CPU parallelism,
whichever is smaller.

## Headless limits and timeouts

CLI manifests and MCP headless tool arguments are limited to 1 MiB. The MCP
stdio transport also limits each incoming JSON-RPC message to 1 MiB plus
64 KiB for its envelope. Split larger manifests into smaller requests.

Project worker protocol probes share the same worker slots as project jobs.
When starting a batch, the version probe has five seconds to acquire a slot
and get a version response. If all slots stay busy, the new batch returns a
timeout before it starts any jobs. Retry once a slot is available. The
[capability report's worker probes](mcp-setup.md#choose-a-workflow) have
shorter deadlines. The worker request is limited to
1 MiB, and retained diagnostics are capped at 8 KiB per captured stream.

Each active WAV or project job has a 30-minute deadline starting when its
processing slot is acquired. The deadline covers WAV scanning and rendering
or project snapshot, editing, saving and export. The service stops a timed-out
project worker, then cleans up its staged files before releasing its slot.
WAV cancellation is checked between chunks and rendering blocks, and cleanup
runs after any in-progress file operation returns. Both engines check for
cancellation before publishing. A project job reports any file it published
before a later output failed or was cancelled.

For longer jobs, set `AUDACITY_HEADLESS_JOB_TIMEOUT` in the environment of
the CLI or MCP server before starting it. For example,
`AUDACITY_HEADLESS_JOB_TIMEOUT=2h` allows two hours per active job. Positive
Go durations up to `24h` are accepted. Clients can set a shorter deadline
or cancel the request.

Each project job's worker response is limited to the smaller of 256 KiB
and its equal share of 4 MiB across the batch. An oversized description
appears as a job error, and that job publishes no outputs. Retrying in a
smaller batch can give the project a larger share, up to 256 KiB. A description
that exceeds the single-job limit requires a less complex project.

## Clip editing

Use [headless clip editing](clip-edits.md) to inspect detailed clip intervals
and move, trim, duplicate, join, delete, group, or ungroup clips in saved projects.
See [clip pitch, tempo and speed](clip-pitch.md) for playback-rate and pitch edits.

## File handling and scope

With unrestricted access, inspection and dry-run validation copy a clean,
closed source into private temporary storage before opening it through
SQLite. The launcher checks for SQLite sidecars and source file changes
while copying. This keeps closed projects and history snapshots free of
inspection-created sidecars. Allow space for the private input copy and
the worker's snapshot.

For sources with existing sidecars and regular output-producing jobs,
SQLite reads the source into a private snapshot, including committed WAL
pages. It may create ordinary SQLite sidecar files next to a source in WAL
mode. Audacity opens, edits, mixes and saves the snapshot. The source project
database bytes are preserved. The default opens the last saved project
document. Set `recover_autosave` on a job to use the autosave document when
present.

With [MCP filesystem scope](../README.md#restrict-headless-mcp-file-access),
use projects that are closed and checkpointed. A source with a `-wal`, `-shm`
or `-journal` entry is rejected, including when the entry is a symlink. The
launcher copies the database to a private directory under the server's
system temporary directory, usually configured via `TMPDIR`. The worker
uses this directory for its copy, configuration, request, response, SQLite
sidecars and intermediate files. It receives no paths to the original input
or to the final destinations. The launcher removes its temporary files after
each job. Scoped jobs need enough temporary space for the private input copy,
the worker's snapshot and any WAV export, plus staging space on each
destination filesystem.

Outputs must use new paths. For both CLI and MCP saves, the launcher checks
the destination and its SQLite sidecars (`-wal`, `-shm`, `-journal`) before
starting the job's worker and again just before publication. Any existing
entry, including a dangling symlink, causes `output_exists`. Choose a fresh
project name so SQLite cannot replay another project's journal.

Audacity closes the saved `.aup4` before publication. The launcher stages each
file on the destination filesystem and publishes using a no-overwrite hard
link. The link protects the destination itself. The sidecar checks do not
reserve those names, so avoid concurrent writes to them. If publication stops
after one output was linked, the result reports the published artifact and
the later error. See [batch outcomes and retries](batch-outcomes.md).

WAV export renders Audacity's built-in Bass and Treble, Compressor, Limiter,
and Reverb using the project's saved track and master effect chains. Export
honors bypass. When all tracks are muted, WAV export and its eligibility
check skip the master chain. Otherwise, export fails if an active effect
on an exported track or the master cannot be loaded. Saving a new `.aup4`
requires every effect to be available so the copy retains its settings,
including bypassed effects. Third-party saved chains such as VST3 and Audio
Units are unsupported by the project worker. [Plug-in discovery and standalone
Audio Unit rendering](plugins.md) are available for independent audio-file
workflows.

The `eligibility` result has a `supported` boolean for `save_project` and
`export_wav`. When blocked, `reason` gives the first code and `message` supplies
a description. Possible reasons are `unavailable_master_realtime_effect`,
`unavailable_track_realtime_effect`, and `no_audio` (WAV export only). Eligibility
describes the inspected project or the project after edits and precedes checks on
user-supplied output paths. Older protocol-1 workers can omit eligibility and
clip interval fields. See the [worker protocol](project-worker-protocol.md).

An export request for a project with no audio after edits fails with
`no_audio` and publishes no files. Use a save-only job to keep the edited
project empty.

The worker uses Audacity 4's supported audio and project format. The portable build includes the worker and its shared libraries.
Redistribution of Audacity and Qt libraries uses their respective licenses.

## Local worker diagnostics

To troubleshoot a project failure, supply an existing private directory to the
CLI or MCP server in `AUDACITY_PROJECT_DEBUG_DIR`. This command runs a manifest
with local diagnostics enabled.

```sh
debug_dir="$(mktemp -d)"
AUDACITY_PROJECT_DEBUG_DIR="$debug_dir" ./audacity-cli projects manifest.json
```

Each failed worker run or protocol check can write one
`audacity-project-worker-*.log` file with mode `0600`. Logging is best effort
and requires a writable directory. The log keeps the first 8 KiB of each
native output stream and marks truncated streams. Logs may contain local
paths, project contents or terminal control sequences. Keep them local and
delete them when finished troubleshooting.

[Audacity 4.0 compatibility notes](https://www.audacityteam.org/changelog/4.0.0/)

## Realtime effect chain editing

See [Headless realtime effect chains](realtime-effects.md) for inspecting and
editing native track and master effect settings, ordering and bypass state.

## Label tracks

See [Project labels](labels.md) for label-track inspection, point and range
label editing, and Audacity-compatible label text import and export.
