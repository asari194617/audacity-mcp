# Optional headless audio formats

The WAV engine runs with no external audio codec dependency. To inspect or
process other formats, install FFmpeg and make the executable available on
the CLI or MCP server's `PATH`.

```sh
brew install ffmpeg
audacity-cli formats
```

The `formats` command lists optional codec candidates and reports whether the
installed build has the necessary demuxer/decoder and encoder/muxer. MCP clients
receive the same information in `audacity_capabilities` under `audio_codecs`.
A format with `decode: true` is available for read-only inspection and as a
batch input. On MCP, check `wav.inspect.available` for read access. A writable
workflow also requires `--enable-file-output` and applicable output roots.

| Format | Input extensions | Output extension | Encoder preference |
| --- | --- | --- | --- |
| MP3 | `.mp3` | `.mp3` | libmp3lame |
| FLAC | `.flac` | `.flac` | FLAC |
| Ogg Vorbis | `.ogg`, `.oga` | `.ogg`, `.oga` | libvorbis, then FFmpeg Vorbis |
| Ogg Opus | `.opus`, `.ogg`, `.oga` | `.opus` | libopus, then FFmpeg Opus |
| ADTS AAC | `.aac` | `.aac` | AAC |
| M4A AAC | `.m4a` | `.m4a` | AAC |

Extensions are case-insensitive. Only AAC audio in M4A is supported.
FFmpeg's experimental native Vorbis encoder requires stereo. If an encoder
rejects a requested sample rate, layout or duration, the job fails before
publication. The discovery response indicates the selected encoder.
For wider Vorbis input/output layouts, use an FFmpeg build with libvorbis.

## Inspect audio files

Use [analysis](audio-analysis.md), [silence detection](silence.md),
[waveform or spectrogram](waveform-spectrogram.md) on a compressed source
or exported deliverable. The CLI commands and their MCP equivalents accept
formats with an available decoder.

```sh
audacity-cli analyze mix.flac
audacity-cli detect-silence speech.mp3
audacity-cli waveform --bins 256 mix.opus
audacity-cli spectrogram --max-windows 4 mix.m4a
```

A compressed source is decoded once per request to a private, seekable float32
WAV that is cleaned up after the scan. MCP file output can remain disabled
and callers supply only the input path. Measurements, durations, and frame
positions describe the decoded first audio stream. Codec delay and padding
can affect this timeline. Use `probe` or `audacity_probe_wav` for a WAV
header-only check.

## Process audio files

Use the existing `batch` command or `audacity_process_batch` MCP tool.
The output extension selects the format. Trimming, preview ranges, effects
and normalization run on the decoded audio with the existing WAV engine.

```sh
audacity-cli batch - <<'JSON'
{"jobs":[{"input":"source.mp3","output":"processed.flac",
          "effects":[{"type":"amplify","db":-3}]}]}
JSON
```

A compressed input is decoded once into a private, seekable, float32 WAV.
Only the first audio stream is used. A compressed output is encoded from the
fully rendered WAV, after effects and normalization. WAV inputs and outputs
retain their existing format defaults. FLAC encodes 24-bit integer samples,
so it preserves 16-bit and 24-bit PCM content within one PCM24 quantization
step. Samples outside the representable integer range clip on FLAC encoding.
MP3, Vorbis, Opus and AAC are lossy and may have encoder padding, delay or
sample-rate conversion. Batch frame counts, preview intervals and level
measurements describe the WAV render immediately before encoding.
Source metadata is discarded by default. [Export settings](export-settings.md)
provide target sample rate, channel mapping, caller-supplied tags and compatible
codec-specific bitrate or quality controls. Generator jobs can also create
compressed files using the same output extensions.

## Export a saved project

Use `output_audio` for compressed mixed-project output. The existing
`output_wav` field remains PCM WAV; supply at most one of these audio outputs.
The worker first renders a private equivalent WAV with the supported realtime
effects, then the coordinator encodes it.

```sh
audacity-cli projects - <<'JSON'
{"jobs":[{"input":"project.aup4","output_audio":"mix.opus"}]}
JSON
```

Stem exports continue to use synchronized WAVs. To encode stems separately,
export the WAVs first and use a subsequent `batch` request.

## Validation, cancellation and retries

- Missing FFmpeg or a required codec yields an error with a setup hint. In
  batch results, the error code is `codec_unavailable`. Native WAV workflows
  still work.
- A malformed compressed source, mismatched codec or oversized decode yields
  `invalid_audio`. The decoded audio must satisfy the built-in WAV limits
  (one to eight channels, a sample rate up to 768 kHz and RIFF size limits).
- Dry runs check the encoder and privately decode compressed input to obtain
  exact decoded frame counts. They do not render effects, encode an output,
  reserve paths or publish artifacts.
- In filesystem-scoped MCP mode, compressed sources use the same authorized
  descriptors as WAV sources. FFmpeg receives controlled demuxer and codec
  selections, with network protocols and QuickTime external references disabled.
  It writes only to private staging files.
- Job timeouts and cancellation terminate FFmpeg and clean up private scratch
  files. Output publication uses the same no-overwrite process as WAV jobs.
- Read `requested.audio` and `published.audio` for compressed output paths
  and `requested.wav` and `published.wav` for WAV paths. If the codec fails,
  a project job publishes neither its encoded output nor its edited project.
  Retry with a supported destination after resolving the codec error.
