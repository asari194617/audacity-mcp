# Measure WAV amplitude and recording quality

Use `audacity-cli measure-frequency` or the read-only MCP tool
`audacity_measure_frequency` to evaluate a WAV at the frequencies reported by
your test equipment. For example, request 1,004 Hz directly even when the
window length and sample rate place the FFT bins at other frequencies.

```sh
audacity-cli measure-frequency --frequency-hz 1004 --channel 0 \
  --start-frame 0 --frame-count 4096 --remove-mean \
  --window-count 3 --hop-frames 4096 \
  --reference /audio/output-off.wav --reference-start-frame 1024 \
  --min-signal-to-background-db 12 --max-clipped-samples 0 \
  --max-relative-amplitude-range 0.1 /audio/output-on.wav
```

```json
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"audacity_measure_frequency","arguments":{"path":"/audio/output-on.wav","frequencies_hz":[1004],"channels":[0],"start_frame":0,"frame_count":4096,"remove_mean":true,"window_count":3,"hop_frames":4096,"reference_path":"/audio/output-off.wav","reference_start_frame":1024,"thresholds":{"min_signal_to_background_db":12,"max_clipped_samples":0,"max_relative_amplitude_range":0.1}}}}
```

## Choose the analysis frames

| MCP field | CLI option | Values |
| --- | --- | --- |
| `frequencies_hz` | `--frequency-hz` | One or more distinct finite frequencies from 0 through half the sample rate in Hz. Repeat the CLI option for each frequency. |
| `channels` | `--channel` | Distinct zero-based indices in WAV channel order. Defaults to all channels. Repeat the CLI option for each channel. |
| `start_frame` | `--start-frame` | Inclusive first signal frame. Defaults to 0. |
| `frame_count` | `--frame-count` | Required window length in frames, 2–65,536. |
| `window` | `--window` | `hann` (periodic Hann, default) or `rectangular`. |
| `remove_mean` | `--remove-mean` | Subtract the arithmetic mean of each channel's raw samples within each window before applying weights. Defaults to false. |
| `window_count` | `--window-count` | Number of windows, 1–64. Defaults to 1. |
| `hop_frames` | `--hop-frames` | Positive spacing in frames between window starts. Defaults to `frame_count`. |
| `reference_path` | `--reference` | Optional output-off WAV. Use an absolute path for MCP. |
| `reference_start_frame` | `--reference-start-frame` | Inclusive first reference frame. Defaults to 0. |

Signal window `i` covers `[start_frame + i × hop_frames, start_frame + i ×
hop_frames + frame_count)`. Smaller hops allow overlap and larger hops leave
gaps. The reference uses its own start frame and the same frame count, hop,
window function, mean removal, and channel indices. It must contain the
selected channels at the signal WAV's sample rate. Every requested window
must fit entirely in its source file.

## Interpret the measurements

`measurements` contains one entry for each channel and frequency, in request
order by channel, then frequency. Each entry identifies `sample_rate`,
`channel`, and `frequency_hz`. Its `windows` contain the exact inclusive
`start_frame` and exclusive `end_frame`, `amplitude`, and
`clipped_samples`. Clipping counts raw samples with absolute value at least
1 in the selected channel, before mean removal and weighting. Overlapping
windows each count their own samples.

The estimator projects the weighted samples onto sine and cosine at the
requested frequency. It divides the magnitude by the sum of the window
weights, with a factor of two for frequencies strictly between DC and
Nyquist. A peak amplitude of 0.5 is half scale. The off-bin regression test
uses a 1,004 Hz sinusoid at 44.1 kHz with a 4,096-frame Hann window and mean
removal, and recovers the known amplitude within 0.00001 in linear full-scale
units. That tolerance describes this test setup. With short windows or
tones near DC or Nyquist, leakage from the sinusoid's opposite-frequency
component can make the estimate depend on the signal phase at the window
start. Use a longer window covering many tone cycles for better separation
from nearby components and the frequency endpoints. Mean removal eliminates
a constant offset and can also alter an estimate for a frequency near DC
when the selected samples have a nonzero mean.

Each measurement reports `min_amplitude`, `max_amplitude`, and
`mean_amplitude` across the signal windows. `relative_amplitude_range` is
the maximum minus the minimum divided by the mean. It is zero when all
window amplitudes are zero or when only one window is measured.

Each window reports one of these `reference_status` values.

- `measured` means the corresponding reference window has a positive
  amplitude at the requested frequency. With a positive signal amplitude,
  `signal_to_background_db` is 20 times the base-10 logarithm of the
  signal-to-reference amplitude ratio. A zero signal amplitude returns
  `null` for the ratio and fails any finite minimum ratio threshold.
- `silent` means the corresponding reference window's measured amplitude
  at the requested frequency is zero. The ratio is `null`.
- `missing` means the request omitted the reference path. Both `reference`
  and the ratio are `null`.

When supplied, the `reference` object includes the reference window's
amplitude, frame bounds and clipping count.

## Flag quality thresholds

Supply any combination of thresholds in the MCP `thresholds` object or
through individual CLI flags. The measurement-level `quality_reasons`
array contains the distinct window-level reasons plus any variation
reason. An empty array means no evaluated threshold was exceeded.

| Threshold | Reason | When it applies |
| --- | --- | --- |
| `min_signal_to_background_db` | `signal_to_background_below_minimum` | A signal window falls strictly below the threshold against a positive reference amplitude. Callers can use `reference_status` to decide how to handle a missing or silent reference. |
| `max_clipped_samples` | `clipped_samples_above_maximum` | A signal window contains more raw full-scale samples than the allowed count. |
| `max_relative_amplitude_range` | `relative_amplitude_range_above_maximum` | The measurement's relative amplitude range exceeds the allowed fraction. |

For example, if both the signal and reference have an amplitude of 0.01 at
the target frequency, the ratio is 0 dB. A 12 dB minimum flags that signal
window even when its clipping count is zero.

## Limits and permissions

The request allows up to 64 frequencies and 64 windows, with up to 4,096
channel-frequency window results. The work limit is 16,777,216 sample
evaluations, calculated as channels × frequencies × windows × frame count ×
files. MCP reports these limits in `audacity_capabilities` under
`wav.limits` in the `max_frequency_*` fields.

Both WAV files follow the usual WAV input rules, filesystem read scope,
worker slot, and [headless timeout](headless-projects.md#headless-limits-and-timeouts).
The tool reads the selected frames and can return JSON with file output
disabled. A supplied path that cannot be opened, a malformed WAV, or
cancellation returns an execution error. Bad parameters and out-of-range
windows return argument errors. The CLI exits with code 2 for an argument
error and 1 for an execution error. A measurement with quality reasons is a
successful result.
