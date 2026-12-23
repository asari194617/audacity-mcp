package server

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type deniedAccessibility struct{}

func (deniedAccessibility) Metadata() (*string, []desktop.Application, error) {
	return nil, []desktop.Application{{PID: 42}}, nil
}

func (deniedAccessibility) Trusted(prompt bool) (bool, error) {
	if prompt {
		panic("MCP should never prompt for Accessibility access")
	}
	return false, nil
}

func (deniedAccessibility) Open(int) (desktop.Session, error) {
	panic("MCP should never open a desktop session without Accessibility access")
}

func TestDesktopUnavailableOverStdio(t *testing.T) {
	// Run the same MCP stdio server in a child test process with a denied backend.
	const serverProcess = "AUDACITY_TEST_DENIED_ACCESSIBILITY_SERVER"
	if os.Getenv(serverProcess) == "1" {
		service := New(desktop.New(deniedAccessibility{}), audio.NewEngine(), projects.NewEngine(""), true)
		if err := service.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDesktopUnavailableOverStdio$")
	cmd.Env = append(os.Environ(), serverProcess+"=1")
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "desktop-availability-ci", Version: "1"}, nil)
	conn, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal("initialize MCP over stdio:", err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Error("close MCP stdio session:", err)
		}
	}()

	list, err := conn.ListTools(ctx, nil)
	if err != nil {
		t.Fatal("tools/list:", err)
	}
	for _, name := range []string{"audacity_status", "audacity_list_menu", "audacity_invoke_menu"} {
		if !slices.ContainsFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == name }) {
			t.Fatalf("tools/list omitted %s: %+v", name, list)
		}
	}
	status, err := conn.CallTool(ctx, &mcp.CallToolParams{Name: "audacity_status"})
	if err != nil || status == nil || status.IsError {
		t.Fatalf("audacity_status: result %+v, error %v", status, err)
	}
	actual, ok := status.StructuredContent.(map[string]any)
	processes, reportsProcesses := actual["running_processes"].([]any)
	_, reportsWindow := actual["focused_window"]
	if !ok || !reportsProcesses || len(processes) != 1 || actual["accessibility_granted"] != false ||
		!reportsWindow || actual["focused_window"] != nil {
		t.Fatalf("audacity_status did not report denied Accessibility: %+v", status)
	}

	for _, request := range []mcp.CallToolParams{
		{Name: "audacity_list_menu"},
		{Name: "audacity_invoke_menu", Arguments: InvokeInput{Path: []string{"Edit", "Undo"}}},
	} {
		result, err := conn.CallTool(ctx, &request)
		if err != nil || result == nil || !result.IsError {
			t.Fatalf("%s: result %+v, error %v", request.Name, result, err)
		}
		if request.Name == "audacity_invoke_menu" && result.StructuredContent != nil {
			structured, ok := result.StructuredContent.(map[string]any)
			if !ok || structured["outcome"] != "rejected" || structured["dispatched"] != false {
				t.Fatalf("%s did not report a rejected dispatch: %+v", request.Name, result)
			}
		}
		if !slices.ContainsFunc(result.Content, func(content mcp.Content) bool {
			text, ok := content.(*mcp.TextContent)
			return ok && strings.Contains(text.Text, "Accessibility access")
		}) {
			t.Fatalf("%s did not explain denied Accessibility: %+v", request.Name, result)
		}
	}
}
