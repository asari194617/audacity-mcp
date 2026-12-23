package server

import (
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/google/jsonschema-go/jsonschema"
)

func describeClipPitch(schema *jsonschema.Schema) {
	schema.Description = "Set non-destructive pitch and playback rate for a clip. Following clips retain their positions; overlaps are rejected."
	fields := schema.Properties
	fields["index"].Type, fields["index"].Types = "integer", nil
	fields["index"].Minimum = jsonschema.Ptr(0.)
	fields["pitch_semitones"].Minimum, fields["pitch_semitones"].Maximum = jsonschema.Ptr(float64(projects.MinPitchSemitones)), jsonschema.Ptr(float64(projects.MaxPitchSemitones))
	for _, name := range []string{"tempo_ratio", "speed_ratio"} {
		fields[name].Minimum, fields[name].Maximum = jsonschema.Ptr(projects.MinTempoRatio), jsonschema.Ptr(projects.MaxTempoRatio)
	}
	for _, name := range []string{"pitch_semitones", "tempo_ratio", "speed_ratio"} {
		schema.AnyOf = append(schema.AnyOf, &jsonschema.Schema{
			Required:   []string{name},
			Properties: map[string]*jsonschema.Schema{name: {Not: &jsonschema.Schema{Type: "null"}}},
		})
	}
}
