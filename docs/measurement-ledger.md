# Resumable measurement ledger

Use a ledger to track a stepped-frequency experiment across sessions. Each
planned point has a stable `measurement_id`, a `target_frequency_hz`, and
optional metadata such as the test condition and repetition. Captures belong
to that point and each retake has its own `attempt_id`.

## Initialize a run

Put the plan in `plan.json` and create a dedicated ledger directory. Version
1 supports up to 50,000 points and a plan file up to 16 MiB. Each point can occupy up to 64 KiB of compact JSON.

```json
{
  "version": 1,
  "points": [
    {
      "measurement_id": "low-drive-1000-r1",
      "target_frequency_hz": 1000,
      "metadata": {"condition": "low drive", "repetition": 1}
    },
    {
      "measurement_id": "low-drive-1100-r1",
      "target_frequency_hz": 1100,
      "metadata": {"condition": "low drive", "repetition": 1}
    }
  ]
}
```

```sh
mkdir ./ledger
audacity-cli measurement-ledger init ./ledger plan.json
```

Keep the ledger directory together. Initialization publishes its own copy
of the plan. Repeating initialization with the same plan preserves work
already in the ledger.

## Record an attempt

Capture a WAV with [headless recording](headless-recording.md) or your own
instrument. Prepare an attempt document referring to the finished recording.
`captured_at` is an RFC 3339 timestamp. The tool copies the WAV into the ledger
and returns its snapshot filename in `wav`. Relative input paths in the CLI
are resolved from the current working directory.

```json
{
  "measurement_id": "low-drive-1000-r1",
  "attempt_id": "capture-001",
  "captured_at": "2026-12-25T04:20:00Z",
  "wav_path": "take-001.wav",
  "readings": {
    "actual_frequency": {"value": 1004.2, "unit": "Hz"},
    "drive_voltage": {"value": 0.8, "unit": "V"},
    "current": {"value": 2.7, "unit": "mA"}
  },
  "analysis": {
    "status": "flagged",
    "reasons": ["clipping"]
  }
}
```

```sh
audacity-cli measurement-ledger add ./ledger attempt.json
```

`add` also accepts a JSON document on standard input. To import readings,
supply `readings_path` in place of `readings`. A `.json` source uses the same
name-to-value-and-unit object as the inline example. A `.csv` source contains
readings for one attempt with a `name,value,unit` header.

```csv
name,value,unit
actual_frequency,1.0042,kHz
drive_voltage,0.8,V
current,2.7,mA
```

The ledger preserves instrument units as supplied. Use `actual_frequency`
for the independent instrument reading so the CSV export also includes its
value and unit in dedicated columns. `target_frequency_hz` always comes from
the plan.

Use `analysis.status` of `passed`, `flagged`, or `failed`. Flagged and failed
attempts require at least one reason. An attempt with a WAV and no analysis
is `unreviewed`. If capture failed before a WAV was available, use `failed`
with a reason and omit `wav_path`.

Attach structured analyzer output directly as `analysis.result` or supply
`analysis_path` with a JSON object. For example, save the JSON output of
`measure-frequency` to `frequency-result.json` and set `analysis_path` to that
file. Set `analysis.status` and `analysis.reasons` from your acceptance criteria.
The complete analyzer result remains available in attempt history. An analyzer
file can occupy up to 8 MiB before parsing. A stored attempt, including its
analysis and readings, can occupy up to 4 MiB of compact JSON.

You can add the capture before analysis is ready. To review an `unreviewed`
attempt later, supply the same `measurement_id` and `attempt_id` with the final
analysis in a review document. The review keeps the original timestamp and
instrument readings.

```json
{
  "measurement_id": "low-drive-1000-r1",
  "attempt_id": "capture-002",
  "analysis": {"status": "passed"},
  "analysis_path": "frequency-result.json"
}
```

```sh
audacity-cli measurement-ledger review ./ledger review.json
```

The review becomes part of the existing attempt. Replaying the same review
reuses that analysis and WAV snapshot.

## Resume, retake, and export

```sh
audacity-cli measurement-ledger pending ./ledger
audacity-cli measurement-ledger history ./ledger low-drive-1000-r1
audacity-cli measurement-ledger export ./ledger summary.csv
```

`pending` lists missing, unreviewed, flagged, and failed points in plan order.
The latest capture determines a point's status. Capture timestamps determine
order, with attempt ID breaking ties lexically. `history` shows all attempts
for a point, newest first. `export` writes a new CSV with one row per planned
point. It includes the latest capture, total attempt count, metadata,
instrument readings, and analysis reasons. Metadata, readings, and reasons
are also available as JSON fields in the CSV.

After an interrupted request, replay the same attempt document and ID. A
completed request returns its existing attempt, even if its source WAV or
import files have since moved. A retake uses the same `measurement_id` with a
new `attempt_id`, leaving earlier WAVs and statuses available in history.
The WAV snapshot is synced before the attempt entry is published. A sudden
process stop can leave a snapshot without an attempt entry. The ledger ignores
these unreferenced files when finding remaining work.

## MCP

Use absolute paths. The MCP server exposes `audacity_measurement_ledger_pending`
and `audacity_measurement_ledger_history` for inspection. Both accept `directory`,
`offset`, and `limit`. History also takes `measurement_id`. Use `next_offset`
to continue listing results in `structuredContent`. The default page size is
25 and the maximum is 100. Large analyzer results can shorten a page.

With `--enable-file-output`, use these tools to write a ledger or summary.

| Tool | Arguments |
| --- | --- |
| `audacity_init_measurement_ledger` | `directory` and `plan_path` |
| `audacity_add_measurement_attempt` | `directory` and the fields from the attempt document |
| `audacity_review_measurement_attempt` | `directory` and the fields from the review document |
| `audacity_export_measurement_ledger` | `directory` and the new CSV `output` path |

When filesystem roots are configured, give the ledger directory both read and
output access to add and inspect attempts. Plan, WAV, and import files need
read access. The summary destination needs output access. Discover availability
under `measurement_ledger` in `audacity_capabilities`. Reduced-detail mode hides
these tools because results include caller-supplied metadata and filenames.
