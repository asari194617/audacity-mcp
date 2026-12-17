package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/desktop"
	"github.com/asari194617/audacity-mcp/internal/headless"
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
		}
		if err := conn.Close(); err != nil && err != context.Canceled {
			t.Fatal(err)
		}
		session.Close()
	}
}

func TestHeadlessMCPArgumentsLimit(t *testing.T) {
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	service := New(desktop.New(desktop.Native{}), audio.NewEngine(), projects.NewEngine("/nonexistent/native-worker"), true)
	session, err := service.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	conn, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	largePath := strings.Repeat("a", headless.RequestBytes)
	for name, args := range map[string]any{
		"audacity_process_batch":    audio.Batch{Jobs: []audio.Job{{Input: largePath, Output: "unwritten.wav"}}},
		"audacity_process_projects": projects.Batch{Jobs: []projects.Job{{Input: largePath}}},
		"audacity_inspect_projects": ProjectInspection{Inputs: []string{largePath}},
	} {
		result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || !result.IsError || len(result.Content) != 1 {
			t.Fatalf("%s returned %v, %v", name, result, err)
		}
		content, ok := result.Content[0].(*mcp.TextContent)
		if !ok || !strings.Contains(content.Text, "headless tool arguments exceed 1 MiB") {
			t.Fatalf("%s returned %v", name, result.Content)
		}
	}
	if _, err := conn.ListTools(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestStdioShutdownCancelsActiveRequest(t *testing.T) {
	lifetime, shutdown := context.WithCancel(t.Context())
	defer shutdown()
	started := make(chan struct{})
	errCh := make(chan error, 1)
	handler := cancelOnShutdown(lifetime)(func(ctx context.Context, _ string, _ mcp.Request) (mcp.Result, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	go func() {
		_, err := handler(t.Context(), "tools/call", nil)
		errCh <- err
	}()
	<-started
	shutdown()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("request still active after server shutdown")
	}
}
