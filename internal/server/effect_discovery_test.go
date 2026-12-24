package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/asari194617/audacity-tools/internal/server"
	"github.com/google/jsonschema-go/jsonschema"
)

func TestAdvancedEffectDiscoveryAndRequestParity(t *testing.T) {
	app := command.App{Audio: audio.NewEngine(), Projects: projects.NewEngine("")}
	conn := connectJobClient(t, app)

	var cliCatalog []audio.EffectInfo
	var out, diagnostics bytes.Buffer
	if code := app.Run(t.Context(), []string{"effects"}, nil, &out, &diagnostics); code != 0 {
		t.Fatalf("effects exit code %d: %s", code, diagnostics.String())
	}
	if err := json.Unmarshal(out.Bytes(), &cliCatalog); err != nil {
		t.Fatal(err)
	}
	response := callJobTool(t, conn, "audacity_list_effects", "{}")
	if response.IsError {
		t.Fatal(response.Content)
	}
	mcpCatalog := decodeJSON[server.EffectList](t, response.StructuredContent)
	if cli, mcp := decodeJSON[any](t, cliCatalog), decodeJSON[any](t, mcpCatalog.Effects); !reflect.DeepEqual(cli, mcp) {
		t.Fatal("CLI and MCP effect catalogs differ")
	}
	seen := make(map[string]bool)
	for _, effect := range mcpCatalog.Effects {
		seen[effect.Type] = true
		for _, parameter := range effect.Parameters {
			if parameter.Type != "number" && parameter.Type != "integer" {
				t.Fatalf("untyped parameter %+v", parameter)
			}
		}
	}
	for _, effect := range []string{"notch", "eq", "compressor", "limiter", "reverb", "noise_reduction"} {
		if !seen[effect] {
			t.Fatalf("missing effect %s", effect)
		}
	}
	list, err := conn.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name != "audacity_process_batch" {
			continue
		}
		schema := decodeJSON[*jsonschema.Schema](t, tool.InputSchema)
		resolved, err := schema.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, test := range []struct {
			effect string
			valid  bool
		}{
			{`{"type":"eq","frequency_hz":100,"db":-24,"q":4}`, true},
			{`{"type":"eq","frequency_hz":100,"db":-25}`, false},
			{`{"type":"limiter","threshold_db":-3,"release_ms":100}`, true},
			{`{"type":"compressor","ratio":2,"attack_ms":0,"start_seconds":0,"end_seconds":0.25}`, true},
			{`{"type":"compressor","ratio":0.5}`, false},
			{`{"type":"noise_reduction","profile_start_seconds":0,"profile_end_seconds":0.25}`, true},
			{`{"type":"noise_reduction","profile_start_seconds":0}`, false},
			{`{"type":"low_pass","cutoff_hz":500,"ratio":2}`, false},
		} {
			var arguments any
			request := fmt.Sprintf(`{"jobs":[{"input":"tone","output":"x.wav","effects":[%s]}]}`, test.effect)
			if err := json.Unmarshal([]byte(request), &arguments); err != nil {
				t.Fatal(err)
			}
			if err := resolved.Validate(arguments); (err == nil) != test.valid {
				t.Errorf("schema validity for %s: %v", test.effect, err)
			}
		}
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "tone.wav")
	const wave = "RIFF\x2c\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x08\x00\x00\x00\x00\x20\x00\x20\x00\x20\x00\x20"
	if err := os.WriteFile(input, []byte(wave), 0600); err != nil {
		t.Fatal(err)
	}
	manifest := func(output string) string {
		return fmt.Sprintf(`{"jobs":[{"input":%q,"output":%q,"effects":[{"type":"compressor","threshold_db":-20,"attack_ms":0},{"type":"limiter","threshold_db":-24},{"type":"invert","start_seconds":0.000125}]}]}`, input, output)
	}
	cliPath, mcpPath := filepath.Join(dir, "cli.wav"), filepath.Join(dir, "mcp.wav")
	cli := runManifest[audio.BatchResult](t, app, "batch", manifest(cliPath), 0)
	response = callJobTool(t, conn, "audacity_process_batch", manifest(mcpPath))
	if response.IsError {
		t.Fatal(response.Content)
	}
	mcp := decodeJSON[audio.BatchResult](t, response.StructuredContent)
	if cli.Failed() || mcp.Failed() {
		t.Fatalf("CLI or MCP effect failed: %+v %+v", cli, mcp)
	}
	a, err := os.ReadFile(cliPath)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(mcpPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("CLI and MCP generated different WAVs")
	}
}
