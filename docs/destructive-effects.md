# Headless destructive effects

Use `audacity-desktop-mcp effects` or the read-only `audacity_list_effects`
MCP tool to discover effect names and typed parameters, including units,
required fields, bounds and defaults. The `wav.effects` array in
`audacity_capabilities` lists the same names. Every listed effect runs without
the Audacity desktop application or the saved-project worker. WAV processing
through MCP requires `--enable-file-output` and the applicable read and output
roots.

Pass effects to the CLI `batch` command or `audacity_process_batch` in the
order they should be applied. For example, the first quarter-second of a voice
recording might contain background noise alone:

```json
{
  "jobs": [{
    "input": "/absolute/path/voice.wav",
    "output": "/absolute/path/processed.wav",
    "effects": [
      {
        "type": "noise_reduction",
        "profile_start_seconds": 0,
        "profile_end_seconds": 0.25,
        "reduction_db": 12
      },
      {"type": "notch", "frequency_hz": 60, "q": 10},
      {"type": "eq", "frequency_hz": 2500, "q": 1.2, "db": 3},
      {"type": "compressor", "threshold_db": -18, "ratio": 4},
      {
        "type": "reverb",
        "mix": 0.15,
        "start_seconds": 2,
        "end_seconds": 4
      },
      {"type": "limiter", "threshold_db": -1}
    ]
  }]
}
```

The new path must be unused. Add `"dry_run": true` at the batch level to
validate effect parameters, ranges and destinations without decoding samples or
creating output. See [dry runs](dry-run.md) and [batch outcomes](batch-outcomes.md).

## Parameters

| Type | Parameters |
| --- | --- |
| `low_pass`, `high_pass` | Required `cutoff_hz` (0 < Hz < Nyquist); optional integer `order` (1–10, default 2). |
| `amplify` | Required `db` (−60 to 60). |
| `invert` | Only the optional effect range. |
| `fade_in`, `fade_out` | Optional positive `seconds`, capped at the effect duration. Default is the whole effect range. |
| `notch` | Required `frequency_hz` (0 < Hz < Nyquist); optional `q` (0.1–30, default 1). |
| `eq` | Required `frequency_hz` and `db` (−24 to 24); optional `q` (0.1–30, default 1). Repeat EQ stages to apply several bands. |
| `compressor` | `threshold_db` (−60 to 0, default −18); `ratio` (1–100, default 4); `attack_ms` (0–2000, default 10); `release_ms` (1–5000, default 100); `makeup_db` (−24 to 24, default 0). |
| `limiter` | `threshold_db` (−60 to 0, default −1); `release_ms` (1–5000, default 100). |
| `reverb` | `mix` (0–1, default 0.3); `room_size` (0.1–1, default 0.7); `decay_seconds` (0.1–5, default 1.5); `damping` (0–0.95, default 0.4). |
| `noise_reduction` | Required `profile_start_seconds` and `profile_end_seconds`; `reduction_db` (0–40, default 12); `sensitivity` (0.5–5, default 1.5). |

Each effect accepts optional `start_seconds` and `end_seconds`, in seconds
from the beginning of the trimmed clip. They round to the nearest frame, with
an inclusive start and exclusive end, and must span at least one frame within
the clip. Omit either bound to use the corresponding clip boundary. Stateful
effects start with fresh state at their selected start, and processing ends at
the exclusive end. The effect chain preserves the frame count and channel
layout. Samples outside an effect's selected interval pass through that effect
unchanged.

The two Butterworth filters use Audacity's Classic Filters implementation.
Notch and peaking EQ use independent second-order digital filters per channel.
The compressor uses a linked-channel peak detector with a hard knee and
exponential attack and release. An attack of zero applies the target gain
immediately. The limiter uses a linked-channel instantaneous sample-peak
ceiling and releases exponentially. A later effect or normalization can raise
the level again. Use the [normalization peak ceiling](normalization.md) when
normalizing a limited file.

Reverb uses parallel feedback delays and serial all-pass diffusers. Each channel
has independent state with slightly different delay lengths. Its approximate
decay time describes the attenuation of its feedback, and the tail is cut at
the range end. There is no inserted latency or extension of the clip.

## Noise profiling and reduction

Choose a noise-only reference interval of at least 50 milliseconds and 32
frames, within the trimmed clip. The bounds apply to the unprocessed trimmed
input and can be separate from the effect range. The renderer reads the
reference once per processing pass and measures each channel's noise power in
complementary octave-spaced frequency bands. During reduction, it estimates the
local power in the same bands and applies smoothed Wiener-style attenuation
with the specified maximum reduction and sensitivity. Place noise reduction
before effects that alter the noise level to match the measured profile.
Reduction of zero bypasses the stage. A silent channel stays silent.

The filter bank and running power estimates use bounded memory and require no
lookahead. The quality of reduction depends on how accurately the reference
represents the unwanted noise. The profile is learned per job, with no
persistent profile file or global state.

## Preview, normalization and errors

[Previews](preview.md) use the same initial state, source profile and filter
history as a full render. For jobs with [normalization](normalization.md), the
engine first measures the full clip after all effects, then repeats the effect
chain with fresh state and applies the calculated gain. The same interval of
the full render and preview produces identical samples.

An unknown effect, an argument that belongs to another effect, a missing
required argument, a non-finite value or an invalid range fails the job with
`invalid_job`. Validation includes source-rate-dependent frequency limits and
noise profile duration. An unreadable or invalid profile sample fails the
render through the same input errors as WAV processing. Cancellation and
deadlines stop processing without publication. Once corrected, retry with an
unused destination. The batch's other independent jobs retain their results.

## Comparison with Audacity

The newly added EQ, dynamics, reverb and noise reduction stages use independent
headless DSP implementations with the parameter semantics above. Audacity's
saved-project worker continues to render its native realtime effects. Their
presets, gain staging and filter responses can differ.

A reference comparison using the bundled Audacity 4.0.2 engine and the
repository's 440 Hz synthetic tone measured the following linear sample peaks:

| Effect | Audacity native defaults | Headless parameters |
| --- | ---: | ---: |
| Unprocessed tone | 0.2502 | 0.2502 |
| Compressor | 0.7003 | 0.2473 (defaults) |
| Limiter | 0.4447 | 0.1259 (`threshold_db: -18`) |
| Reverb | 0.2575 | 0.1874 (defaults) |

The reference contains 11,025 frames at 44,100 Hz. The headless stages
preserved 11,025 frames; the native realtime exports contained 22,050 frames,
including export padding. The native realtime default presets apply different
gain staging. The headless limiter above enforces the requested sample ceiling
directly. The project-engine integration test
compares both paths, and Go tests independently check the analytical filter
response, compressor ratio, limiter ceiling, reverb tail, noise power reduction,
channel isolation, and preview sample parity.
