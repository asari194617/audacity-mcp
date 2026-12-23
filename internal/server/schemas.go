package server

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/filters"
	"github.com/asari194617/audacity-mcp/internal/projects"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Publish the job constraints in discovery while the engines continue to validate
// individual jobs. Passing these schemas to mcp.AddTool would make the SDK
// reject an entire call when one job has invalid parameters.
func jobSchemas(next mcp.MethodHandler) mcp.MethodHandler {
	schemas := map[string]*jsonschema.Schema{
		"audacity_export_stems":     stemSchema(),
		"audacity_process_batch":    wavBatchSchema(),
		"audacity_process_projects": projectBatchSchema(),
		"audacity_inspect_projects": projectInspectionSchema(),
	}
	return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, request)
		if list, ok := result.(*mcp.ListToolsResult); ok && err == nil {
			for i, tool := range list.Tools {
				if schema := schemas[tool.Name]; schema != nil {
					copy := *tool
					copy.InputSchema = schema
					list.Tools[i] = &copy
				}
			}
		}
		return result, err
	}
}

func schemaFor[T any]() *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err)
	}
	return schema
}

func describeWorkers(schema *jsonschema.Schema, maximum, defaultWorkers int) {
	schema.Minimum = jsonschema.Ptr(0.)
	schema.Maximum = jsonschema.Ptr(float64(maximum))
	schema.Default = []byte(strconv.Itoa(defaultWorkers))
	schema.Description = fmt.Sprintf("Maximum parallel workers, from 1 to %d. Omit or use 0 for the default of %d. Actual concurrency is also capped by available Go CPU parallelism.", maximum, defaultWorkers)
}

func describeBatch(entries *jsonschema.Schema, minimum, maximum int, description string) {
	entries.Type, entries.Types = "array", nil
	entries.MinItems = jsonschema.Ptr(minimum)
	entries.MaxItems = jsonschema.Ptr(maximum)
	entries.Description = description
}

func wavBatchSchema() *jsonschema.Schema {
	schema := schemaFor[audio.Batch]()
	describeWorkers(schema.Properties["workers"], audio.MaxWorkers, audio.DefaultWorkers)
	jobs := schema.Properties["jobs"]
	describeBatch(jobs, audio.MinJobs, audio.MaxJobs, "Independent WAV jobs. Output paths must be unique within the batch.")

	job := jobs.Items.Properties
	job["input"].MinLength = jsonschema.Ptr(1)
	job["input"].Description = "Path to an existing RIFF/WAVE file with 16-, 24-, or 32-bit PCM or 32-bit float audio and 1–8 channels. Use an absolute path for MCP."
	job["output"].MinLength = jsonschema.Ptr(1)
	job["output"].Description = "New .wav path, with a case-insensitive extension. Emits 32-bit float audio at the source sample rate. Use an absolute path for MCP."
	job["start_seconds"].Minimum = jsonschema.Ptr(0.)
	job["start_seconds"].Description = "Trim start in seconds from the source beginning. Omit or use null to begin at zero. Both bounds must be within the source duration and round to frames at least one frame apart, with start before end."
	job["end_seconds"].Minimum = jsonschema.Ptr(0.)
	job["end_seconds"].Description = "Trim end in seconds from the source beginning. Omit or use null to end at the source duration. Bounds are rounded to the nearest frame."
	preview := job["preview"]
	preview.Description = "Write only this interval after effects. Both bounds are in seconds from the trim start and must be within the trimmed clip. The rounded end must be at least one frame after the rounded start. Earlier frames are processed for filter history. Omit or use null for the whole clip."
	preview.Required = []string{"start_seconds", "end_seconds"}
	for _, name := range preview.Required {
		bound := preview.Properties[name]
		bound.Type, bound.Types = "number", nil
	}
	preview.Properties["start_seconds"].Minimum = jsonschema.Ptr(0.)
	preview.Properties["end_seconds"].ExclusiveMinimum = jsonschema.Ptr(0.)
	preview.Properties["start_seconds"].Description = "Inclusive preview start, rounded to the nearest frame."
	preview.Properties["end_seconds"].Description = "Exclusive preview end, rounded to the nearest frame."
	job["effects"].Description = "Apply these effects in order after trimming. Omit or use an empty array for no effects."
	job["effects"].MaxItems = jsonschema.Ptr(audio.MaxEffects)
	describeEffect(job["effects"].Items)
	describeNormalization(job["normalization"])
	return schema
}

