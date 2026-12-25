# Find pauses in a recording

Use `detect-silence` to locate pauses before choosing trim boundaries in a WAV
or [supported compressed audio file](audio-formats.md#inspect-audio-files).
The scan uses the entire decoded timeline and leaves the source unchanged.
This example finds quiet stretches lasting at least 350 milliseconds.

```sh
audacity-cli detect-silence --threshold-dbfs -45 --min-duration-seconds 0.35 speech.wav
```

With MCP, call `audacity_detect_silence` with an absolute path. The tool is
available with file output disabled and uses the same read roots, worker
slots and cancellation as other audio reads. The CLI and MCP server both
honor [`AUDACITY_HEADLESS_JOB_TIMEOUT`](headless-projects.md#headless-limits-and-timeouts).

```json
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"audacity_detect_silence","arguments":{"path":"/recordings/speech.wav","threshold_dbfs":-45,"min_duration_seconds":0.35}}}
```

## How a pause qualifies

Both settings are optional. The default threshold is −40 dBFS. Supply a
finite number at or below 0. For each frame, the detector takes the largest
absolute sample across all channels. A frame is silent when that peak is
**at or below** `10^(threshold_dbfs / 20)`, where 1 is full scale. Signed
PCM values are divided by `2^(bit_depth - 1)`. Float samples retain their
original levels, including values above full scale. Non-finite samples fail
the scan. A loud sample in any channel ends a pause.

The minimum duration defaults to 0.5 seconds and must be finite and positive.
It rounds up to the first whole frame count for which
`frame_count / sample_rate >= min_duration_seconds`. For example, 2.5 ms at
1,000 Hz requires three consecutive silent frames. Pauses continue across
processing blocks and may begin or end at a file boundary.

## Reading the result

For a two-second recording with one qualifying pause, the CLI JSON and MCP
`structuredContent` might look like this.

```json
{
  "frames": 96000,
  "sample_rate": 48000,
  "threshold_dbfs": -45,
  "min_duration_seconds": 0.35,
  "intervals": [
    {"start_frame": 24000, "end_frame": 43200, "start_seconds": 0.5, "end_seconds": 0.9}
  ],
  "total_intervals": 1,
  "truncated": false
}
```

Frame positions start at zero on the decoded timeline. Each interval includes `start_frame` and
excludes `end_frame`. Timestamps are frame positions divided by the sample
rate, with no rounding to milliseconds. You can use these timestamps as
`start_seconds` and `end_seconds` in a [batch job](../README.md#process-wav-files-without-the-gui)
to extract the interval.

`intervals` contains the first 256 qualifying pauses in chronological order
or an empty array if none qualify. `total_intervals` counts every qualifying
pause in the file. `truncated` is true only when at least one pause was
omitted from the array.
