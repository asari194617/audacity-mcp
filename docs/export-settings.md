# Configurable headless audio export

The `batch` and `projects` CLI commands and their MCP equivalents
`audacity_process_batch` and `audacity_process_projects` accept optional
per-job `export` settings. Discover the native WAV options with
`audacity-desktop-mcp export-formats` or the `audio_export` section of
`audacity_capabilities`.

For example, convert a stereo file to a mono 24-bit WAV at 24 kHz:

```sh
audacity-desktop-mcp batch - <<'JSON'
{
  "jobs": [{
    "input": "source.wav",
    "output": "mono.wav",
    "export": {
      "sample_rate": 24000,
      "channels": 1,
      "encoding": "pcm24",
      "tags": {"title": "Selected track", "artist": "Example"},
      "dither": true
    }
  }]
}
JSON
```

A saved project can export the mix over a portion of its timeline without
editing it. The same JSON manifest works with `audacity_process_projects`
when file output is enabled (use absolute paths for MCP).

```sh
audacity-desktop-mcp projects - <<'JSON'
{
  "jobs": [{
    "input": "song.aup4",
    "output_wav": "mix-selection.wav",
    "export": {
      "start_seconds": 10,
      "end_seconds": 20,
      "sample_rate": 48000,
      "channels": 2,
      "encoding": "float32"
    }
  }]
}
JSON
```

Compressed exports select the format using the direct audio job's `output`
extension or the project job's `output_audio` field. For example:

```json
{"jobs":[{"input":"source.wav","output":"mix.mp3",
          "export":{"sample_rate":44100,"channels":2,"bitrate_kbps":192,
                    "tags":{"title":"Example"}}}]}
```

See [optional codecs](audio-formats.md) for installed encoder discovery.
Generator jobs can also supply export settings.

## WAV settings

| Field | Description |
| --- | --- |
| `sample_rate` | Target rate in Hz. Omit or use zero to retain the render rate. Supported range is 1–768,000 Hz and conversions up to 32:1 in either direction. |
| `channels` | Target channel count, 1–8. Omit or use zero to retain the render channels. Mono downmix averages the input channels equally. Stereo from mono duplicates the channel. Other conversions require a channel mapping matrix. |
| `channel_map` | Matrix of output rows by source columns, with finite linear weights between −8 and 8. Rows determine the target channel count if `channels` is omitted. |
| `channel_mask` | WAVE_FORMAT_EXTENSIBLE speaker bitmask, with one defined speaker bit per output channel. Zero omits speaker positions. |
| `encoding` | `float32`, `pcm16`, `pcm24`, or `pcm32`. Direct audio defaults to float32. Project WAV defaults to PCM16. |
| `dither` | Optional deterministic triangular probability density function (TPDF) dither at one least significant bit before integer quantization. |
| `tags` | Caller-supplied metadata. WAV accepts `title`, `artist`, `album`, `comment`, `date`, `genre`, `copyright`, `track`, and `software` in RIFF INFO fields. Values are NUL-free UTF-8 with up to 4096 bytes each. |
| `start_seconds`, `end_seconds` | Optional inclusive start and exclusive end, rounded to the nearest frame of the rendered input. Omit either bound to use the beginning or end. |

For example, swap left and right channels using
`"channel_map": [[0, 1], [1, 0]]`. A matrix may also extract or combine
channels. Mapping clears the source speaker positions because the generated
channels have new meanings; supply a valid `channel_mask` to assign them
explicitly. WAV speaker order is increasing mask bit order. Unmapped channels
retain a valid mask when present.

Resampling uses a band-limited windowed-sinc filter after applying the channel
matrix. The resampled frame count is rounded to the nearest integer and must
be at least one. PCM outputs round samples to the nearest quantized value,
clipping at full scale; float32 preserves finite samples outside that range.
Without dither, quantization is deterministic; enabling dither also uses a
fixed seed so retries produce repeatable audio.

In a direct audio job, export happens after trimming, range edits, effects, normalization, and preview. Export range seconds count from the selected rendered interval.
Normalization measures the full edited clip. In a project job, the
range is relative to project time zero and explicit bounds must be inside the
post-edit timeline. An omitted end includes any realtime-effect tail emitted
by the native mixer. The project worker advertises `export_settings` in its feature list.
Configurable project export uses a native float32 intermediate mix, preserving precision until final encoding. The existing
default project and stem exports retain their established format.

WAV export writes new headers and caller-supplied tags. It does not copy
source metadata, cue points or other ancillary chunks when settings are
specified.

## Validation and publication

Explicit export settings require an output audio path. WAV encoding and
dither options apply to WAV output. Compressed exports accept
`bitrate_kbps` (1–1024 where supported) or `quality` (MP3 0–9, Vorbis −1–10,
AAC 0.1–5), with at most one of those options. FLAC does not accept either
control. Metadata uses the encoder and container's tag support; raw ADTS AAC
does not support tags. The final encoder may add padding or delay or store an
audio rate mandated by the codec (such as the 48 kHz Opus timeline). For
compressed output, result dimensions describe the rendered audio submitted to
the encoder. Unsupported explicit sample rates or channel counts fail before
publication.

Use `"dry_run": true` beside the batch's jobs to validate settings, ranges,
channel dimensions and RIFF size without writing audio or reserving output
paths. Project dry-run dimensions describe the edited timeline, excluding
effect-generated tails. On execution, the result's `export` reports the actual
frame count, sample rate, channels and encoding.

A configurable export from a saved project needs a compatible project worker
that supports float32 mix rendering. Older v1 workers remain usable for
existing operations; configurable output reports `worker_unavailable` until
the worker is updated. Unsupported settings produce `invalid_job`; a
mismatched intermediate WAV produces `worker_failed`.

The file-output permission, filesystem scope, timeout and no-overwrite
publication behavior are the same as the existing batch operations. Both a
project render and its conversion finish before any caller artifacts are
published. Cancellation removes private staging. If another process occupies
an output path between preflight and publication, the job reports the
existing publication error and preserves that file.
