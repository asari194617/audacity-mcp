# Headless audio input and recording (macOS)

The native input workflow uses CoreAudio Audio Queue Services to capture a local
microphone or line input to a new PCM16 RIFF/WAVE file. It runs in the CLI or
MCP server process and can operate without an Audacity project or Accessibility
permission. It requires a usable macOS input device and Microphone permission
for the host process. Discovering devices or checking recording status never
activates input or requests permission. Only an explicit `start`, `capture` or
`monitor` action activates the selected input device.

On first capture, macOS may ask for microphone access. If consent is denied,
restricted, unavailable in an unattended environment, or not granted within 30
seconds, the request fails. The caller can retry after granting access under
System Settings > Privacy & Security > Microphone. Capture can still fail if
hardware is disconnected, the stream configuration is unavailable, or the
requested rate is unsupported by the device. `record-devices` and
`audacity_capabilities.recording` report availability. The inventory includes
device UIDs, input channel counts, nominal sample rates, the default input, and
macOS microphone authorization status.

## Capture a WAV with the CLI

```sh
audacity-desktop-mcp record-devices

audacity-desktop-mcp record <<'JSON'
{"action":"capture","settings":{"duration_seconds":5,"channels":[0],"sample_rate_hz":48000,"output":"take.wav"}}
JSON

audacity-desktop-mcp probe take.wav
```

`record` reads one JSON request per input line, writes one JSON result per line,
and reports whether any request failed through the exit status. The `capture`
action blocks until recording stops at the requested sample count. Specify a
`device_id` from `record-devices`, or omit it to select the current default.
Select one or two distinct zero-based channel indices in the device's native
channel order; output channels are emitted in the requested order. The default
is `[0]`. `sample_rate_hz` defaults to the selected device's current nominal
rate; the queue negotiates PCM input at the requested rate. The device's
hardware rate and global default input are not changed.

For interactive control, keep a single `record` process open. Each response
contains `state` and, on failure, `error`. Example successive requests:

```json
{"action":"start","settings":{"duration_seconds":30,"output":"take.wav"}}
{"action":"status"}
{"action":"pause","recording_id":"<ID from start>"}
{"action":"resume","recording_id":"<ID from start>"}
{"action":"stop","recording_id":"<ID from start>"}
```

## MCP workflow

Configure `serve --enable-file-output` to expose `audacity_record_audio`.
`audacity_list_audio_inputs` and `audacity_recording_status` are always available.
`audacity_capabilities` includes recording/monitoring availability, microphone
permission, limits, and file-output permission status. Desktop writes are
independent. With configured output roots, recording publication must stay under
an output root, and MCP clients should use absolute paths.

For a bounded single tool call, invoke `audacity_record_audio` with:

```json
{
  "action": "capture",
  "settings": {
    "device_id": "<UID from audacity_list_audio_inputs>",
    "channels": [0, 1],
    "duration_seconds": 3,
    "timeline_start_seconds": 2.5,
    "output": "/absolute/path/take.wav"
  }
}
```

For ongoing capture, use `start` instead of `capture`. Check
`audacity_recording_status` and send `pause`, `resume`, `stop`, `cancel` or `retry`
with its current `recording_id`. `monitor` takes capture settings with no output
path and returns input level readings without retaining sample data. Monitoring
also requires an explicit action and a bounded `duration_seconds`.

The status reports `recording`, `monitoring`, `paused`, `ready`, `completed`,
`failed`, `canceled`, or `idle`; the recording ID guards against controlling a
previous session. `frames` and `captured_seconds` count captured samples, and
`peak`/`rms` report the latest input buffer's levels per selected channel on a
linear full-scale amplitude scale (0 is silence, 1 is full scale). Pause stops
capture and clears the level readings; resume continues the same file timeline.
A session accepts one recording or monitor at a time.

## Publication, cancellation and limits

A new WAV is staged and published atomically after `stop`, or when the requested
number of sample frames has been received. An existing destination is rejected
before the microphone is activated. If publication fails because another writer
created the destination or due to a recoverable I/O error, status becomes
`ready` and the captured samples are retained in memory. `retry` with the
current `recording_id` attempts publication again. Supply `retry_output` to
select a different new scoped path. Observe `published: true` before using the
WAV. Reduced-detail MCP responses omit the output path.

`cancel` releases the device and discards unpublished capture. Canceling a
blocking `capture` call, closing the MCP connection, or closing the CLI input
releases the device and discards unpublished capture. A completed publication
remains on disk. Device failure or a lack of input buffers for five seconds
fails the capture without publishing partial audio.

Rates between 8 and 192 kHz, up to two output channels, and input device layouts
of up to 32 channels are supported. A capture is bounded to 600 seconds of
captured audio and 128 MiB of PCM; requests must fit both limits. A monitor uses
the duration limit without storing PCM. Paused time is excluded from captured
duration; an active or paused capture is subject to a 30-minute total session
limit. A manual stop collects complete buffers (normally 20 ms each), so the
last partial hardware block may be omitted.

`timeline_start_seconds` carries the caller's intended project placement in
status. WAV files begin at the first captured sample without leading padding.
Use that position when importing the completed WAV into a saved project. Create
or import into a separate project snapshot through the headless project
workflow. This input workflow does not include an Audacity-focused recording
transport, live punch-and-roll, or per-device gain control. These operations
require separate desktop or hardware support. Input enumeration and control use
macOS CoreAudio; other platforms and builds without cgo report unavailable.
