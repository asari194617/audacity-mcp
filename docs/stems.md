# Export synchronized project stems

Use `audacity_inspect_projects` or a read-only [project job](headless-projects.md#manifest)
to find the zero-based audio track indices. Track names can repeat. Choose a
new WAV path for each track, then run the following command.

```sh
audacity-desktop-mcp stems - <<'JSON'
{
  "input": "/audio/session.aup4",
  "workers": 2,
  "stems": [
    {"id": "voice", "track": 2, "output_wav": "/exports/dialogue.wav"},
    {"id": "bed", "track": 0, "output_wav": "/exports/music.wav"}
  ]
}
JSON
```

The CLI also accepts a manifest path. For MCP, enable `--enable-file-output`
and pass the same JSON object to `audacity_export_stems`. The tool supports
batch progress and cancellation. The default is two workers, up to eight.
Choose 1–128 distinct tracks and destinations. Inputs can be `.aup3` or
`.aup4`. Use `recover_autosave: true` to inspect and export an autosave
when present. Use the same setting for inspection, export and retries.

## Audio and alignment

- Import all stems at time zero. Each file covers the project timeline from
  zero to the end of the entire project, including unselected tracks. The
  worker rounds the end to the nearest project sample frame. Material before
  zero is excluded. Clips retain their positions, including leading gaps,
  and shorter tracks keep the remaining timeline. Effects can ring into gaps.
  The worker trims any output beyond the common end.
- All stems are 16-bit PCM WAV at the project rate. Every output is stereo
  if any audio track is stereo or panned, otherwise mono. The result reports
  the shared `sample_rate`, `channels` and `frames`. Divide `frames` by
  `sample_rate` to get the duration in seconds.
- Each render clears saved solos, unmutes the selected track and mutes all
  others on a private copy. It keeps the selected track's gain, pan and
  enabled effects, then applies enabled master effects to that stem alone.
  An unavailable active effect on the selected track or master fails the
  render. [Supported realtime effects](headless-projects.md#file-handling-and-scope)
  follow the same rules as project WAV export. Nonlinear master processing,
  mute and solo overrides, clipping and PCM dithering can make a sum of stems
  differ from the saved mix.

## Publication and retries

The worker captures one SQLite snapshot before rendering. Every stem uses
that same snapshot. Opening a project with unrestricted access can create
SQLite sidecars. With [MCP filesystem scope](../README.md#restrict-headless-mcp-file-access),
use a closed, checkpointed project and absolute paths under configured roots.
Allow temporary space for the shared snapshot, a private copy per active
worker, and staged WAVs. Preparation and each render use separate
[project job deadlines](headless-projects.md#headless-limits-and-timeouts).
A worker without stem support returns `worker_unavailable` during preparation.

An invalid manifest or conflicting destination paths reject the batch
before rendering. Other failures, such as a missing track, an occupied
destination or a blocked output directory, are reported per stem. Publication
uses a no-overwrite hard link. Cancellation leaves published files in place.

Read `jobs` in request order. Each result includes its `index`, `track`,
optional `id`, `status`, `requested` and `published`. A successful stem
has `published.wav`. Reduced-detail MCP responses omit paths and report
`wav_exported: true` for a published stem. For a `partial` batch, keep
confirmed files and retry only the unfinished tracks with the unchanged
source project. For example, if track 2 succeeded and track 0 returned
`output_exists`, choose a fresh path for track 0.

```json
{
  "input": "/audio/session.aup4",
  "stems": [{"id": "bed", "track": 0, "output_wav": "/exports/music-2.wav"}]
}
```

A retry creates a new snapshot. If the project changed, check the indices,
layout and duration before combining files from separate attempts.
See [batch outcomes and retries](batch-outcomes.md) for exit codes,
cancellation and lost responses.
