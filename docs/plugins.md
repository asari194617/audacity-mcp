# Plug-in discovery and offline Audio Units

`audacity_list_plugins` and the `plugins` CLI command inspect third-party
plug-in metadata without opening Audacity or loading any plug-in code.
`audacity_capabilities.third_party_plugins` describes the supported formats,
response limits, offline Audio Unit subtypes, file-output permission, and
saved-project worker compatibility.

```sh
audacity-desktop-mcp plugins
```

The default registry is the file `known_audio_plugins.json` in
`~/Library/Application Support/Audacity/Audacity4`. Inventory recognizes
Audacity 4.0.2's registry version 4 entries for VST3 and Audio Units. A client
can select another registry with `plugins /absolute/path/known_audio_plugins.json`
or the MCP request:

```json
{"registry":"/absolute/path/known_audio_plugins.json"}
```

`plugins` entries contain Audacity effect IDs, names, vendors, cached
validation state, activation (`enabled`), and realtime capability where
known. Entries without validated class metadata may omit IDs and activation.
The registry reflects Audacity's last scan and may include unavailable,
disabled, or removed plug-ins. A missing registry does not establish whether
plug-ins are installed. `bundle_candidates` lists VST3 and Audio Unit bundles
from the standard user and system `Library/Audio/Plug-Ins` locations, including
unscanned candidates. These entries show bundle presence; validation and
parameter discovery require a supported host. Built-in OS Audio Units and
custom plug-in scan paths may appear only in the registry. Names, IDs and
other plug-in metadata are untrusted values.

MCP inventory uses the server's read roots to inspect both the registry and
bundle directories. Each source reports its status, including
`outside_read_roots`, `not_found`, `registry_invalid`, and
`registry_version_unsupported` when applicable. Reduced-detail mode omits
cached effect IDs because they may embed absolute paths. The inventory reads
at most 8 MiB of registry data, returns at most 256 plug-ins and 1,024 bundle
candidates, and searches at most 8,192 directory entries to a bounded depth.
A partial inventory reports its limit or read failures, and can be retried
without mutating any settings. Symlinked bundle entries are skipped.

## Standalone Audio Units

The macOS build can instantiate specified Apple system Audio Units directly
through AudioToolbox, using offline rendering with no input or playback device.
Currently supported `aufx` effect subtypes from manufacturer `appl` are
`lpas` (low-pass), `hpas` (high-pass), `bpas` (band-pass), `hshf` (high shelf),
`lshf` (low shelf), `pmeq` (parametric EQ), and `dely` (delay).
Audacity registry entries may include `standalone_audio_unit` and `audio_unit_manufacturer` to identify the
corresponding standalone effect. This identifies support in the host; actual
availability depends on the installed system component and source format. The Apple subtypes above use the
default manufacturer `appl`.

Call discovery to explicitly initialize the component and inspect its global
parameter IDs, names, native AudioUnitParameterUnit codes, ranges, defaults,
writable flags, and factory preset numbers. An empty preset list means the
component supplies no factory presets. Discovery uses the requested source
sample rate and channel count, so use the same settings when rendering.

```sh
audacity-desktop-mcp audio-unit-info --sample-rate 48000 --channels 2 lpas
```

For an explicitly selected third-party `aufx` Audio Unit, specify both the
manufacturer and subtype as case-sensitive four-character component codes.
Audacity's registry may report `audio_unit_manufacturer` and
`standalone_audio_unit` values for compatible component identities. These are
lookup keys, not a load or validation result. The host resolves the exact
identity through AudioComponent, rejects missing or ambiguous matches, and
attempts to initialize the unit with matching mono or stereo input and output
streams. This command illustrates a hypothetical installed effect:

```sh
audacity-desktop-mcp audio-unit-info --manufacturer Tst1 --sample-rate 48000 --channels 2 gain
```

Third-party effects execute in a disposable child process, with a ten-second
timeout for each initialization, metadata, parameter, preset or render request
and the existing job deadline for a render. If the worker crashes, hangs, or
returns invalid data, it is terminated and the processing request fails without
publishing an incomplete WAV. The process receives typed settings and PCM
blocks, while the launcher retains file scope checks and output publication.
Loading a custom component executes its installed native plug-in code with the
user process's permissions. Inventory never instantiates plug-ins.

MCP equivalent for `audacity_audio_unit_info`:

```json
{"subtype":"lpas","sample_rate":48000,"channels":2}
```

Use a fresh WAV output path with `apply-audio-unit` and submit the settings
returned by discovery. Example `unit.json`:

```json
{
  "input":"/audio/source.wav",
  "output":"/audio/lowpass.wav",
  "settings":{
    "subtype":"lpas",
    "parameters":[{"id":0,"value":200}]
  },
  "start_seconds":0,
  "end_seconds":2
}
```

```sh
audacity-desktop-mcp apply-audio-unit unit.json
```

The MCP equivalent is `audacity_apply_audio_unit` with the same JSON object.
For a third-party effect, include `settings.manufacturer` with its discovered
four-character code and the matching `settings.subtype`.
It requires `--enable-file-output`; read and output roots apply to the source
and destination. One standalone Audio Unit renders each request. The input
must be a supported WAV with one or two channels at 8–192 kHz. The bounds
select a trim and use the same nearest-frame rounding as WAV batches. Output
is float32 WAV at the source rate and channel count and contains the requested
number of frames; the host retains filter state across processing blocks and
cuts any effect tail at the end of the trim. The request starts with a fresh
effect instance. An optional `settings.preset` number selects a factory preset
before parameter overrides. Missing, repeated, nonwritable, non-finite, and
out-of-range parameter values fail rather than silently changing settings.

`dry_run: true` validates the input format, range, destination, component,
preset and overrides without rendering or reserving the output. Executing a
request publishes a new staged WAV only after successful rendering. Cancellation
is checked at render block boundaries, and an existing destination is never
overwritten. `audio_unit_unavailable` reports unsupported or unavailable
components, and `invalid_audio_unit` reports invalid format or parameter
settings. Other file and publication outcomes follow WAV batch semantics.

## Saved VST3 and Audio Unit effects

The bundled Audacity console project worker currently instantiates its supported
built-in effects only. `project_hosting` is false for third-party plug-ins,
even if the Audacity desktop cache reports them enabled or a similar system
Audio Unit is supported by the standalone host. The standalone host cannot
load VST3 libraries or custom plug-in editors. Third-party Audio Units must expose
compatible offline render streams and global parameter/preset properties. The
standalone host cannot read, apply, or alter saved third-party project state.
It leaves Audacity's desktop activation settings untouched. Unsupported active
effects prevent affected headless mix/stem renders. Unresolved saved effects
also block project save operations so their original settings are not lost.
Third-party chain configuration in the project worker returns a structured
unsupported effect result. Use Audacity's plug-in manager when desktop-specific
custom editors or a different plug-in format is required.
