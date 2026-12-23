package server

import (
	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/google/jsonschema-go/jsonschema"
)

func describeGenerator(job *jsonschema.Schema) {
	generator := job.Properties["generator"]
	generator.Description = "Generate audio from a new source from tone, noise or silence. Supply either input or generator. Configure final audio with export; process the generated file in a later request to apply effects and edits."
	fields := generator.Properties
	fields["duration_seconds"].ExclusiveMinimum = jsonschema.Ptr(0.)
	fields["sample_rate"].Minimum = jsonschema.Ptr(1.)
	fields["sample_rate"].Maximum = jsonschema.Ptr(float64(audio.MaxGeneratorSampleRate))
	fields["channels"].Minimum = jsonschema.Ptr(1.)
	fields["channels"].Maximum = jsonschema.Ptr(float64(audio.MaxGeneratorChannels))
	fields["frequency_hz"].ExclusiveMinimum = jsonschema.Ptr(0.)
	fields["amplitude"].Minimum, fields["amplitude"].Maximum = jsonschema.Ptr(0.), jsonschema.Ptr(1.)
	fields["seed"].Default = []byte("0")
	generator.OneOf = []*jsonschema.Schema{
		{Type: "null"},
		generatorVariant(audio.GenerateTone, map[string]*jsonschema.Schema{
			"frequency_hz": {Type: "number"},
			"waveform":     {Enum: []any{"sine", "square", "triangle", "sawtooth"}},
			"amplitude":    {Type: "number"},
		}, []string{"frequency_hz", "waveform", "amplitude"}),
		generatorVariant(audio.GenerateNoise, map[string]*jsonschema.Schema{
			"noise_color": {Enum: []any{"white", "pink", "brownian"}},
			"amplitude":   {Type: "number"},
			"seed":        {Types: []string{"integer", "null"}},
		}, []string{"noise_color", "amplitude"}),
		generatorVariant(audio.GenerateSilence, map[string]*jsonschema.Schema{}, nil),
	}
	// Extend discovery without changing actual per-job validation and partial
	// failure handling in the engine.
	job.AllOf = append(job.AllOf, &jsonschema.Schema{OneOf: []*jsonschema.Schema{
		{
			Required: []string{"input"},
			Properties: map[string]*jsonschema.Schema{
				"input":     {MinLength: jsonschema.Ptr(1)},
				"generator": {Type: "null"},
			},
		},
		{
			Required: []string{"generator"},
			Properties: map[string]*jsonschema.Schema{
				"input":         {MaxLength: jsonschema.Ptr(0)},
				"generator":     {Type: "object"},
				"start_seconds": {Type: "null"},
				"end_seconds":   {Type: "null"},
				"effects":       {MaxItems: jsonschema.Ptr(0)},
				"range_edits":   {MaxItems: jsonschema.Ptr(0)},
				"preview":       {Type: "null"},
				"normalization": {Type: "null"},
			},
		},
	}})
}

func generatorVariant(kind string, properties map[string]*jsonschema.Schema, required []string) *jsonschema.Schema {
	properties["type"] = &jsonschema.Schema{Const: jsonschema.Ptr[any](kind)}
	for _, name := range []string{"amplitude", "frequency_hz", "waveform", "noise_color", "seed"} {
		if properties[name] == nil {
			properties[name] = &jsonschema.Schema{Type: "null"}
		}
	}
	return &jsonschema.Schema{Type: "object", Properties: properties, Required: append([]string{"type"}, required...)}
}
