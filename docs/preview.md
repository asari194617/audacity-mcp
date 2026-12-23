# Preview a processed WAV

To audition part of an edit, add `preview` to a WAV job and give `output` a
fresh path. Keep the same source, trim bounds, range edits and effects as the final job.
Save this manifest for `audacity-desktop-mcp batch manifest.json` or send it
as the arguments to `audacity_process_batch`.

```json
{
  "jobs": [{
    "input": "/audio/source.wav",
    "output": "/audio/out/fade-preview.wav",
    "start_seconds": 10,
    "end_seconds": 70,
    "effects": [
      {"type": "high_pass", "cutoff_hz": 80},
      {"type": "fade_out", "seconds": 10}
    ],
    "preview": {"start_seconds": 45, "end_seconds": 55}
  }]
}
```

The trim selects 60 seconds starting at source second 10. The preview
selects seconds 45 through 55 on that processed timeline, corresponding to
source seconds 55 through 65. The fade starts five seconds into the excerpt
and is still in progress when the excerpt ends.

Supply both preview bounds in seconds from the start of the timeline after trimming and any ordered range edits.
They must be finite and within its duration. Each rounds to the nearest frame,
with half frames rounding up. The start is inclusive and the end is exclusive.
A reversed or empty range, including one that rounds to zero frames, fails
that job with `invalid_job`. Omit `preview` or supply `null` to render the full
edited clip to a separate new destination.

For a 48 kHz source, the successful job above includes these fields.

```json
{
  "frames": 480000,
  "sample_rate": 48000,
  "preview": {"start_frame": 2160000, "end_frame": 2640000}
}
```

The reported frame indices are zero-based on the processed timeline at the source rate. With configurable export, they identify the actual selected interval before resampling.
`frames` counts the frames written per channel at the output sample rate. Only successful preview jobs
include the `preview` result.

The render pass starts at the beginning of the edited timeline, processes effects in order in
fixed-size blocks and discards frames before the preview. This preserves
filter history. Fades use the full edited length. A late preview can take
time because processing includes that earlier audio. The render pass stops
at the exclusive end and stages only the excerpt.

MCP requires [file output permission](mcp-setup.md) and absolute paths.
Configured read and output roots, job timeouts and cancellation apply as for
any WAV job. An occupied path returns `output_exists` and stays intact.
See [batch outcomes and retries](batch-outcomes.md) for publication details.
