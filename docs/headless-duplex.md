# Stepped playback and capture

Use `audacity-cli duplex manifest.json` or `audacity_run_duplex` to play an
ordered sequence of supplied stimulus WAVs and measure the response on a
macOS audio input. The CLI also accepts `duplex -` to read a single JSON manifest
from standard input. The MCP tool requires `--enable-file-output`, scoped read
access to each stimulus, and scoped output access for any response WAV.
Starting a sequence activates the microphone or line input and the audio output.
macOS microphone authorization follows the same rules as
[headless recording](headless-recording.md).

Discover device UIDs with `audacity-cli record-devices` and
`audacity-cli playback-devices`, or with `audacity_list_audio_inputs` and
`audacity_list_audio_outputs`. Omitting a device UID selects the corresponding
system default at the beginning of the sequence. Both resolved UIDs stay fixed
for the run. Losing either selected device stops the sequence and aborts the
current response.

```json
{
  "input_device_id": "measurement-mic-uid",
  "input_channels": [0],
  "sample_rate_hz": 48000,
  "output_device_id": "wired-output-uid",
  "output_channels": [2],
  "steps": [
    {
      "stimulus": "/audio/stimulus-250hz.wav",
      "settling_seconds": 0.25,
      "capture_seconds": 1,
      "output": "/measurements/response-250hz.wav"
    },
    {
      "stimulus": "/audio/stimulus-1000hz.wav",
      "settling_seconds": 0.5,
      "capture_seconds": 1,
      "output": "/measurements/response-1000hz.wav"
    }
  ]
}
```

An input selection contains one or two distinct zero-based channel indices,
in response order, and defaults to `[0]`. An output routing array has one
entry per stimulus channel in source order. The example sends mono stimuli to
the third channel on the wired interface. For a mix of mono and stereo steps,
omit the shared map to use the device's ordinary channel layout. The capture
rate defaults to the selected input's nominal rate.

Each step plays its WAV once. Supply a stimulus at least as long as the
settling period plus the capture duration rounded to the nearest input frame.
For physical loopback measurements, leave extra stimulus duration to account
for I/O latency and clock drift. A step may settle for up to 60 seconds and
capture for up to 600 seconds, subject to the 128 MiB capture limit for saved
PCM16. The sequence accepts up to 64 steps. An `output` is optional and must be a new
`.wav` path. The response WAV contains only the steady-state window, with its
first captured sample at WAV frame zero.

## Timing and frame bounds

Each step waits for the selected input to deliver samples before it schedules
output on the host clock. It then captures the first input frame at or after
the scheduled playback time plus the settling interval, and keeps the requested
number of frames rounded to the nearest input frame. `start_frame` is inclusive
and `end_frame` is exclusive, relative to the first input frame delivered for
that step. `captured_frames` is their difference. These indices count the input
stream; the response WAV starts at its own frame zero.

Timing fields are monotonic seconds relative to the beginning of that step's
work. `input_armed_seconds` marks readiness, `playback_start_target_seconds`
is the requested CoreAudio start, and `capture_target_seconds` is the requested
steady-state boundary. `first_captured_seconds` and `capture_end_seconds` time
the actual saved or selected input window using CoreAudio input timestamps.
`input_timestamp_estimated` indicates at least one block used an estimate from
callback delivery time and block length because the input had no host timestamp.

The playback target marks a host-clock scheduling request. The acoustic or
analog onset depends on output and input hardware buffering, device latency,
and the signal path. Separate devices also have independent sample clocks that
can drift. Use a loopback fixture to calibrate latency and confirm the steady
state for the intended device pair. These times provide alignment estimates
with finite hardware and scheduling error. Frame counts in the WAV remain exact.

## Stopping and recovering a run

The result includes `step_count` and one entry per attempted step, in order.
`stopped_at` is the zero-based index of the step that failed or was canceled.
Earlier completed outputs stay on disk. An interrupted step reports any capture
bounds obtained before it stopped, and its incomplete WAV is discarded. A
`partial` result means at least one earlier step completed. Resume with a
manifest containing only the remaining steps, and use new output paths where
needed.

Cancel a CLI run with Ctrl-C or cancel the in-flight MCP call. Disconnecting
an MCP client also releases the active playback and capture, so files from
completed steps remain available even if the result cannot be delivered. While
measuring, keep the selected audio devices connected and leave the measurement
channels dedicated to the sequence.

## Hardware acceptance checks

- With another default device connected, select the wired UID and an explicit
  channel, and verify that the signal reaches the selected channel.
- Run at least two steps with different known stimuli on a wired loopback
  fixture. Confirm the captured responses and the reported steady-state windows.
- Disconnect the selected output during a later step. Confirm the earlier WAV
  remains, the current response is unpublished, and audio never switches to the
  default output.
