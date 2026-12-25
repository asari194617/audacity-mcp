package server_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/asari194617/audacity-tools/internal/server"
	"github.com/google/jsonschema-go/jsonschema"
)

func TestBatchDiscoveryReflectsAdvertisedSchemas(t *testing.T) {
	app := command.App{Audio: audio.NewEngine(), Projects: projects.NewEngine(filepath.Join(t.TempDir(), "missing-worker"))}
	conn := connectJobClient(t, app)
	list, err := conn.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name != "audacity_process_batch" && tool.Name != "audacity_process_projects" {
			continue
		}
		t.Run(tool.Name, func(t *testing.T) {
			if !strings.Contains(tool.Description, "audacity_describe_batch") || !strings.Contains(tool.Description, `"jobs":[`) {
				t.Fatalf("missing discovery guidance or example: %s", tool.Description)
			}
			reply := callJobTool(t, conn, "audacity_describe_batch", `{"tool":"`+tool.Name+`"}`)
			if reply.IsError {
				t.Fatal(reply.Content)
			}
			result := decodeJSON[server.BatchDiscovery](t, reply.StructuredContent)
			if result.Tool != tool.Name || !result.FileOutputEnabled || len(result.Examples) < 2 {
				t.Fatalf("unexpected discovery result: %+v", result)
			}
			schema := decodeJSON[*jsonschema.Schema](t, json.RawMessage(result.SchemaJSON))
			advertised := decodeJSON[*jsonschema.Schema](t, tool.InputSchema)
			if !reflect.DeepEqual(schema, advertised) {
				t.Fatal("discovery tool and tools/list schemas differ")
			}
			resolved, err := schema.Resolve(nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, example := range result.Examples {
				args := decodeJSON[any](t, json.RawMessage(example.ArgumentsJSON))
				if err := resolved.Validate(args); err != nil {
					t.Fatalf("example %q rejected by advertised schema: %v", example.Name, err)
				}
			}
		})
	}
}

func TestBatchDiscoveryFieldSelectionWithOutputDisabled(t *testing.T) {
	app := command.App{Audio: audio.NewEngine(), Projects: projects.NewEngine(filepath.Join(t.TempDir(), "missing-worker"))}
	conn := connectTestClient(t, app, false)
	for _, test := range []struct {
		tool, field, want string
	}{
		{"audacity_process_batch", "jobs.generator", "noise_color"},
		{"audacity_process_batch", "jobs.effects", "cutoff_hz"},
		{"audacity_process_projects", "jobs.imports", "start_seconds"},
		{"audacity_process_projects", "jobs.edits.clip_edit.members", "index"},
		{"audacity_process_projects", "jobs.edits.clip_edit", "rename"},
		{"audacity_process_projects", "jobs.edits.realtime_effect", "effect_id"},
	} {
		t.Run(test.field, func(t *testing.T) {
			reply := callJobTool(t, conn, "audacity_describe_batch", `{"tool":"`+test.tool+`","field":"`+test.field+`"}`)
			if reply.IsError {
				t.Fatal(reply.Content)
			}
			result := decodeJSON[server.BatchDiscovery](t, reply.StructuredContent)
			if result.Field != test.field || result.Tool != test.tool || result.FileOutputEnabled || len(result.Examples) != 0 {
				t.Fatalf("unexpected discovery result: %+v", result)
			}
			if !json.Valid([]byte(result.SchemaJSON)) || !strings.Contains(result.SchemaJSON, `"`+test.want+`"`) {
				t.Fatalf("missing selected property schema: %s", result.SchemaJSON)
			}
			if strings.Contains(result.SchemaJSON, `"jobs":`) {
				t.Fatalf("field selection returned the complete schema: %s", result.SchemaJSON)
			}
		})
	}

	for _, arguments := range []string{
		`{"tool":"audacity_process_batch","field":"jobs.bogus"}`,
		`{"tool":"audacity_process_projects","field":"jobs..edits"}`,
		`{"tool":"audacity_process_projects","field":"jobs.input.invalid"}`,
		`{"tool":"audacity_invoke_menu"}`,
	} {
		reply := callJobTool(t, conn, "audacity_describe_batch", arguments)
		if !reply.IsError {
			t.Fatalf("invalid discovery request accepted: %s", arguments)
		}
	}
}
