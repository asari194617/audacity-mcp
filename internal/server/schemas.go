package server

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/asari194617/audacity-tools/internal/timeline"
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
	describeBatch(jobs, audio.MinJobs, audio.MaxJobs, "Independent audio jobs. Output paths must be unique within the batch.")

	job := jobs.Items.Properties
	job["input"].Description = "Path to RIFF/WAVE PCM16, PCM24, PCM32 or float32, or MP3, FLAC, Ogg Vorbis/Opus, AAC or M4A when the required codec is available. Processing supports 1–8 channels. Use an absolute path for MCP. Supply either input or generator."
	describeGenerator(jobs.Items)
	job["output"].MinLength = jsonschema.Ptr(1)
	job["output"].Description = "New audio path with a case-insensitive .wav, .mp3, .flac, .ogg, .oga, .opus, .aac or .m4a extension. WAV defaults to 32-bit float audio; other formats use an available FFmpeg encoder. Use export to configure the format, channels, sample rate and metadata. Use an absolute path for MCP."
	job["start_seconds"].Minimum = jsonschema.Ptr(0.)
	job["start_seconds"].Description = "Trim start in seconds from the source beginning. Omit or use null to begin at zero. Both bounds must be within the source duration and round to frames at least one frame apart, with start before end."
	job["end_seconds"].Minimum = jsonschema.Ptr(0.)
	job["end_seconds"].Description = "Trim end in seconds from the source beginning. Omit or use null to end at the source duration. Bounds are rounded to the nearest frame."
	preview := job["preview"]
	preview.Description = "Write only this interval after effects. Both bounds are in seconds from the edited timeline start and must be within the edited clip. The rounded end must be at least one frame after the rounded start. Earlier frames are processed for filter history. Omit or use null for the whole clip."
	preview.Required = []string{"start_seconds", "end_seconds"}
	for _, name := range preview.Required {
		bound := preview.Properties[name]
		bound.Type, bound.Types = "number", nil
	}
	preview.Properties["start_seconds"].Minimum = jsonschema.Ptr(0.)
	preview.Properties["end_seconds"].ExclusiveMinimum = jsonschema.Ptr(0.)
	preview.Properties["start_seconds"].Description = "Inclusive preview start, rounded to the nearest frame."
	preview.Properties["end_seconds"].Description = "Exclusive preview end, rounded to the nearest frame."
	rangeEdits := job["range_edits"]
	rangeEdits.Description = "Ordered edits on the current timeline, after trimming and before effects."
	rangeEdits.MaxItems = jsonschema.Ptr(timeline.MaxEdits)
	describeRangeEdit(rangeEdits.Items)
	job["effects"].Description = "Apply these effects in order after trimming and range edits. Optional effect bounds are relative to the edited timeline start. Omit or use an empty array for no effects."
	job["effects"].MaxItems = jsonschema.Ptr(audio.MaxEffects)
	describeEffect(job["effects"].Items)
	describeNormalization(job["normalization"])
	describeExport(job["export"], "Configure the rendered selection after effects, normalization and preview. Defaults to float32 WAV.")
	return schema
}

func describeExport(schema *jsonschema.Schema, description string) {
	schema.Description = description
	encodings := schema.Properties["encoding"]
	for _, encoding := range audio.ExportFormats().Encodings {
		encodings.Enum = append(encodings.Enum, encoding)
	}
	format := audio.ExportFormats()
	rate := schema.Properties["sample_rate"]
	rate.Minimum, rate.Maximum = jsonschema.Ptr(0.), jsonschema.Ptr(float64(format.MaxSampleRate))
	channels := schema.Properties["channels"]
	channels.Minimum, channels.Maximum = jsonschema.Ptr(0.), jsonschema.Ptr(float64(format.MaxChannels))
	for _, key := range []string{"start_seconds", "end_seconds"} {
		schema.Properties[key].Minimum = jsonschema.Ptr(0.)
	}
}

