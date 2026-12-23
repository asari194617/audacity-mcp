package server

import (
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/google/jsonschema-go/jsonschema"
)

func describeEnvelopeEdit(schema *jsonschema.Schema) {
	properties := schema.Properties
	schema.Required = []string{"clip_index", "operation", "time_seconds"}
	properties["clip_index"].Type, properties["clip_index"].Types = "integer", nil
	properties["clip_index"].Minimum = jsonschema.Ptr(0.)
	properties["operation"].Enum = []any{"set", "remove", "move"}
	properties["time_seconds"].Type, properties["time_seconds"].Types = "number", nil
	properties["time_seconds"].Minimum = jsonschema.Ptr(0.)
	properties["to_time_seconds"].Minimum = jsonschema.Ptr(0.)
	properties["gain_linear"].Minimum = jsonschema.Ptr(float64(projects.MinEnvelopeGain))
	properties["gain_linear"].Maximum = jsonschema.Ptr(float64(projects.MaxEnvelopeGain))
	schema.OneOf = []*jsonschema.Schema{
		{Type: "null"},
		{Type: "object", Required: []string{"gain_linear"}, Properties: map[string]*jsonschema.Schema{
			"operation":       {Const: jsonschema.Ptr[any]("set")},
			"gain_linear":     {Type: "number"},
			"to_time_seconds": {Type: "null"},
		}},
		{Type: "object", Properties: map[string]*jsonschema.Schema{
			"operation":       {Const: jsonschema.Ptr[any]("remove")},
			"gain_linear":     {Type: "null"},
			"to_time_seconds": {Type: "null"},
		}},
		{Type: "object", Required: []string{"to_time_seconds"}, Properties: map[string]*jsonschema.Schema{
			"operation":       {Const: jsonschema.Ptr[any]("move")},
			"gain_linear":     {Type: "null"},
			"to_time_seconds": {Type: "number"},
		}},
	}
}
