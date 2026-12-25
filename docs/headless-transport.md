# Headless audio transport

The headless transport plays audio through a macOS output device without
opening Audacity or using Accessibility. It uses the system default unless
the caller selects a device or routes specific channels. It maintains one loaded source
and one playback cursor per CLI or MCP server process. Each process owns its
cursor, selection, and transport state.

Load a mono or stereo WAV (PCM16/24/32 or float32) or an AUP3/AUP4 project.
The transport decodes a WAV into a private in-memory snapshot. For a saved
project, the project worker first mixes the saved audio and supported effects
into a private temporary WAV beginning at project time zero. That WAV is
removed when loading finishes; no user-visible artifact is created. Load
again to hear subsequent file or project changes. Scoped project input must
meet the same closed, checkpointed database requirements as other scoped
project jobs.

Decoded PCM is limited to 64 MiB (approximately 174 seconds of stereo audio
at 48 kHz). For longer sources, generate a shorter WAV preview and load it.
A compatible project worker is required for project playback. Native macOS
playback support and an accessible audio output device are required to play.
The capabilities report's `transport.available` field describes transport
availability. An explicitly selected output is checked on load and again
when playback starts.

## Select an output device

Run `audacity-cli playback-devices` or call `audacity_list_audio_outputs` to
list the CoreAudio output device UIDs, nominal sample rates, channel counts,
and the default flag. Discovery is available in the read-only MCP profile.

Specify `output_device_id` and optionally `output_channels` on `load`.
`output_channels` maps each WAV or project mix channel, in source order, to
a distinct zero-based channel on the selected device. For example,
`"output_channels":[2]` sends a mono source to the third output channel, and
`"output_channels":[1,0]` swaps the two channels of a stereo source. Omit
`output_channels` to use the selected device's ordinary channel layout.
Specifying a channel map alone selects the default device as it was at load
time. An explicit or resolved UID stays with the source through range and loop
changes. Losing the device interrupts playback and requires selecting a device
on a new load to resume the workflow.

```json
{"action":"load","input":"/audio/source.wav","output_device_id":"wired-output-uid","output_channels":[2],"observation_id":"<current observation_id>"}
```

Use the [duplex sequence](headless-duplex.md) to schedule playback and capture
responses with one call.

## MCP

Use `audacity-mcp --enable-file-output` to expose `audacity_transport`.
Scoped playback needs a configured read root and
never uses a configured output root.

Call `audacity_transport_status` to read the current state. This inspection
tool is available in the read-only MCP profile. Use its
`observation_id` in each mutating `audacity_transport` request, for example:

```json
{"action":"load","input":"/audio/session.aup4","observation_id":"<current observation_id>"}
```

The load returns a stopped transport with a full-length playback range. Send
the new `state.observation_id` with each subsequent request.

```json
{"action":"set_range","start_seconds":0.5,"end_seconds":7,"observation_id":"<current observation_id>"}
```

```json
{"action":"set_loop","start_seconds":2,"end_seconds":4,"observation_id":"<current observation_id>"}
```

```json
{"action":"play","observation_id":"<current observation_id>"}
```

Playback continues between tool calls. Use status to read current playback
position or detect completion. Always use the latest returned observation ID.
Ordinary cursor advancement preserves the observation ID, while mutations and
an observed completion or interruption invalidate it.

## Actions and timeline

| Action | Meaning |
| --- | --- |
| `load` | Replace the current source with a validated snapshot and stop at time zero |
| `play` | Play or resume from the cursor; restart the active range after natural completion |
| `pause` | Stop playback at the current cursor |
| `stop` | Stop and return the cursor to the beginning of the active range |
| `seek` | Move the cursor to `position_seconds`, whether playing or stopped |
| `set_range` | Define a playback interval and clear any loop |
| `set_loop` | Repeat a subinterval of the playback range continuously |
| `clear_loop` | Disable the loop and restore the playback range |
| `unload` | Stop playback and release the current source |

Ranges use absolute source timeline seconds, rounded to the nearest sample
frame. The start frame is inclusive and the end frame is exclusive. Seek
positions must be inside the active interval, which is the loop when enabled.
Changing the active interval preserves a cursor inside that interval and
moves an outside cursor to its beginning. If playback was active, it continues
with the new interval. Range and loop audio are loaded into the native player
at exact sample boundaries. Native repeat scheduling is used for loops.

The state includes the source kind, duration, sample rate, channel count,
position, playback range, optional loop range, and a mode of `empty`,
`stopped`, `playing`, `paused`, `completed`, or `interrupted`.
An interrupted mode means the player stopped before expected completion or
stopped while repeating. Position in this case is the last observed cursor.
Reduced-detail MCP mode omits the input path.

Unrecognized arguments, non-finite times, empty intervals, and seeks outside
the active interval return `invalid_job`. An outdated or missing observation
ID returns `stale_observation`. A device error when starting playback returns
`playback_failed` with the current state. These are structured errors. Inspect
that state before retrying. A failed source validation or range preparation
preserves the existing transport. Canceling a load cancels its worker and
staging. A completed load or playback transition persists until the next
transport operation or process shutdown; EOF, Ctrl-C, or stopping the MCP
server closes the player.

## CLI

Run an interactive JSON-lines session:

```sh
audacity-cli transport
```

Send each action on a single line. Begin with:

```jsonl
{"action":"status"}
```

The CLI emits one JSON result per line. Copy `state.observation_id` from
that result to send the same `load`, `set_range`, `set_loop`, and control
requests as above. Per-action failures also emit JSON and keep the session
open. Keep standard input open while playback is running.
