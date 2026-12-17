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

## Headless limits and timeouts

CLI manifests and MCP headless tool arguments are limited to 1 MiB. The MCP
stdio transport also limits each incoming JSON-RPC message to 1 MiB plus
64 KiB for its envelope. Split larger manifests into smaller requests.

Project worker protocol probes share the same worker slots as project jobs.
A probe has five seconds to acquire a slot and get a version response. If
all slots stay busy, the new batch returns a timeout before it starts any
jobs. Retry once a slot is available. The worker request is limited to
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
honors bypass and fails if an active effect on an exported track or the master
cannot be loaded. Saving a new `.aup4` requires every effect to be available so
the copy retains its settings, including bypassed effects. Third-party plugins
such as VST3 and Audio Units require the desktop workflow.

The worker uses Audacity 4's supported audio and project format. The worktree
build is a development distribution of the worker.
Redistribution of Audacity and Qt libraries uses their respective licenses.

[Audacity 4.0 compatibility notes](https://www.audacityteam.org/changelog/4.0.0/)