func describeRangeEdit(schema *jsonschema.Schema) {
	fields := schema.Properties
	for _, name := range timeline.Types() {
		fields["type"].Enum = append(fields["type"].Enum, name)
	}
	for _, name := range []string{"start_seconds", "end_seconds", "at_seconds", "duration_seconds"} {
		fields[name].Minimum = jsonschema.Ptr(0.)
	}
	fields["duration_seconds"].ExclusiveMinimum = jsonschema.Ptr(0.)
	for _, kind := range timeline.Types() {
		required := []string{"start_seconds", "end_seconds"}
		switch kind {
		case timeline.InsertSilence:
			required = []string{"at_seconds", "duration_seconds"}
		case timeline.CopyFromRange, timeline.CutAndPaste:
			required = append(required, "at_seconds")
		}
		variant := &jsonschema.Schema{
			Properties: map[string]*jsonschema.Schema{"type": {Const: jsonschema.Ptr[any](kind)}},
			Required:   append([]string{"type"}, required...),
		}
		for _, field := range []string{"start_seconds", "end_seconds", "at_seconds", "duration_seconds"} {
			if slices.Contains(required, field) {
				variant.Properties[field] = &jsonschema.Schema{Not: &jsonschema.Schema{Type: "null"}}
			} else {
				variant.Properties[field] = &jsonschema.Schema{Type: "null"}
			}
		}
		if fields["source_track"] != nil && kind != timeline.CopyFromRange {
			variant.Properties["source_track"] = &jsonschema.Schema{Type: "null"}
		}
		if fields["sync_label_tracks"] != nil && (kind == timeline.SplitDelete || kind == timeline.Silence) {
			variant.Properties["sync_label_tracks"] = &jsonschema.Schema{MaxItems: jsonschema.Ptr(0)}
		}
		schema.OneOf = append(schema.OneOf, variant)
	}
}

func describeNormalization(schema *jsonschema.Schema) {
	schema.Description = "Measure the full edited clip after effects, even for previews, and apply a common gain across channels. Silence stays silent. Non-silent clips require measurable integrated loudness in lufs mode."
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
	for _, effect := range audio.Effects() {
		variant := &jsonschema.Schema{
			Description: effect.Description,
			Properties:  map[string]*jsonschema.Schema{"type": {Const: jsonschema.Ptr[any](effect.Type)}},
			Required:    append([]string{"type"}, effect.Required...),
		}
		for field := range properties {
			if field != "type" {
				// A null pointer argument has the same meaning as an omitted one.
				variant.Properties[field] = &jsonschema.Schema{Type: "null"}
			}
		}
		for _, parameter := range effect.Parameters {
			if properties[parameter.Name].Description == "" {
				properties[parameter.Name].Description = parameter.Description
			}
			field := &jsonschema.Schema{
				Description:      parameter.Description,
				Minimum:          parameter.Minimum,
				ExclusiveMinimum: parameter.ExclusiveMinimum,
				Maximum:          parameter.Maximum,
			}
			if parameter.Required {
				field.Type = parameter.Type
			} else {
				field.Types = []string{parameter.Type, "null"}
			}
			if parameter.Default != nil {
				field.Default = []byte(strconv.FormatFloat(*parameter.Default, 'f', -1, 64))
			}
			variant.Properties[parameter.Name] = field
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
	describeLabelInspection(schema)
	return schema
}

func describeLabelInspection(schema *jsonschema.Schema) {
	for _, name := range []string{"label_track", "label_offset"} {
		field := schema.Properties[name]
		field.Minimum, field.Maximum = jsonschema.Ptr(0.), jsonschema.Ptr(float64(math.MaxInt32))
	}
	limit := schema.Properties["label_limit"]
	limit.Minimum, limit.Maximum = jsonschema.Ptr(1.), jsonschema.Ptr(float64(projects.MaxLabelInspectionRecords))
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
	job.Properties["output_wav"].Description = "New .wav path, with a case-insensitive extension. Defaults to a mix in 16-bit PCM at the project rate. Use export to customize. Omit or use an empty string to skip export. Use an absolute path for MCP."
	job.Properties["recover_autosave"].Description = recoveryDescription
	edits := job.Properties["edits"]
	edits.Description = "Apply audio track edits in order. A nonempty list requires output_project, output_wav or output_audio. With all outputs omitted, the job inspects the project."
	edits.MaxItems = jsonschema.Ptr(projects.MaxEdits)
	job.If = &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
		{Required: []string{"edits"}, Properties: map[string]*jsonschema.Schema{"edits": {Type: "array", MinItems: jsonschema.Ptr(1)}}},
		{Required: []string{"imports"}, Properties: map[string]*jsonschema.Schema{"imports": {Type: "array", MinItems: jsonschema.Ptr(1)}}},
	}}
	requireOutput := func(names ...string) *jsonschema.Schema {
		condition := &jsonschema.Schema{}
		for _, name := range names {
			condition.AnyOf = append(condition.AnyOf, &jsonschema.Schema{
				Required: []string{name}, Properties: map[string]*jsonschema.Schema{name: {MinLength: jsonschema.Ptr(1)}},
			})
		}
		return condition
	}
	job.Then = requireOutput("output_project", "output_wav", "output_audio")
	// A new project may also contain only labels.
	job.AllOf = append(job.AllOf, &jsonschema.Schema{
		If:   &jsonschema.Schema{Required: []string{"create_sample_rate"}, Properties: map[string]*jsonschema.Schema{"create_sample_rate": {Type: "integer"}}},
		Then: requireOutput("output_project", "output_wav", "output_audio", "output_labels"),
	}, &jsonschema.Schema{
		If:   &jsonschema.Schema{Required: []string{"label_edits"}, Properties: map[string]*jsonschema.Schema{"label_edits": {Type: "array", MinItems: jsonschema.Ptr(1)}}},
		Then: requireOutput("output_project", "output_labels"),
	})
	describeProjectEdit(edits.Items)
	describeExport(job.Properties["export"], "Configure project mix export, including the timeline interval. Requires output_wav or output_audio and a compatible worker. Defaults to PCM16 WAV.")
	labelEdits := job.Properties["label_edits"]
	labelEdits.MaxItems = jsonschema.Ptr(projects.MaxLabelEdits)
	labelFields := labelEdits.Items.Properties
	labelFields["operation"].Enum = []any{"create_track", "rename_track", "delete_track", "add_label", "update_label", "delete_label", "import_labels"}
	for _, field := range []string{"track", "label_index", "start_seconds", "end_seconds"} {
		labelFields[field].Minimum = jsonschema.Ptr(0.)
	}
	labelFields["text"].MaxLength = jsonschema.Ptr(projects.MaxLabelTextBytes)
	labelFields["name"].MaxLength = jsonschema.Ptr(projects.MaxTrackNameBytes)
	job.Properties["export_label_track"].Minimum = jsonschema.Ptr(0.)
	describeLabelInspection(job)
	return schema
}

