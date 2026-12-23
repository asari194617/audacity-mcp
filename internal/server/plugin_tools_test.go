package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/plugins"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPluginToolsScopeAndWritePermissions(t *testing.T) {
	dir := t.TempDir()
	registry := filepath.Join(dir, "registry.json")
	privateID := "Effect_VST3_TestVendor_Effect_/private/Effect.vst3"
	data := `{"version":4,"plugins":[{"state":"Validated","meta":{"type":"VstPlugin","id":"` + privateID + `","attributes":{"title":"Test effect"}}}]}`
	if err := os.WriteFile(registry, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{dir}, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	t.Setenv("AUDACITY_MCP_REDUCED_DETAIL", "1")
	for _, writes := range []bool{false, true} {
		service := NewWithOptions(desktop.New(trustedDesktop{}), audio.NewEngineWithScope(policy), projects.NewEngine(""), Options{FileOutput: writes})
		conn := connect(t, service)
		tools, err := conn.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		contains := func(name string) bool {
			return slices.ContainsFunc(tools.Tools, func(tool *mcp.Tool) bool { return tool.Name == name })
		}
		if !contains("audacity_list_plugins") || !contains("audacity_audio_unit_info") || contains("audacity_apply_audio_unit") != writes {
			t.Fatal("wrong tool exposure")
		}
		result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: "audacity_list_plugins", Arguments: plugins.Request{Registry: registry}})
		if err != nil || result.IsError {
			t.Fatal(result, err)
		}
		raw, err := json.Marshal(result.StructuredContent)
		if err != nil || strings.Contains(string(raw), privateID) || !strings.Contains(string(raw), "Test effect") {
			t.Fatal(string(raw), err)
		}
		assertToolCall(t, conn, mcp.CallToolParams{Name: "audacity_audio_unit_info", Arguments: plugins.AudioUnitQuery{Subtype: "bad!"}}, true, string(plugins.AudioUnitUnavailable))
		assertToolCall(t, conn, mcp.CallToolParams{Name: "audacity_apply_audio_unit", Arguments: audio.AudioUnitJob{Input: filepath.Join(dir, "missing.wav"), Output: filepath.Join(dir, "out.wav"), Settings: plugins.AudioUnitSettings{Subtype: "lpas"}}}, writes, "input_not_found")
	}
}
