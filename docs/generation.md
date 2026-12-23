# Generate audio without a source file

The `batch` command and `audacity_process_batch` MCP tool accept generator
jobs to publish new float32 WAV files. Use `generator` in place of `input`.
Both ordinary and generator jobs can appear together in one independent batch.
No Audacity session or project worker is required.

```sh
audacity-desktop-mcp batch - <<'JSON'
{
  "jobs": [
    {"id": "calibration", "output": "tone.wav", "generator": {
      "type": "tone", "duration_seconds": 1, "sample_rate": 48000,
      "channels": 2, "waveform": "sine", "frequency_hz": 1000,
      "amplitude": 0.5
    }},
    {"id": "test-noise", "output": "pink.wav", "generator": {
      "type": "noise", "duration_seconds": 2, "sample_rate": 48000,
      "channels": 1, "noise_color": "pink", "amplitude": 0.4, "seed": 27
    }},
    {"id": "gap", "output": "silence.wav", "generator": {
      "type": "silence", "duration_seconds": 0.25, "sample_rate": 48000,
      "channels": 1
    }}
  ]
}
JSON
```

Generate a complete source and submit its published WAV as input to a
subsequent processing or project import request. Generator jobs accept no
input, trim, preview, effects or normalization parameters. The output must
use a supported audio extension, compared case-insensitively. WAV is available
without optional codecs, and [compressed formats](audio-formats.md) require
FFmpeg. [Export settings](export-settings.md) can configure the generated
audio's final format, sample rate, mapping and metadata. To place the calibration
tone on a new track at 1.25 seconds in a new Audacity project, run the
`projects` batch separately after generation succeeds. The
`audacity_process_projects` MCP tool accepts the same manifest with absolute
paths.

```sh
audacity-desktop-mcp projects - <<'JSON'
{
  "jobs": [{
    "create_sample_rate": 48000,
    "imports": [{"input": "tone.wav", "start_seconds": 1.25}],
    "output_project": "calibration.aup4"
  }]
}
JSON
```

## Parameters

All generator types require `type`, `duration_seconds`, `sample_rate` (1–768000
Hz) and `channels` (1–8). Duration must be positive and finite, round to at
least one frame and fit the RIFF/WAVE output size limit. Frames are rounded to
the nearest integer, so actual duration is `frames / sample_rate`. The output
channel layout is unspecified for more than two channels.

| Type | Additional parameters |
| --- | --- |
| `tone` | `frequency_hz` (positive and strictly below Nyquist), `waveform` (`sine`, `square`, `triangle`, `sawtooth`) and `amplitude` (0–1) |
| `noise` | `noise_color` (`white`, `pink`, `brownian`), `amplitude` (0–1) and optional signed 64-bit integer `seed` |
| `silence` | None |

Amplitude is a linear sample multiplier. Every channel receives the same tone
at phase zero. Square, triangle and sawtooth are directly sampled waveforms,
so their harmonics can alias when the frequency approaches Nyquist.

Noise color approximates the respective spectrum: uniform white noise,
Voss-McCartney pink noise, or a bounded integrated random walk for Brownian
noise. The amplitude is a bound, with RMS depending on the color and sample
sequence. Each channel has its own noise sequence. A supplied seed reproduces
identical generated samples when the generator parameters are held fixed.
The default seed is zero, including when `seed` is null.

## Discovery, permissions, and retries

Use `audacity_capabilities` to inspect `wav.generate` availability and
`wav.generator_types`. The `audacity_process_batch` discovery schema includes
the generator types, fields and accepted parameter ranges.

MCP generation requires `--enable-file-output` or `--enable-writes`. With
filesystem scope enabled, only an output root is needed. Use absolute MCP
paths. Output publication follows the same atomic no-overwrite contract and
job timeout as processing existing files.

Set `"dry_run": true` alongside `jobs` to check generator parameters, output
size and destination without rendering or reserving filenames. Results report
the same frame, channel and sample rate fields as executed WAV jobs. A bad
parameter yields `invalid_job` for that job. An occupied destination yields
`output_exists` and remains untouched. Cancellation stops generation and
removes staged output. After failure or cancellation, retry the requested
job using a valid, new output path. See [batch outcomes](batch-outcomes.md)
for the common result and retry contract.
