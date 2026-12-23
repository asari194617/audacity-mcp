package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type preflightDesktop struct {
	t       *testing.T
	trusted bool
	running bool
}

func (d preflightDesktop) Trusted(prompt bool) (bool, error) {
	if prompt {
		d.t.Error("preflight requested Accessibility permission")
	}
	return d.trusted, nil
}

func (d preflightDesktop) Metadata() (*string, []desktop.Application, error) {
	if d.running {
		return nil, []desktop.Application{{PID: 987654321}}, nil
	}
	return nil, nil, nil
}

func (d preflightDesktop) Open(int) (desktop.Session, error) {
	d.t.Error("preflight opened a desktop session")
	return nil, errors.New("unexpected desktop session")
}

func TestDiscoverAvailableWorkflows(t *testing.T) {
	for _, tc := range []struct {
		name, script, workerReason, desktopReason string
		writes, trusted, running                  bool
	}{
		{name: "stock WAV processing", writes: true, workerReason: "worker_missing", desktopReason: "audacity_not_running"},
		{name: "incompatible worker", writes: true, trusted: true, running: true, script: "echo 2", workerReason: "worker_protocol_mismatch"},
		{name: "invalid protocol output", script: "echo /private/incompatible-worker", workerReason: "worker_protocol_mismatch", desktopReason: "audacity_not_running"},
		{name: "compatible worker, read-only", trusted: true, running: true, script: "echo 1"},
		{name: "compatible worker, desktop permission denied", writes: true, running: true, script: "echo 1", desktopReason: "accessibility_denied"},
		{name: "broken worker", writes: true, trusted: true, running: true, script: "echo /private/unavailable-library >&2; exit 1", workerReason: "worker_launch_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := filepath.Join(t.TempDir(), "private-worker")
			if tc.script != "" {
				script := "#!/bin/sh\n[ \"$#\" = 1 ] && [ \"$1\" = '--protocol-version' ] || exit 3\n" + tc.script + "\n"
				if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			controller := desktop.New(preflightDesktop{t: t, trusted: tc.trusted, running: tc.running})
			engine, projectEngine := audio.NewEngine(), projects.NewEngine(worker)
			service := New(controller, engine, projectEngine, tc.writes)
			serverTransport, clientTransport := mcp.NewInMemoryTransports()
			session, err := service.Connect(t.Context(), serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { session.Close() })
			client := mcp.NewClient(&mcp.Implementation{Name: "workflow-test", Version: "1"}, nil)
			conn, err := client.Connect(t.Context(), clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { conn.Close() })

			tools, err := conn.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			index := slices.IndexFunc(tools.Tools, func(tool *mcp.Tool) bool { return tool.Name == "audacity_capabilities" })
			if index < 0 || tools.Tools[index].Annotations == nil || !tools.Tools[index].Annotations.ReadOnlyHint {
				t.Fatal("preflight tool is missing or writable", tools)
			}
			result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: "audacity_capabilities"})
			if err != nil || result == nil || result.IsError {
				t.Fatal(result, err)
			}
			data, err := json.Marshal(result.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{worker, "/private/incompatible-worker", "/private/unavailable-library", "987654321"} {
				if strings.Contains(string(data), private) {
					t.Fatalf("capabilities leaked %q: %s", private, data)
				}
			}
			var report capabilityReport
			if err := json.Unmarshal(data, &report); err != nil {
				t.Fatal(err)
			}
			if tc.writes {
				checkAvailability(t, report.WAV.Process, "")
				checkAvailability(t, report.Projects.Process, tc.workerReason)
				checkAvailability(t, report.Projects.History, tc.workerReason)
				checkAvailability(t, report.Desktop.Invoke, tc.desktopReason)
			} else {
				checkAvailability(t, report.WAV.Process, "writes_disabled")
				checkAvailability(t, report.Projects.Process, "writes_disabled")
				checkAvailability(t, report.Projects.History, "writes_disabled")
				checkAvailability(t, report.Desktop.Invoke, "writes_disabled")
			}
			checkAvailability(t, report.Projects.Inspect, tc.workerReason)
			checkAvailability(t, report.Desktop.Inspect, tc.desktopReason)
			if report.Projects.Worker.ExpectedProtocolVersion != "1" ||
				(tc.workerReason == "" && report.Projects.Worker.ProtocolVersion != "1") ||
				(tc.workerReason != "" && report.Projects.Worker.ProtocolVersion != "") ||
				report.Projects.Worker.Reason != tc.workerReason {
				t.Fatal(report.Projects.Worker)
			}
			wantPermission := "denied"
			if tc.trusted {
				wantPermission = "granted"
			}
			if report.Desktop.Accessibility != wantPermission {
				t.Fatal(report.Desktop)
			}
			if report.WAV.Limits != engine.Limits() || report.Projects.Limits != projectEngine.Limits() ||
				len(report.WAV.InputFormats) != 4 || !slices.Equal(report.Projects.InputFormats, []string{".aup3", ".aup4"}) {
				t.Fatal("unexpected formats or limits", report)
			}
		})
	}
}

func checkAvailability(t *testing.T, got availability, reason string) {
	t.Helper()
	if got.Available != (reason == "") || got.Reason != reason || (reason != "" && got.SetupHint == "") {
		t.Fatalf("availability %+v, wanted reason %q", got, reason)
	}
}
