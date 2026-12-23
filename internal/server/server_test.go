package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Simulate a host with Accessibility permission without accessing the real desktop.
type trustedDesktop struct{}

func (trustedDesktop) Trusted(bool) (bool, error) { return true, nil }

func (trustedDesktop) Metadata() (*string, []desktop.Application, error) {
	return nil, []desktop.Application{{PID: 42}}, nil
}

const fakeOpenError = "test desktop session unavailable"

func (trustedDesktop) Open(int) (desktop.Session, error) { return nil, errors.New(fakeOpenError) }

func TestConnectionAndWriteToolExposure(t *testing.T) {
	for _, profile := range []struct {
		name   string
		want   Options
		legacy bool
	}{
		{name: "inspection"},
		{name: "file output", want: Options{FileOutput: true}},
		{name: "desktop writes", want: Options{DesktopWrites: true}},
		{name: "both", want: Options{FileOutput: true, DesktopWrites: true}},
		{name: "compatibility", want: Options{FileOutput: true, DesktopWrites: true}, legacy: true},
		{name: "compatibility disabled", legacy: true},
	} {
		t.Run(profile.name, func(t *testing.T) {
			dir := t.TempDir()
			controller, engine := desktop.New(trustedDesktop{}), audio.NewEngine()
			projectEngine := projects.NewEngine(filepath.Join(dir, "missing-worker"))
			var service *mcp.Server
			if profile.legacy {
				service = New(controller, engine, projectEngine, profile.want.FileOutput)
			} else {
				service = NewWithOptions(controller, engine, projectEngine, profile.want)
			}
			conn := connect(t, service)
			if name := conn.InitializeResult().ServerInfo.Name; name != "Audacity MCP" {
				t.Fatalf("server name = %q, want Audacity MCP", name)
			}
			list, err := conn.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, tool := range list.Tools {
				names = append(names, tool.Name)
			}

			missingProject := filepath.Join(dir, "input.aup3")
			wavBatch := audio.Batch{Jobs: []audio.Job{{
				Input: filepath.Join(dir, "input.wav"), Output: filepath.Join(dir, "output.wav"),
			}}}
			projectBatch := projects.Batch{Jobs: []projects.Job{{
				Input: missingProject, OutputProject: filepath.Join(dir, "output.aup4"),
			}}}
			const missingWorker = "worker_unavailable"
			for _, test := range []struct {
				name      string
				arguments any
				allowed   bool
				callError string
			}{
				{"audacity_capabilities", nil, true, ""},
				{"audacity_list_effects", nil, true, ""},
				{"audacity_list_project_realtime_effects", nil, true, ""},
				{"audacity_status", nil, true, "could not open the Audacity Accessibility session"},
				{"audacity_list_menu", nil, true, "could not open the Audacity Accessibility session"},
				{"audacity_inspect_projects", ProjectInspection{Inputs: []string{missingProject}}, true, missingWorker},
				{"audacity_process_batch", wavBatch, profile.want.FileOutput, "input_not_found"},
				{"audacity_process_projects", projectBatch, profile.want.FileOutput, missingWorker},
				{"audacity_project_history", projects.HistoryRequest{Action: "status"}, profile.want.FileOutput, "invalid history state"},
				{"audacity_invoke_menu", InvokeInput{Path: []string{"Edit", "Undo"}}, profile.want.DesktopWrites, "could not open the Audacity Accessibility session"},
			} {
				if registered := slices.Contains(names, test.name); registered != test.allowed {
					t.Errorf("tools/list includes %s = %t, want %t", test.name, registered, test.allowed)
				}
				call := mcp.CallToolParams{Name: test.name, Arguments: test.arguments}
				assertToolCall(t, conn, call, test.allowed, test.callError)
			}
		})
	}
}

func connect(t *testing.T, service *mcp.Server) *mcp.ClientSession {
	t.Helper()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	session, err := service.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	conn, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
	return conn
}

func assertToolCall(t *testing.T, conn *mcp.ClientSession, call mcp.CallToolParams, allowed bool, callError string) {
	t.Helper()
	result, err := conn.CallTool(t.Context(), &call)
	if !allowed {
		var rpcErr *jsonrpc.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams || rpcErr.Message != fmt.Sprintf("unknown tool %q", call.Name) {
			t.Errorf("tools/call %s = %+v, %v, want unknown-tool error", call.Name, result, err)
		}
		return
	}
	if err != nil || result == nil {
		t.Errorf("tools/call %s = %+v, %v, want a tool result", call.Name, result, err)
		return
	}
	if callError == "" {
		if result.IsError || result.StructuredContent == nil {
			t.Errorf("tools/call %s = %+v, want structured content", call.Name, result)
		}
		return
	}
	if !result.IsError || !slices.ContainsFunc(result.Content, func(content mcp.Content) bool {
		item, ok := content.(*mcp.TextContent)
		return ok && strings.Contains(item.Text, callError)
	}) {
		t.Errorf("tools/call %s = %+v, want tool error containing %q", call.Name, result, callError)
	}
}
