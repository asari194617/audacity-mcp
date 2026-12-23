package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	toneBatchExample    = `{"jobs":[{"output":"/audio/tone.wav","generator":{"type":"tone","duration_seconds":1,"sample_rate":48000,"channels":1,"waveform":"sine","frequency_hz":440,"amplitude":0.25}}]}`
	noiseBatchExample   = `{"jobs":[{"output":"/audio/noise.wav","generator":{"type":"noise","duration_seconds":1,"sample_rate":48000,"channels":1,"noise_color":"white","amplitude":0.1}}]}`
	processBatchExample = `{"jobs":[{"input":"/audio/tone.wav","output":"/audio/edited.wav","effects":[{"type":"amplify","db":-3}],"normalization":{"mode":"peak","target":-1}}]}`
	createBatchExample  = `{"jobs":[{"create_sample_rate":48000,"imports":[{"input":"/audio/tone.wav","name":"Tone"}],"edits":[{"track":0,"gain_db":-3}],"output_project":"/audio/new.aup4"}]}`
	editBatchExample    = `{"jobs":[{"input":"/audio/new.aup4","edits":[{"track":0,"split_at_seconds":0.5}],"output_project":"/audio/edited.aup4"}]}`
)

type BatchDiscoveryInput struct {
	Tool  string `json:"tool" jsonschema:"Batch tool name: audacity_process_batch or audacity_process_projects."`
	Field string `json:"field,omitempty" jsonschema:"Optional dot-separated argument property path, such as jobs.generator or jobs.edits.clip_edit.members. Array item schemas are traversed automatically. Omit for the complete argument schema and examples."`
}

type BatchExample struct {
	Name          string `json:"name"`
	ArgumentsJSON string `json:"arguments_json" jsonschema:"Example tool arguments as JSON text. Replace example paths with appropriate absolute paths."`
}

type BatchDiscovery struct {
	Tool              string         `json:"tool"`
	Field             string         `json:"field,omitempty"`
	FileOutputEnabled bool           `json:"file_output_enabled" jsonschema:"Whether batch tools are registered in this session. Check audacity_capabilities for runtime readiness."`
	SchemaJSON        string         `json:"schema_json" jsonschema:"The discovery JSON Schema as JSON text. When field is specified this is the selected property schema; parent and sibling constraints still apply."`
	Examples          []BatchExample `json:"examples,omitempty"`
}

func registerBatchDiscoveryTool(service *mcp.Server, enableFileOutput bool) {
	local := false
	inputSchema := schemaFor[BatchDiscoveryInput]()
	inputSchema.Properties["tool"].Enum = []any{"audacity_process_batch", "audacity_process_projects"}
	inputSchema.Properties["field"].MaxLength = jsonschema.Ptr(128)
	mcp.AddTool(service, &mcp.Tool{
		Name:        "audacity_describe_batch",
		Description: "Read the argument schema and example requests for audacity_process_batch or audacity_process_projects as JSON text. Useful when a client does not display nested job fields. Specify a dot-separated field such as jobs.generator, jobs.effects, or jobs.edits.clip_edit.members to get a smaller property schema. No files are accessed. Check audacity_capabilities for workflow availability.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &local},
		InputSchema: inputSchema,
	}, func(_ context.Context, _ *mcp.CallToolRequest, input BatchDiscoveryInput) (*mcp.CallToolResult, BatchDiscovery, error) {
		value, err := describeBatchArguments(input, enableFileOutput)
		return nil, value, err
	})
}

func describeBatchArguments(input BatchDiscoveryInput, enableFileOutput bool) (BatchDiscovery, error) {
	// Reuse the same schema builders used by tools/list. Keep the detailed
	// constraints in discovery without changing per-job runtime validation.
	var schema *jsonschema.Schema
	result := BatchDiscovery{Tool: input.Tool, Field: input.Field, FileOutputEnabled: enableFileOutput}
	switch input.Tool {
	case "audacity_process_batch":
		schema = wavBatchSchema()
		result.Examples = []BatchExample{
			{Name: "generate_tone", ArgumentsJSON: toneBatchExample},
			{Name: "generate_noise", ArgumentsJSON: noiseBatchExample},
			{Name: "process_audio", ArgumentsJSON: processBatchExample},
		}
	case "audacity_process_projects":
		schema = projectBatchSchema()
		result.Examples = []BatchExample{
			{Name: "create_and_import", ArgumentsJSON: createBatchExample},
			{Name: "edit_project", ArgumentsJSON: editBatchExample},
		}
	default:
		return BatchDiscovery{}, errors.New("unknown batch tool; choose audacity_process_batch or audacity_process_projects")
	}
	if input.Field != "" {
		result.Examples = nil
		for _, property := range strings.Split(input.Field, ".") {
			if schema.Items != nil {
				schema = schema.Items
			}
			schema = schema.Properties[property]
			if schema == nil {
				return BatchDiscovery{}, errors.New("unknown argument field; omit field to inspect the complete schema")
			}
		}
	}
	data, err := json.Marshal(schema)
	if err != nil {
		return BatchDiscovery{}, err
	}
	result.SchemaJSON = string(data)
	return result, nil
}
