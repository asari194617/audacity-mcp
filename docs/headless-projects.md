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
    {"input": "/audio/second.aup4", "include_clip_intervals": true}
  ]
}
```

Run `audacity-desktop-mcp projects manifest.json` or pass the same object to
`audacity_process_projects` with writes enabled. With both outputs omitted,
a job inspects the saved project. The read-only `audacity_inspect_projects`
tool accepts an `inputs` array and optional `workers`, `recover_autosave`, and
`include_clip_intervals`. Set `include_clip_intervals` per job in a manifest
or across all inputs in the read-only tool.

Track indices are zero-based indices among audio tracks. Each edit can set a
name, absolute gain from -60 to 36 dB, pan from -1 to 1, or mute. A split
requires a nonnegative point strictly between a clip's start and end.
Audacity snaps the split to a sample. Operations execute in the listed order. The
Audacity PCM exporter produces a 16-bit WAV at the project rate. The default
is two processes per batch, with a shared process-wide limit of eight or the
available Go CPU parallelism, whichever is smaller.

Each track's optional `clip_intervals` array lists playable clip boundaries
after trimming, in project timeline seconds. Each interval includes its
`start_seconds` and excludes its `end_seconds` for playback. Use a point
strictly between the two for splitting. Results include the earliest clips
in each track, in audio track order, up to 256 intervals per project.
`clip_count` always reports the full count. A track with omitted clips has
`clip_intervals_truncated: true`, even when its returned array is empty.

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

The `eligibility` result reports those project checks separately for
`save_project` and `export_wav`. Each has a `supported` boolean. When false,
`reason` gives the first blocking condition, and `message` gives details.
The reason codes are `unavailable_master_realtime_effect`,
`unavailable_track_realtime_effect`, and `no_audio` (WAV export only).
The result reflects the inspected project or the project after the requested
edits. Destination checks and write failures are reported by processing jobs.
Older protocol-1 workers can still inspect projects and omit these eligibility
and clip interval fields.

The worker uses Audacity 4's supported audio and project format. The worktree
build is a development distribution of the worker.
Redistribution of Audacity and Qt libraries uses their respective licenses.

[Audacity 4.0 compatibility notes](https://www.audacityteam.org/changelog/4.0.0/)