func describeNormalization(schema *jsonschema.Schema) {
	schema.Description = "Measure the full trimmed clip after effects, even for previews, and apply a common gain across channels. Silence stays silent. Non-silent clips require measurable integrated loudness in lufs mode."
	schema.Required = []string{"mode", "target"}
	mode := schema.Properties["mode"]
	mode.Enum = []any{audio.NormalizePeak, audio.NormalizeLUFS}
	mode.Description = "peak for sample peak in dBFS, lufs for integrated loudness in LUFS."
	target := schema.Properties["target"]
	target.Type, target.Types = "number", nil
	target.Description = "Requested level in the units selected by mode."
	target.Minimum, target.Maximum = jsonschema.Ptr(float64(audio.MinPeakDBFS)), jsonschema.Ptr(0.)
	schema.If = &jsonschema.Schema{Properties: map[string]*jsonschema.Schema{
		"mode": {Const: jsonschema.Ptr[any](audio.NormalizeLUFS)},
	}}
	schema.Then = &jsonschema.Schema{Properties: map[string]*jsonschema.Schema{
		"target": {Minimum: jsonschema.Ptr(float64(audio.MinTargetLUFS))},
	}}
	ceiling := schema.Properties["peak_ceiling_dbfs"]
	ceiling.Description = "Maximum sample peak in dBFS. Takes precedence over the target. Defaults to 0."
	ceiling.Minimum, ceiling.Maximum = jsonschema.Ptr(float64(audio.MinPeakDBFS)), jsonschema.Ptr(0.)
	ceiling.Default = []byte("0")
}

func describeEffect(schema *jsonschema.Schema) {
	properties := schema.Properties
	properties["type"].Description = "Effect name. Supply the arguments for that effect."
	properties["db"].Description = "Gain in decibels."
	properties["db"].Minimum, properties["db"].Maximum = jsonschema.Ptr(float64(audio.MinAmplifyDB)), jsonschema.Ptr(float64(audio.MaxAmplifyDB))
	properties["cutoff_hz"].Description = "Cutoff frequency in Hz, strictly below Nyquist (half the source sample rate)."
	properties["cutoff_hz"].ExclusiveMinimum = jsonschema.Ptr(0.)
	properties["order"].Description = fmt.Sprintf("Butterworth filter order. Omit or use null for order %d.", filters.DefaultOrder)
	properties["order"].Minimum, properties["order"].Maximum = jsonschema.Ptr(float64(filters.MinOrder)), jsonschema.Ptr(float64(filters.MaxOrder))
	properties["seconds"].Description = "Fade duration in seconds. Omit or use null for the entire trimmed clip. A longer duration is capped at the clip length."
	properties["seconds"].ExclusiveMinimum = jsonschema.Ptr(0.)

	for _, effect := range audio.Effects() {
		variant := &jsonschema.Schema{
			Description: effect.Description,
			Properties:  map[string]*jsonschema.Schema{"type": {Const: jsonschema.Ptr[any](effect.Type)}},
			Required:    append([]string{"type"}, effect.Required...),
		}
		for field := range properties {
			switch {
			case field == "type", slices.Contains(effect.Optional, field):
			case slices.Contains(effect.Required, field):
				variant.Properties[field] = &jsonschema.Schema{Not: &jsonschema.Schema{Type: "null"}}
			default:
				// A null pointer argument has the same meaning as an omitted one.
				variant.Properties[field] = &jsonschema.Schema{Type: "null"}
			}
		}
		properties["type"].Enum = append(properties["type"].Enum, effect.Type)
		schema.OneOf = append(schema.OneOf, variant)
	}
}

const projectInputDescription = "Path to an existing .aup3 or .aup4 file, with a case-insensitive extension. Use an absolute path for MCP."
const recoveryDescription = "Use autosave content when present in the snapshot. Defaults to false, which opens the last saved project."

func projectInspectionSchema() *jsonschema.Schema {
	schema := schemaFor[ProjectInspection]()
	describeWorkers(schema.Properties["workers"], projects.MaxWorkers, projects.DefaultWorkers)
	inputs := schema.Properties["inputs"]
	describeBatch(inputs, projects.MinJobs, projects.MaxJobs, "Projects to inspect. Results include the audio track indices used for edits.")
	inputs.Items.Description = projectInputDescription
	schema.Properties["recover_autosave"].Description = recoveryDescription
	return schema
}

