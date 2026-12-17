package server

import (
	"context"
	"slices"
	"testing"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/desktop"
	"github.com/asari194617/audacity-mcp/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestConnectionAndWriteToolExposure(t *testing.T) {
	for _, writes := range []bool{false, true} {
		serverTransport, clientTransport := mcp.NewInMemoryTransports()
		server := New(desktop.New(desktop.Native{}), audio.NewEngine(), projects.NewEngine("/nonexistent/native-worker"), writes)
		session, err := server.Connect(t.Context(), serverTransport, nil)
		if err != nil {
			t.Fatal(err)
		}
		client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
		conn, err := client.Connect(t.Context(), clientTransport, nil)
		if err != nil {
			t.Fatal(err)
		}
		list, err := conn.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tool := range list.Tools {
			names = append(names, tool.Name)
		}
		if slices.Contains(names, "audacity_invoke_menu") != writes || slices.Contains(names, "audacity_process_batch") != writes ||
			slices.Contains(names, "audacity_process_projects") != writes || !slices.Contains(names, "audacity_inspect_projects") ||
			!slices.Contains(names, "audacity_status") || !slices.Contains(names, "audacity_list_menu") {
			t.Fatal(names)
		}
		result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: "audacity_list_effects"})
		if err != nil || result.IsError || result.StructuredContent == nil {
			t.Fatal(result, err)
		}
		for _, name := range []string{"audacity_status", "audacity_list_menu"} {
			result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: name})
			if err != nil || result == nil {
				t.Fatal(name, result, err)
			}
		}
		if writes {
			result, err = conn.CallTool(t.Context(), &mcp.CallToolParams{Name: "audacity_process_batch", Arguments: audio.Batch{Jobs: []audio.Job{{Input: "missing.wav", Output: "never-created.wav"}}}})
			if err != nil || result.IsError || result.StructuredContent == nil {
				t.Fatal(result, err)
			}
			result, err = conn.CallTool(t.Context(), &mcp.CallToolParams{Name: "audacity_invoke_menu", Arguments: InvokeInput{Path: []string{"Edit"}}})
			if err != nil || !result.IsError {
				t.Fatal(result, err)
			}
			state, ok := result.StructuredContent.(map[string]any)
			if !ok || state["outcome"] != "rejected" || state["dispatched"] != false {
				t.Fatalf("missing rejected desktop outcome: %+v", result)
			}
		}
		if err := conn.Close(); err != nil && err != context.Canceled {
			t.Fatal(err)
		}
		session.Close()
	}
}
