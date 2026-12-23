package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCapabilitiesAndWAVProbeUseTheSameFilesystemScope(t *testing.T) {
	root := t.TempDir()
	allowed, denied := filepath.Join(root, "allowed"), filepath.Join(root, "denied")
	for _, dir := range []string{allowed, denied} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile("../../testdata/wavs/stereo-pcm16.wav")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "input.wav"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	policy, err := filescope.New([]string{allowed}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(policy.Close)

	for _, detail := range []string{"0", "1"} {
		t.Run(detail, func(t *testing.T) {
			t.Setenv("AUDACITY_MCP_REDUCED_DETAIL", detail)
			conn := connect(t, NewWithOptions(
				desktop.New(trustedDesktop{}),
				audio.NewEngineWithOptions(audio.Options{Scope: policy}),
				projects.NewEngine(filepath.Join(root, "missing-worker")),
				Options{FileOutput: true},
			))
			result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: "audacity_capabilities"})
			if err != nil || result.IsError {
				t.Fatal(result, err)
			}
			data, err := json.Marshal(result.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			var report capabilityReport
			if err := json.Unmarshal(data, &report); err != nil {
				t.Fatal(err)
			}
			if report.FilesystemScope.Mode != "restricted" || !report.WAV.Inspect.Available ||
				report.WAV.Process.Available || report.WAV.Process.Reason != "output_roots_required" {
				t.Fatalf("unexpected scope and availability: %+v", report)
			}
			if strings.Contains(string(data), allowed) != (detail == "0") {
				t.Fatalf("unexpected visibility for configured path: %s", data)
			}
			for _, scenario := range []struct {
				dir       string
				wantError bool
			}{{allowed, false}, {denied, true}} {
				result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{
					Name: "audacity_probe_wav", Arguments: WAVProbeInput{Path: filepath.Join(scenario.dir, "input.wav")},
				})
				if err != nil || result.IsError != scenario.wantError {
					t.Fatal(result, err)
				}
				if scenario.wantError && strings.Contains(result.Content[0].(*mcp.TextContent).Text, denied) {
					t.Fatal("probe error leaked a denied path")
				}
			}
		})
	}
}