func projectBatchSchema() *jsonschema.Schema {
	schema := schemaFor[projects.Batch]()
	describeWorkers(schema.Properties["workers"], projects.MaxWorkers, projects.DefaultWorkers)
	jobs := schema.Properties["jobs"]
	describeBatch(jobs, projects.MinJobs, projects.MaxJobs, "Independent project jobs. Use a unique new path for each output, distinct from every input project.")

	job := jobs.Items
	job.Properties["input"].Description = projectInputDescription + " Omit when creating a new project."
	creation := job.Properties["create_sample_rate"]
	creation.Minimum, creation.Maximum = jsonschema.Ptr(float64(projects.MinProjectRate)), jsonschema.Ptr(float64(projects.MaxProjectRate))
	creation.Description = "Create an empty project at this integer sample rate in Hz. Omit input and recover_autosave."
	job.OneOf = []*jsonschema.Schema{
		{Required: []string{"input"}, Properties: map[string]*jsonschema.Schema{
			"input": {MinLength: jsonschema.Ptr(1)}, "create_sample_rate": {Type: "null"},
		}},
		{Required: []string{"create_sample_rate"}, Properties: map[string]*jsonschema.Schema{
			"create_sample_rate": {Type: "integer"}, "input": {MaxLength: jsonschema.Ptr(0)},
			"recover_autosave": {Const: jsonschema.Ptr[any](false)},
		}},
	}
	imports := job.Properties["imports"]
	imports.Description = "Import mono or stereo audio as clips in order before applying edits. A nonempty list requires an output."
	imports.MaxItems = jsonschema.Ptr(projects.MaxImports)
	fields := imports.Items.Properties
	fields["input"].Description = "Path to the audio file. Use an absolute path for MCP."
	fields["input"].MinLength = jsonschema.Ptr(1)
	fields["track"].Description = "Zero-based audio track index after previous imports. Omit for a new track."
	fields["track"].Minimum = jsonschema.Ptr(0.)
	fields["start_seconds"].Description = "Nonnegative timeline position in seconds, snapped to the nearest sample. Defaults to zero. Existing clips may not overlap."
	fields["start_seconds"].Minimum, fields["start_seconds"].Maximum = jsonschema.Ptr(0.), jsonschema.Ptr(float64(projects.MaxImportStartSeconds))
	fields["name"].Description = "Clip name and name for a newly created track. Defaults to the audio file basename without extension."
	fields["name"].MaxLength = jsonschema.Ptr(projects.MaxTrackNameBytes)
	job.Properties["output_project"].Description = "New .aup4 path, with a case-insensitive extension. Omit or use an empty string to skip saving. Use an absolute path for MCP."
	job.Properties["output_wav"].Description = "New .wav path, with a case-insensitive extension. Exports the mixed project as 16-bit PCM at the project rate. Omit or use an empty string to skip export. Use an absolute path for MCP."
	job.Properties["recover_autosave"].Description = recoveryDescription
	edits := job.Properties["edits"]
	edits.Description = "Apply audio track edits in order. A nonempty list requires output_project or output_wav. With both outputs omitted, the job inspects the project."
	edits.MaxItems = jsonschema.Ptr(projects.MaxEdits)
	job.If = &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
		{Required: []string{"edits"}, Properties: map[string]*jsonschema.Schema{"edits": {Type: "array", MinItems: jsonschema.Ptr(1)}}},
		{Required: []string{"imports"}, Properties: map[string]*jsonschema.Schema{"imports": {Type: "array", MinItems: jsonschema.Ptr(1)}}},
		{Required: []string{"create_sample_rate"}, Properties: map[string]*jsonschema.Schema{"create_sample_rate": {Type: "integer"}}},
	}}
	job.Then = &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
		{Required: []string{"output_project"}, Properties: map[string]*jsonschema.Schema{"output_project": {MinLength: jsonschema.Ptr(1)}}},
		{Required: []string{"output_wav"}, Properties: map[string]*jsonschema.Schema{"output_wav": {MinLength: jsonschema.Ptr(1)}}},
	}}
	describeProjectEdit(edits.Items)
	return schema
}

func describeProjectEdit(edit *jsonschema.Schema) {
	fields := edit.Properties
	fields["track"].Type, fields["track"].Types = "integer", nil
	fields["track"].Minimum = jsonschema.Ptr(0.)
	fields["track"].Description = "Zero-based index among the source project's audio tracks, excluding labels and other track types. Use audacity_inspect_projects to look up indices."
	fields["name"].Description = fmt.Sprintf("New track name. Must be nonblank, at most %d UTF-8 bytes, and contain no NUL characters.", projects.MaxTrackNameBytes)
	fields["name"].MinLength, fields["name"].MaxLength = jsonschema.Ptr(1), jsonschema.Ptr(projects.MaxTrackNameBytes)
	fields["gain_db"].Description = "Absolute track gain in decibels."
	fields["gain_db"].Minimum, fields["gain_db"].Maximum = jsonschema.Ptr(float64(projects.MinGainDB)), jsonschema.Ptr(float64(projects.MaxGainDB))
	fields["pan"].Description = "Absolute stereo pan. -1 is left, 0 is centered, and 1 is right."
	fields["pan"].Minimum, fields["pan"].Maximum = jsonschema.Ptr(float64(projects.MinPan)), jsonschema.Ptr(float64(projects.MaxPan))
	fields["mute"].Description = "Set the track mute state. Use false to unmute."
	fields["split_at_seconds"].Description = "Time in seconds on the project timeline. The point must be inside a clip on the selected audio track."
	fields["split_at_seconds"].Minimum = jsonschema.Ptr(0.)
	edit.Description = "Supply a track index and at least one non-null operation."
	for _, field := range edit.PropertyOrder {
		if field != "track" {
			edit.AnyOf = append(edit.AnyOf, &jsonschema.Schema{
				Required:   []string{field},
				Properties: map[string]*jsonschema.Schema{field: {Not: &jsonschema.Schema{Type: "null"}}},
			})
		}
	}
}
