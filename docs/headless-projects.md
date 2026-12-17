# Headless Audacity projects

Build the worker from Audacity 4.0.2 at commit
`7472497768314bcd4c641ef6dc91e366d92b2fcc`. The worker is a separate executable
because its Audacity and Qt libraries carry process-wide state. This also keeps
the WAV-only path independent of the project engine.

## Build on macOS

Use Git, CMake, Ninja, Xcode command line tools, and the official Qt 6.10.1
development distribution with Qt5Compat, NetworkAuth, ShaderTools, WebSockets,
Graphs and Quick3D. Audacity's build resolves its remaining dependencies.

```sh
git clone --branch Audacity-4.0.2 --depth 1 https://github.com/audacity/audacity.git audacity-upstream
git -C audacity-upstream submodule update --init --depth 1
scripts/build-project-worker.sh audacity-upstream audacity-build /absolute/path/to/Qt/6.10.1/macos
export AUDACITY_PROJECT_WORKER="$PWD/audacity-build/project-worker/audacity-project-worker"
go build -o dist/audacity-desktop-mcp ./cmd/audacity-desktop-mcp
```

Keep the build directory and Qt libraries in place. The Go launcher looks next
to its executable for `audacity-project-worker` when the environment variable
is unset. For Codex, attach the environment variable to its local MCP entry.

```sh
codex mcp add audacity \
  --env AUDACITY_PROJECT_WORKER="$AUDACITY_PROJECT_WORKER" \
  -- "$PWD/dist/audacity-desktop-mcp" serve --enable-writes
```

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
Audacity PCM exporter produces a 16-bit WAV at the project rate. The default
is two processes per batch, with a shared process-wide limit of eight or the
available Go CPU parallelism, whichever is smaller.

## File handling and scope

With unrestricted access, SQLite reads the source into a private snapshot,
including committed WAL pages. It may create ordinary SQLite sidecar files
next to a source in WAL mode. Audacity opens, edits, mixes and saves the
snapshot. The source project database bytes are preserved. The default opens
the last saved project document. Set `recover_autosave` on a job to use the
autosave document when present.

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

Outputs must use new paths. SQLite projects are saved by Audacity as `.aup4`
and closed before publication. The launcher stages each file on the destination
filesystem and publishes using a no-overwrite hard link. With scope enabled,
a new project destination also requires the absence of any existing SQLite
sidecar entries for that filename. If another process
claims one destination after another output has already been published, the
result reports the path that was published and the later error. Each job
reports its own result in manifest order.

WAV export renders Audacity's built-in Bass and Treble, Compressor, Limiter,
and Reverb using the project's saved track and master effect chains. Export
honors bypass and fails if an active effect on an exported track or the master
cannot be loaded. Saving a new `.aup4` requires every effect to be available so
the copy retains its settings, including bypassed effects. Third-party plugins
such as VST3 and Audio Units require the desktop workflow.

The worker uses Audacity 4's supported audio and project format. The worktree
build is a development distribution of the worker.
Redistribution of Audacity and Qt libraries uses their respective licenses.

[Audacity 4.0 compatibility notes](https://www.audacityteam.org/changelog/4.0.0/)
