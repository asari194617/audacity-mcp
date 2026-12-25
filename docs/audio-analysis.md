# Measure audio levels

Run the read-only scan on WAV or a
[supported compressed audio file](audio-formats.md#inspect-audio-files).
Use `probe` for a faster header-only check of a WAV's duration, format and
speaker positions. For visual data,
see [waveform envelopes and spectrograms](waveform-spectrogram.md).

```sh
audacity-cli analyze source.wav
```

For MCP, check `wav.inspect.available` in `audacity_capabilities`. Call
`audacity_analyze_audio` with an absolute path. If the server restricts access,
choose a file under a configured read root. File output can remain disabled.

```json
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"audacity_analyze_audio","arguments":{"path":"/audio/source.wav"}}}
```

The CLI JSON and MCP `structuredContent` contain the same measurements. Each
scan measures the decoded samples in blocks of up to 4,096 frames. It uses
a shared audio worker slot, observes cancellation between blocks and follows the
[headless timeout and argument limits](headless-projects.md#headless-limits-and-timeouts).
An invalid input, a non-finite float sample or a canceled scan returns an error
without partial measurements.

## Reading the result

`frames` counts sample frames, `channels` counts samples per frame and
`sample_rate` is in Hz. The following fields appear both at the top level
and in each entry of `per_channel`, in interleaved decoded channel order.

| Field | Meaning |
| --- | --- |
| `rms` | Square root of the mean of squared sample values. The whole-file mean uses all `frames × channels` samples. |
| `sample_peak` | Largest absolute sample value. This measures sample peaks only and cannot detect inter-sample peaks. |
| `rms_dbfs`, `sample_peak_dbfs` | 20 × log10 of the corresponding linear value, with 1.0 as 0 dBFS. Zero maps to JSON `null`. |
| `clipped_samples` | Number of samples with absolute value ≥ 1.0. Two channels at full scale in one frame count twice. |

The decoder divides signed PCM integers by `2^(bit_depth − 1)`.
The most negative integer reaches −1 and the largest positive integer stays
just below +1. Float samples can exceed full scale and retain their original
values. The count alone cannot establish whether distortion occurred. All
channels, including low-frequency effects (LFE), contribute to these sample
statistics.

A 1 kHz mono sine wave at 48 kHz with amplitude 0.5 has a sample peak of
−6.02 dBFS, an RMS of −9.03 dBFS, integrated loudness near −9.02 LUFS and
zero clipped samples. Adding a silent second channel reduces whole-file RMS
by about 3 dB while leaving sample peak and loudness unchanged.

## Integrated loudness

`integrated_lufs` is a single programme measurement based on
[ITU-R BS.1770-5, Annexes 1 and 3](https://www.itu.int/rec/R-REC-BS.1770-5-202311-I/en).
The meter K-weights each channel, sums weighted channel power, then evaluates
400 ms blocks every 100 ms. Boundaries round to the nearest frame. The
meter skips incomplete blocks. All frames count toward sample statistics.

- Mono and stereo default to unit weights. With a valid extensible speaker
  mask, LFE has weight 0 and the side channels have weight 1.41. A back
  left/right pair takes the surround weight of 1.41 when no sides are
  present. Other channels have weight 1.
- Blocks must exceed −70 LUFS and a second gate 10 LU below the loudness of
  the blocks passing the first gate. The result is −0.691 + 10 × log10 of
  the mean power of the retained blocks.
- The result is JSON `null` for silence, audio below the gate, audio shorter
  than one block, rates below 8 kHz or more than two channels without a
  usable speaker mask. Sample statistics remain available.

After the scan, the meter compares each qualifying block's unrounded power
with the relative gate. It stores one 64-bit power per block above the
absolute gate in 8 KiB chunks. An hour of continuous audio needs about
0.28 MiB for those powers. The RIFF size limit, minimum two bytes per frame
and minimum 8 kHz measurement rate cap this storage at 20.5 MiB per scan.
The meter discards audio samples as it processes them.

The [reference tests](../internal/audio/analysis_test.go) allow 0.02 LU
difference from FFmpeg 9.1 `ebur128` readings for tones and a gated sequence.
They also check that blocks less than 0.01 LU apart on opposite sides of
the relative gate are counted separately.
