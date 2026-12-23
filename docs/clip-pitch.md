# Clip pitch, tempo and speed

Use an ordered project edit to change an Audacity clip's playback properties
without rewriting its underlying audio samples. The same manifest works for
`audacity-desktop-mcp projects manifest.json` and the
`audacity_process_projects` MCP tool. Both operate without opening the desktop
app. In MCP, file output must be enabled and the input and destination paths
must satisfy any configured filesystem roots.

```json
{
  "jobs": [
    {
      "input": "/audio/source.aup4",
      "output_project": "/audio/edited.aup4",
      "output_wav": "/audio/edited.wav",
      "include_clip_intervals": true,
      "edits": [
        {"track": 0, "clip_pitch": {"index": 0, "pitch_semitones": 3}},
        {"track": 0, "clip_pitch": {"index": 0, "tempo_ratio": 1.25}},
        {"track": 1, "clip_pitch": {"index": 0, "speed_ratio": 0.75}}
      ]
    }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `index` | Zero-based clip index in chronological play-start order in the selected audio track, evaluated after previous edits. |
| `pitch_semitones` | Absolute pitch shift in semitones (−12 to 12), rounded to the nearest cent. No duration change. Use `0` to restore the unshifted pitch. |
| `tempo_ratio` | Relative pitch-preserving playback rate from 0.5 to 2. A factor of 2 halves the current duration, and 0.5 doubles it. |
| `speed_ratio` | Relative playback rate from 0.5 to 2. Changes duration like `tempo_ratio` and adds the corresponding pitch shift, approximately `12 × log2(ratio)` semitones rounded to the nearest cent. |

Supply pitch, tempo or speed. Pitch and tempo may appear together; speed is
exclusive. The resulting stretch ratio must remain between 0.125 and 8 when
changing playback rate, and the resulting pitch must remain within one octave
when changing pitch or applying a speed change. Pitch-preserving tempo changes
retain the clip's existing pitch settings. Each edit affects every channel of
the selected clip, including hidden trimmed material. Use separate edits for
split or other clip operations to control their order.

Audacity stores pitch and stretch as non-destructive clip metadata. Changing
playback rate keeps the playable start fixed, leaves other clips (including any
other group members) at their existing positions, and rescales the selected
clip's trim boundaries and envelope. The worker rejects a stretch whose
sample-rounded duration is empty or whose playable range overlaps another clip
on the track. Existing project tempo-matching behavior remains in effect.
The project's export includes the resulting clip duration and pitch using
Audacity's native playback renderer.

Inspection with `include_clip_intervals` reports `pitch_semitones` when nonzero
and `stretch_ratio` when different from 1. Stretch ratio is the playback
**duration multiplier** relative to the raw audio (including Audacity's existing
tempo matching). Missing fields on a worker that supports this feature mean the
respective default value.

`audacity_capabilities` reports `clip_pitch_speed` in the project's worker
features when the configured worker supports these edits. A compatible worker
acknowledges the extension in its response. The launcher rejects a request
without this acknowledgement before publishing any outputs. Install or select
a current worker and retry when the error code is `worker_unavailable`.

Malformed settings return `invalid_job`. An out-of-range clip index, an
unsupported resulting pitch or stretch, or an overlapping stretch returns
`invalid_clip_pitch` and a zero-based `edit_index`. Use `dry_run: true` to check
the complete plan on a private snapshot. Adjust the indexed edit and retry;
failed or canceled processing cannot publish a partially edited snapshot.
Existing output files are never overwritten.
