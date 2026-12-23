package server

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestHistoryToolDoesNotEchoPathsInReducedDetailMode(t *testing.T) {
	t.Setenv("AUDACITY_MCP_REDUCED_DETAIL", "1")
	conn := connect(t, NewWithOptions(desktop.New(trustedDesktop{}), audio.NewEngine(), projects.NewEngine(filepath.Join(t.TempDir(), "worker")), Options{FileOutput: true}))
	tools, err := conn.ListTools(t.Context(), nil)
	if err != nil || slices.ContainsFunc(tools.Tools, func(tool *mcp.Tool) bool { return tool.Name == "audacity_project_history" }) {
		t.Fatal(tools, err)
	}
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
	checkAvailability(t, report.Projects.History, "reduced_detail_mode")
}
