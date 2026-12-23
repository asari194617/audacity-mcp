# Headless realtime effect chains

The saved-project worker can inspect and edit Audacity 4's supported built-in
realtime effects on audio tracks and the master chain. This uses the same
native effect factories and export mixer as existing project rendering.
`audacity_capabilities` reports the worker's `realtime_effects` feature.

## Discover native effects

For builds exposing the read-only `audacity_list_project_realtime_effects`
tool, call it with an empty argument object or run
`audacity-cli project-effects`. Neither requires a project, file-output
permission or Accessibility access. The configured native
worker discovers its supported factories directly from the factory registry
used by project editing. Each entry includes the native ID and name, track and
master eligibility, and native parameter names, types, serialized factory
defaults and inclusive ranges. Units are included for controls with known
units. Use the ID and exact parameter names in the `realtime_effect` edit
below. Values must be strings containing decimal numbers, including `"0"`
and `"1"` for boolean settings. Parameter names match serialized settings
(for example, `Link_Sliders`).

The abbreviated example below shows one factory and one of its parameters.

```json
{
  "available": true,
  "effects": [{
    "id": "Effect_Audacity_Audacity_Bass and Treble_Built-in Effect: Bass and Treble",
    "name": "Bass and Treble",
    "track": true,
    "master": true,
    "parameters": [{
      "name": "Gain",
      "type": "number",
      "default": "0",
      "minimum": -30,
      "maximum": 30,
      "unit": "dB"
    }]
  }]
}
```

Check `projects.worker.features` in `audacity_capabilities` for
`realtime_effect_catalog`. An absent worker, an older worker without discovery
support or a failed probe returns `available: false`, an empty `effects` list
and a structured `reason` and `setup_hint`. Older compatible workers retain
their existing effect editing capabilities. Treat returned native IDs and
parameter names as literal metadata and use the normal project edit validation
for actual changes.

This catalog describes the project worker. For standalone WAV effects, use
`audacity_list_effects` or `audacity-cli effects`. For installed VST3 and
Audio Unit inventory and standalone Audio Unit parameter discovery, see
[plug-ins](plugins.md).

## Inspect

Use `include_realtime_effects: true` on `audacity_inspect_projects` or a job in
`audacity_process_projects` / the `projects` CLI manifest.

```json
{"inputs":["/audio/source.aup4"],"include_realtime_effects":true}
```

The response includes `master_realtime_effects` and a `realtime_effects`
object on each inspected audio track. Each chain has an `active` flag and an
ordered `effects` array. Each item includes the stable native plugin `id`,
zero-based `index`, `enabled` flag, `available` flag, and native `parameters`
when available. Plugin IDs and parameter text originate from the project and
should be treated as untrusted data. Multiple instances of the same plugin
share its native ID, so use the chain index to distinguish them. Indices are
resolved against the chain after all preceding edits. The worker returns up
to 128 effects across the master and track chains, master first, and marks
any partially described chain `truncated`.

## Edit

Use one `realtime_effect` operation per ordered project edit. Select an audio
track with `track`, or set `master: true` inside `realtime_effect` and omit
`track`. The following manifest adds a track effect and a master effect,
configures the track effect, bypasses it, and saves to a new AUP4 file.

```json
{
  "jobs": [{
    "input": "/audio/source.aup4",
    "output_project": "/audio/edited.aup4",
    "output_wav": "/audio/mixed.wav",
    "include_realtime_effects": true,
    "edits": [
      {"track":0,"realtime_effect":{"action":"add","effect_id":"Effect_Audacity_Audacity_Bass and Treble_Built-in Effect: Bass and Treble","parameters":{"Gain":"-3"}}},
      {"realtime_effect":{"master":true,"action":"add","effect_id":"Effect_Audacity_Audacity_Reverb_Built-in Effect: Reverb","enabled":false}},
      {"track":0,"realtime_effect":{"action":"configure","index":0,"parameters":{"Gain":"-6"}}},
      {"track":0,"realtime_effect":{"action":"enable","index":0,"enabled":false}}
    ]
  }]
}
```

Call `audacity_process_projects` with this manifest, or pass it to
`audacity-cli projects manifest.json`. Both use the existing output and
filesystem permissions. Existing output files are protected. Add
`"dry_run": true` to apply the edits to a private inspection snapshot and
check the requested outputs without publishing them.

| Action | Arguments and behavior |
| --- | --- |
| `add` | `effect_id`, optional `parameters`, optional `enabled`. Appends a native instance using its factory defaults for unspecified settings. |
| `configure` | `index`, `parameters`. Updates the selected instance's named parameters. |
| `enable` | `index`, `enabled`. Enables or bypasses the selected instance. |
| `remove` | `index`. Removes the selected instance. |
| `move` | `index`, `to_index`. Moves an instance to its final zero-based position in the chain. |
| `chain_enable` | `enabled`. Enables or bypasses the whole chain without changing individual instances. |

The index-based operations accept an optional `effect_id` to verify that the
selected index still refers to the expected plugin type. `parameters` is a map
of native parameter names to strings containing decimal numbers, or `0` and
`1` for boolean settings. Unspecified parameters retain their current values.
The worker validates names and the supported Audacity effect's native ranges
and settings before committing output. Discover factory parameter names and
defaults through the catalog, or inspect an existing instance to obtain its
current values. The current worker supports
the following factory IDs:

- `Effect_Audacity_Audacity_Bass and Treble_Built-in Effect: Bass and Treble`
- `Effect_Audacity_Audacity_Compressor_Built-in Effect: Compressor`
- `Effect_Audacity_Audacity_Limiter_Built-in Effect: Limiter`
- `Effect_Audacity_Audacity_Reverb_Built-in Effect: Reverb`

The track chain precedes track mixing and the master chain runs on the mix,
using native Audacity processing. Bypassed effects retain their saved settings.
The existing stem export semantics and WAV export duration behavior apply.

## Errors and unsupported effects

`invalid_realtime_effect_edit` denotes an out-of-range index, unmet ID guard,
or invalid parameter; `unsupported_realtime_effect` indicates a plugin
unavailable in the headless runtime. Both include the rejected zero-based
`edit_index`. A failed edit leaves the source unchanged and publishes no
artifacts. Retry with the corrected manifest. A legacy worker cannot
acknowledge the feature, so the coordinator rejects realtime effect operations
before publishing any staged files. Update the worker to use these operations.

Unavailable third-party effects remain visible in inspection by native ID,
without parameters. The worker refuses to alter an unsupported individual
instance. The existing save eligibility rule prevents serializing a project
that contains unresolved effects, because Audacity's unresolved effect state
cannot preserve its original parameters. Audio export remains possible when
unavailable effects are bypassed or otherwise outside the exported mix.
