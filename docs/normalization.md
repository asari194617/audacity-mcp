# Normalize WAV levels

Add `normalization` to each WAV job that should match a target. For example,
save this manifest and run `audacity-desktop-mcp batch manifest.json`.
MCP clients can pass the same JSON to `audacity_process_batch` with
[file output enabled](mcp-setup.md). Use absolute paths for MCP and a new
output path for each job. Existing files stay intact.

```json
{
  "jobs": [
    {
      "input": "/audio/interview.wav",
      "output": "/audio/out/interview.wav",
      "start_seconds": 2,
      "effects": [{"type": "high_pass", "cutoff_hz": 80}],
      "normalization": {"mode": "lufs", "target": -16, "peak_ceiling_dbfs": -1}
    },
    {
      "input": "/audio/chime.wav",
      "output": "/audio/out/chime.wav",
      "normalization": {"mode": "peak", "target": -3}
    }
  ]
}
```

## Choose a target

Both `mode` and `target` are required. Omit the whole `normalization` object
or set it to `null` to leave levels unchanged after effects.

| Mode | Target | Measurement |
| --- | --- | --- |
| `peak` | −120 to 0 dBFS | Largest absolute sample across all channels |
| `lufs` | −70 to 0 LUFS | Integrated loudness using the same K-weighting and gating as [`analyze`](audio-analysis.md) |

The optional `peak_ceiling_dbfs` accepts −120 to 0 dBFS and defaults to 0.
This limit applies to individual WAV samples. Inter-sample peaks can be higher.
Use a negative ceiling to keep the samples strictly below full scale.

The engine trims the source and runs the effects in order. It measures that
entire clip, subtracts its measured level from the target, then caps the gain
at the ceiling minus the measured sample peak. For example, a clip at
−24 LUFS with a peak of −4 dBFS would need +8 dB to reach −16 LUFS. A ceiling
of −1 dBFS permits only +3 dB, so the expected result is about −21 LUFS.
The same gain applies to every channel, preserving their balance. The ceiling
rounds down to a representable float sample where necessary.

Normalization reads the same open input twice in blocks of up to 4,096 frames.
The second pass restarts the effects at the trim boundary, applies the gain
and measures the float samples written to the WAV. Both passes share the job
timeout and check for cancellation between blocks. Keep the input unchanged
until completion.

With [`preview`](preview.md), gain still depends on the entire processed clip.
The achieved level and output peak describe only the excerpt, which can be
too short for a loudness reading.

## Verify the result

A successful job reports `normalization.mode`, `target`, `peak_ceiling_dbfs`
and the following fields in the same object.

| Field | Meaning |
| --- | --- |
| `input_level` | Measured level after trimming and effects, in the selected unit |
| `applied_gain_db` | Actual gain in dB |
| `ceiling_limited` | Whether the requested gain exceeded the peak allowance |
| `silent` | Whether every sample of the processed clip was zero before gain |
| `achieved_level` | Measured output level in the selected unit |
| `sample_peak_dbfs` | Measured output sample peak in dBFS |

Silence stays silent. The gain is 0 dB, `ceiling_limited` is false and the
three level readings are `null`. A non-silent clip with unavailable integrated
loudness fails in `lufs` mode with `invalid_job` and no output. This includes
clips shorter than a 400 ms measurement block, rates below 8 kHz, unknown
multichannel layouts and audio below the loudness gate. Use `peak` for those
inputs. If gain moves all output below the gate, `achieved_level` is `null`
in `lufs` mode even when there is a measurable sample peak.

Run `audacity-desktop-mcp analyze` on the path in `published.wav`, or use
`audacity_analyze_audio`. Compare `sample_peak_dbfs` or `integrated_lufs`
to `achieved_level`. Tests allow 0.00001 dB for sample peaks and 0.1 LU for
a steady 1 kHz tone. Gating can change which parts of a varying signal count
toward loudness, so the measured result may differ from the target even
when the ceiling allowed the requested gain.
