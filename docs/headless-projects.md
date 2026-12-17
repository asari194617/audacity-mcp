# Headless Audacity projects

The portable macOS executable includes the Audacity 4.0.2 worker and Qt 6.10.1.
Run `audacity-desktop-mcp projects manifest.json` or register the executable for
local MCP. Project jobs run in separate processes and share a private,
per-launcher copy of the native runtime. The launcher extracts it on the first
project request and removes it when the CLI command or MCP server exits.

```sh
codex mcp add audacity -- /absolute/path/audacity-desktop-mcp serve --enable-writes
```

## Build on macOS

Use Go, Git, CMake, Ninja, Python 3.9 or newer, and Xcode command line tools.
Install the official Qt 6.10.1 development distribution with Qt5Compat,
NetworkAuth, ShaderTools, WebSockets, Graphs and Quick3D. The Audacity build
resolves its remaining dependencies.

```sh
git clone --branch Audacity-4.0.2 --depth 1 https://github.com/audacity/audacity.git audacity-upstream
git -C audacity-upstream submodule update --init --recursive --depth 1
qt=/absolute/path/to/Qt/6.10.1/macos
scripts/build-project-worker.sh audacity-upstream audacity-build "$qt"
scripts/build-macos-portable.sh audacity-build/project-worker/audacity-project-worker \
  "$qt" dist/qt-source dist/audacity-desktop-mcp
```

This builds one executable for the host's architecture. GitHub Actions builds
and tests both architectures on native runners, then combines the tested
launchers into one universal binary. It also publishes the corresponding Go,
Audacity and Qt source archives. Use `project-licenses` to display the embedded
notices.

A plain `go build ./cmd/audacity-desktop-mcp` makes a development launcher.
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
    {"input": "/audio/second.aup4"}
  ]
}
```

Run `audacity-desktop-mcp projects manifest.json` or pass the same object to
`audacity_process_projects` with writes enabled. With both outputs omitted,
a job inspects the saved project. The read-only `audacity_inspect_projects`
tool accepts an `inputs` array and optional `workers` and `recover_autosave`.

Track indices are zero-based indices among audio tracks. Each edit can set a
name, absolute gain from -60 to 36 dB, pan from -1 to 1, or mute. A split
requires a point inside a clip. Operations execute in the listed order. The
Audacity PCM exporter produces a 16-bit WAV at the project rate. When no audio
tracks are included in the mix, the exporter writes silence through the end
of the project. The default is two processes per batch, with a shared
process-wide limit of eight or the available Go CPU parallelism, whichever is
smaller.

## File handling and scope

SQLite reads the source into a private snapshot, including committed WAL pages.
It may create ordinary SQLite sidecar files next to a source in WAL mode.
Audacity opens, edits, mixes and saves the snapshot. The source project database
bytes are preserved. The default opens the last saved project document. Set
`recover_autosave` on a job to use the autosave document when present.

Outputs must use new paths. SQLite projects are saved by Audacity as `.aup4`
and closed before publication. Workers stage each file on the destination
filesystem and publish using a no-overwrite hard link. If another process
claims one destination after another output has already been published, the
result reports the path that was published and the later error. Each job
reports its own result in manifest order.

WAV export renders Audacity's built-in Bass and Treble, Compressor, Limiter,
and Reverb using the project's saved track and master effect chains. Export
honors bypass, including bypassing master effects during silence-only exports.
Export fails if an active effect on an exported track or the master
cannot be loaded. Saving a new `.aup4` requires every effect to be available so
the copy retains its settings, including bypassed effects. Third-party plugins
such as VST3 and Audio Units and interactive dialogs use the desktop workflow.

[Audacity 4.0 compatibility notes](https://www.audacityteam.org/changelog/4.0.0/)
