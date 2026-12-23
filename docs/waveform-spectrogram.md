# Read waveform and spectrogram data

Waveform envelopes and time-frequency spectra can be read directly from WAV
files without starting Audacity. The commands also work on WAVs published by
headless project export. They return JSON for client-side visualization and
create no files; file output and desktop writes can remain disabled.

For MCP, check `wav.inspect.available` in `audacity_capabilities`. The
`wav.limits` fields `max_waveform_bins`, `max_spectrogram_values`,
`max_spectrogram_fft_size`, `max_spectrogram_windows` and
`max_spectrogram_hop_frames` report response and parameter limits.

Both workflows accept `start_seconds` and `end_seconds` on the source timeline;
when omitted, the range starts at frame zero and ends at the source frame
count. Bounds must be finite and within the source duration. Each bound is
rounded to the nearest frame; a half-frame rounds up. The start is inclusive
and the end exclusive, and their difference must be at least one frame. All
returned frame indices are zero-based positions on the source timeline. Divide
by `sample_rate` (Hz) to get seconds. Channels use interleaved WAV channel order.

## Waveform envelope

```sh
audacity-desktop-mcp waveform --start-seconds 1 --end-seconds 3 --bins 400 source.wav
```

```json
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"audacity_waveform","arguments":{"path":"/audio/source.wav","start_seconds":1,"end_seconds":3,"bins":400}}}
```

Use `bins` to request 1–1,024 time bins (default 256). The selected range is
partitioned into contiguous, nearly equal-sized intervals, using integer frame
boundaries `start_frame + floor(i × selected_frames / bins)`. If the selected
range contains fewer frames than the requested number of bins, the actual
number of bins equals the selected frames. Every bin is nonempty and no sample
is omitted, so short transients remain visible even when downsampled.

Each bin has `start_frame`, `end_frame`, and `per_channel`, an array of
objects with signed `min` and `max` sample values in linear full-scale units.
Silence is zero for both values; float samples outside ±1 are preserved.
The scan reads only the selected audio in blocks, using memory independent
of the selected duration.

## Spectrogram

```sh
audacity-desktop-mcp spectrogram --start-seconds 0 --end-seconds 3 --fft-size 1024 --hop-frames 512 --window hann --max-windows 8 source.wav
```

```json
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"audacity_spectrogram","arguments":{"path":"/audio/source.wav","start_seconds":0,"end_seconds":3,"fft_size":1024,"hop_frames":512,"window":"hann","max_windows":8}}}
```

| Parameter | Values |
| --- | --- |
| `fft_size` | Power of two from 64 through 4,096 sample frames. Defaults to 1,024. |
| `hop_frames` | Distance between successive window starts, 1–65,536 sample frames. Defaults to half the FFT size. Larger hops can intentionally leave gaps. |
| `window` | `hann` (periodic Hann, the default) or `rectangular`. |
| `window_offset` | Zero-based window index within the selected range. Defaults to 0. |
| `max_windows` | Upper bound on the number of time windows in a page, 1–128. Defaults to 8. Actual page size also depends on the number of channels and FFT bins. |

A time window starts every `hop_frames` from the range start, as long as its
start is before the range end. Each window returns its source `start_frame`
and exclusive `end_frame`, plus a `per_channel` array of spectra. If a window
extends past the selected interval, only the samples in the interval are read;
missing samples are zero-padded. The selected audio is multiplied by the window
function before computing the discrete Fourier transform. The periodic Hann
function is `0.5 − 0.5 × cos(2πn/N)` for `N` samples; its first sample is zero.
Padded windows use the same full window and normalization as complete windows.

For FFT size `N`, each spectrum contains `N/2 + 1` magnitudes, including DC and
Nyquist. Frequency bin `k` is at `k × bin_width_hz`, where `bin_width_hz` equals
`sample_rate / fft_size`. Values are one-sided linear amplitude magnitudes:
`abs(FFT[k]) / sum(window_weights)`, doubled for bins other than DC and
Nyquist. For example, a full window of an amplitude-0.5, bin-centered sine
wave has a magnitude of 0.5 at the tone's frequency. A silent channel has all
zero values. For plotting in dBFS, apply `20 × log10(magnitude)` to positive
values and choose a display floor for zeros. These values represent spectral
amplitudes, rather than energy density or integrated loudness.

Each response includes `total_windows` and `next_window_offset`. The latter
is null when no windows remain. Request the same path, range, FFT, hop and
window parameters with `window_offset` set to `next_window_offset` to continue.
For the CLI, pass `--window-offset` with that index. A page is limited to
128 windows and 16,392 magnitude values across all channels, so large FFT sizes
or extra channels reduce page size. Requests at `window_offset = total_windows`
return an empty page; larger offsets are rejected. Use a smaller FFT size or
larger hop for coarser resolution, and keep the source unchanged between pages.

## Errors and permissions

The tools use the same filesystem read policy, WAV header/encoding checks,
worker slots and [headless timeouts](headless-projects.md#headless-limits-and-timeouts)
as other read-only scans. Invalid parameters, unavailable inputs, non-finite
samples in the read range and cancellation return errors without partial
results. CLI exit code 2 indicates invalid arguments and 1 indicates an
execution error. MCP returns a tool error. Retry canceled or failed requests
using the same range and window offset, as appropriate. Neither operation
reserves an output path or writes to the input, and existing `analyze` and
`detect-silence` behavior is unchanged.
