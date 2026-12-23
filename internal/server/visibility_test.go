package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const literalTitle = "  Chorus \"B\" <draft> — 雨\nTake 2  "

type visibilityBackend struct{}

func (visibilityBackend) Trusted(bool) (bool, error) { return true, nil }
func (visibilityBackend) Metadata() (*string, []desktop.Application, error) {
	return nil, []desktop.Application{{PID: 42, LaunchTime: 1, Active: true}}, nil
}
func (f visibilityBackend) Open(int) (desktop.Session, error) { return f, nil }
func (visibilityBackend) Close()                              {}
func (visibilityBackend) Root() desktop.Element               { return 1 }
func (visibilityBackend) Child(_ desktop.Element, attribute string) (desktop.Element, error) {
	if attribute == "AXFocusedWindow" {
		return 4, nil
	}
	return 2, nil
}
func (visibilityBackend) Children(element desktop.Element) ([]desktop.Element, error) {
	switch element {
	case 2:
		return []desktop.Element{3}, nil
	case 3:
		return []desktop.Element{5}, nil
	default:
		return nil, nil
	}
}
func (visibilityBackend) Text(element desktop.Element, attribute string) (*string, error) {
	value := literalTitle
	if attribute == "AXRole" {
		value = "AXMenuItem"
	} else if element == 3 {
		value = "Edit"
	}
	return &value, nil
}
func (visibilityBackend) Enabled(desktop.Element) (*bool, error) {
	enabled := true
	return &enabled, nil
}
func (visibilityBackend) Elements(desktop.Element, string) ([]desktop.Element, error) {
	return nil, nil
}
func (visibilityBackend) Bool(desktop.Element, string) (*bool, error) {
	return nil, nil
}
func (visibilityBackend) Equal(a, b desktop.Element) bool { return a == b }
func (visibilityBackend) Retain(desktop.Element) func()   { return func() {} }
func (visibilityBackend) Press(desktop.Element) (desktop.Outcome, error) {
	return desktop.Dispatched, nil
}

func TestMCPTextVisibility(t *testing.T) {
	dir := t.TempDir()
	input, worker := filepath.Join(dir, "example.aup4"), filepath.Join(dir, "worker")
	if err := os.WriteFile(input, nil, 0600); err != nil {
		t.Fatal(err)
	}
	description, err := json.Marshal(projects.JobResult{SampleRate: 48000, Tracks: []projects.Track{{Name: literalTitle}}, SavedProject: "ignored-fake-path"})
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nif [ \"$1\" = --protocol-version ]; then\n  printf '1\\n'\n  exit 0\nfi\ncat > \"$2\" <<'DATA'\n" + string(description) + "\nDATA\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	for _, reducedDetail := range []string{"0", "1"} {
		t.Run(reducedDetail, func(t *testing.T) {
			t.Setenv("AUDACITY_MCP_REDUCED_DETAIL", reducedDetail)
			serverTransport, clientTransport := mcp.NewInMemoryTransports()
			service := New(desktop.New(visibilityBackend{}), audio.NewEngine(), projects.NewEngine(worker), true)
			session, err := service.Connect(t.Context(), serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { session.Close() })
			client := mcp.NewClient(&mcp.Implementation{Name: "visibility-test", Version: "1"}, nil)
			conn, err := client.Connect(t.Context(), clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { conn.Close() })

			call := func(name string, args any, out any, isError bool) string {
				t.Helper()
				result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
				if err != nil || result.IsError != isError {
					t.Fatal(name, result, err)
				}
				data, err := json.Marshal(result.StructuredContent)
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(data, out); err != nil {
					t.Fatal(err)
				}
				return result.Content[0].(*mcp.TextContent).Text
			}

			reduced := reducedDetail == "1"
			var status desktop.Status
			call("audacity_status", nil, &status, false)
			if status.RunningProcessCount != 1 || reduced != (len(status.RunningProcesses) == 0) ||
				reduced != (status.FocusedWindow == nil) || status.Desktop == nil || status.Desktop.ID == "" ||
				reduced != (status.Desktop.FocusedWindow == nil) {
				t.Fatal(status)
			}

			var menu desktop.MenuResult
			call("audacity_list_menu", MenuInput{Path: []string{"Edit"}}, &menu, false)
			if len(menu.Items) != 1 || menu.Items[0].Title != literalTitle || *menu.FocusedWindow != literalTitle {
				t.Fatal(menu)
			}
			var action desktop.ActionResult
			call("audacity_invoke_menu", InvokeInput{Path: menu.Items[0].Path, ObservationID: &menu.Desktop.ID}, &action, false)
			if !action.Dispatched || action.Path[1] != literalTitle {
				t.Fatal(action)
			}

			var projectsResult projects.BatchResult
			content := call("audacity_inspect_projects", ProjectInspection{Inputs: []string{input}}, &projectsResult, false)
			job := projectsResult.Jobs[0]
			if job.Tracks[0].Name != literalTitle || job.SavedProject != "" ||
				reduced != (job.Input == "") || reduced == strings.Contains(content, input) {
				t.Fatal(job)
			}

			var audioResult audio.BatchResult
			missing, output := filepath.Join(dir, "missing.wav"), filepath.Join(dir, "new.wav")
			content = call("audacity_process_batch", audio.Batch{Jobs: []audio.Job{{Input: missing, Output: output}}}, &audioResult, true)
			audioJob := audioResult.Jobs[0]
			if audioJob.ErrorCode != jobs.InputNotFound ||
				reduced != (audioJob.Input == "" && audioJob.Output == "") ||
				reduced == strings.Contains(content, missing) || reduced == strings.Contains(content, output) {
				t.Fatal(audioJob)
			}
		})
	}
}