func describeProjectEdit(edit *jsonschema.Schema) {
	fields := edit.Properties
	fields["track"].Type, fields["track"].Types = "", []string{"integer", "null"}
	edit.Required = nil
	fields["realtime_effect"].Properties["action"].Enum = []any{"add", "remove", "move", "enable", "configure", "chain_enable"}
	fields["track"].Minimum = jsonschema.Ptr(0.)
	fields["track"].Description = "Zero-based index among the audio tracks immediately before this edit, excluding labels and other track types. Use audacity_inspect_projects to look up initial indices."
	fields["name"].Description = fmt.Sprintf("New track name. Must be nonblank, at most %d UTF-8 bytes, and contain no NUL characters.", projects.MaxTrackNameBytes)
	fields["name"].MinLength, fields["name"].MaxLength = jsonschema.Ptr(1), jsonschema.Ptr(projects.MaxTrackNameBytes)
	fields["gain_db"].Description = "Absolute track gain in decibels."
	fields["gain_db"].Minimum, fields["gain_db"].Maximum = jsonschema.Ptr(float64(projects.MinGainDB)), jsonschema.Ptr(float64(projects.MaxGainDB))
	fields["pan"].Description = "Absolute stereo pan. -1 is left, 0 is centered, and 1 is right."
	fields["pan"].Minimum, fields["pan"].Maximum = jsonschema.Ptr(float64(projects.MinPan)), jsonschema.Ptr(float64(projects.MaxPan))
	fields["mute"].Description = "Set the track mute state. Use false to unmute."
	fields["solo"].Description = "Set the track solo state. When any track is soloed, mix export includes soloed tracks regardless of mute."
	fields["create_channels"].Description = "Append a new empty audio track with 1 or 2 channels. Omit track; optional name, gain, pan, mute and solo set the initial properties."
	fields["create_channels"].Enum = []any{1, 2}
	fields["delete"].Description = "Delete the selected track. Use true in a separate edit."
	fields["duplicate"].Description = "Duplicate the selected track immediately after it, including its clips and settings. Use true in a separate edit."
	fields["move_to"].Description = "Reorder the selected track to this zero-based audio track position. Use in a separate edit."
	fields["move_to"].Minimum, fields["move_to"].Maximum = jsonschema.Ptr(0.), jsonschema.Ptr(float64(1<<31-1))
	fields["split_at_seconds"].Description = "Time in seconds on the project timeline. The point must be inside a clip on the selected audio track."
	fields["split_at_seconds"].Minimum = jsonschema.Ptr(0.)
	fields["range_edit"].Description = "Apply one timeline edit to the selected wave track and optionally additional tracks, separately from other edits."
	describeRangeEdit(fields["range_edit"])
	fields["range_edit"].Properties["additional_tracks"].MaxItems = jsonschema.Ptr(projects.MaxEdits - 1)
	fields["range_edit"].Properties["additional_tracks"].Items.Minimum = jsonschema.Ptr(0.)
	fields["range_edit"].Properties["source_track"].Minimum = jsonschema.Ptr(0.)
	labelTracks := fields["range_edit"].Properties["sync_label_tracks"]
	labelTracks.MaxItems = jsonschema.Ptr(projects.MaxEdits)
	labelTracks.UniqueItems = true
	labelTracks.Items.Type, labelTracks.Items.Types = "integer", nil
	labelTracks.Items.Minimum = jsonschema.Ptr(0.)
	labelTracks.Items.Maximum = jsonschema.Ptr(float64(1<<31 - 1))
	rangeOnly := &jsonschema.Schema{Properties: map[string]*jsonschema.Schema{
		"track":     {Type: "integer"},
		"delete":    {Const: jsonschema.Ptr[any](false)},
		"duplicate": {Const: jsonschema.Ptr[any](false)},
	}, Required: []string{"track"}}
	for _, name := range []string{"name", "gain_db", "pan", "mute", "solo", "split_at_seconds", "create_channels", "move_to", "realtime_effect", "clip_edit", "clip_pitch", "envelope_edit"} {
		rangeOnly.Properties[name] = &jsonschema.Schema{Type: "null"}
	}
	edit.AllOf = append(edit.AllOf, &jsonschema.Schema{
		If:   &jsonschema.Schema{Required: []string{"range_edit"}, Properties: map[string]*jsonschema.Schema{"range_edit": {Type: "object"}}},
		Then: rangeOnly,
	})
	describeClipPitch(fields["clip_pitch"])
	describeEnvelopeEdit(fields["envelope_edit"])
	clipEdit := fields["clip_edit"]
	clip := clipEdit.Properties
	clip["operation"].Enum = []any{"move", "trim", "duplicate", "join", "delete", "group", "ungroup", "rename"}
	clip["name"].MaxLength = jsonschema.Ptr(projects.MaxClipNameBytes)
	clip["name"].Description = fmt.Sprintf("New name for rename. May be empty. At most %d UTF-8 bytes and no NUL characters.", projects.MaxClipNameBytes)
	rename := &jsonschema.Schema{Required: []string{"name"}, Properties: map[string]*jsonschema.Schema{
		"name": {Type: "string"},
	}}
	for _, field := range []string{"destination_track", "start_seconds", "end_seconds", "last_index", "overlap", "members"} {
		rename.Properties[field] = &jsonschema.Schema{Type: "null"}
	}
	clipEdit.AllOf = append(clipEdit.AllOf, &jsonschema.Schema{
		If: &jsonschema.Schema{Required: []string{"operation"}, Properties: map[string]*jsonschema.Schema{
			"operation": {Const: jsonschema.Ptr[any]("rename")},
		}},
		Then: rename,
		Else: &jsonschema.Schema{Properties: map[string]*jsonschema.Schema{"name": {Type: "null"}}},
	})
	clip["overlap"].Enum = []any{"reject", "replace"}
	for _, field := range []string{"index", "last_index", "destination_track", "start_seconds", "end_seconds"} {
		clip[field].Minimum = jsonschema.Ptr(0.)
	}
	clip["members"].MaxItems = jsonschema.Ptr(projects.MaxClipGroupMembers - 1)
	edit.Description = "Apply one lifecycle or realtime effect operation, or one or more track properties and a clip operation. Indices are resolved after preceding edits. Omit track for create_channels and master realtime effects."
	edit.If = &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
		{Required: []string{"create_channels"}, Properties: map[string]*jsonschema.Schema{"create_channels": {Not: &jsonschema.Schema{Type: "null"}}}},
		{Required: []string{"realtime_effect"}, Properties: map[string]*jsonschema.Schema{"realtime_effect": {Type: "object", Required: []string{"master"}, Properties: map[string]*jsonschema.Schema{"master": {Const: jsonschema.Ptr[any](true)}}}}},
	}}
	edit.Then = &jsonschema.Schema{Not: &jsonschema.Schema{Required: []string{"track"}}}
	edit.Else = &jsonschema.Schema{Required: []string{"track"}, Properties: map[string]*jsonschema.Schema{"track": {Type: "integer"}}}
	for _, field := range edit.PropertyOrder {
		if field != "track" {
			operation := &jsonschema.Schema{Not: &jsonschema.Schema{Type: "null"}}
			if field == "delete" || field == "duplicate" {
				operation = &jsonschema.Schema{Const: jsonschema.Ptr[any](true)}
			}
			edit.AnyOf = append(edit.AnyOf, &jsonschema.Schema{
				Required:   []string{field},
				Properties: map[string]*jsonschema.Schema{field: operation},
			})
		}
	}
}
