package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/desktop"
	"github.com/asari194617/audacity-mcp/internal/jobs"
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
		unavailable := callBatch(t, conn, "audacity_inspect_projects", ProjectInspection{Inputs: []string{"project.aup4"}}, true)
		if unavailable.Status != jobs.Failed || unavailable.ErrorCode != jobs.WorkerUnavailable ||
			len(unavailable.Jobs) != 1 || unavailable.Jobs[0].ErrorCode != jobs.WorkerUnavailable {
			t.Fatalf("%+v", unavailable)
		}
		if writes {
			failed := callBatch(t, conn, "audacity_process_batch", audio.Batch{
				Jobs: []audio.Job{{Input: "missing.wav", Output: "never-created.wav"}},
			}, true)
			if failed.Status != jobs.Failed || len(failed.Jobs) != 1 || failed.Jobs[0].ErrorCode != jobs.InputNotFound ||
				failed.Jobs[0].Requested.WAV != "never-created.wav" || failed.Jobs[0].Published != (jobs.Artifacts{}) {
				t.Fatalf("%+v", failed)
			}
			invalid := callBatch(t, conn, "audacity_process_batch", audio.Batch{Jobs: []audio.Job{}}, true)
			if invalid.Status != jobs.Invalid || invalid.ErrorCode != jobs.InvalidBatch || len(invalid.Jobs) != 0 {
				t.Fatalf("%+v", invalid)
			}
			testMixedBatch(t, conn)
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

type batchReply struct {
	jobs.Outcome
	Jobs []jobs.JobOutcome
}

func callBatch(t *testing.T, conn *mcp.ClientSession, name string, arguments any, isError bool) batchReply {
	t.Helper()
	result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil || result.IsError != isError || result.StructuredContent == nil {
		t.Fatal(result, err)
	}
	if len(result.Content) != 1 {
		t.Fatalf("expected one text fallback, got %v", result.Content)
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok || !json.Valid([]byte(text.Text)) {
		t.Fatal(result.Content)
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var reply batchReply
	if err := json.Unmarshal(data, &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func testMixedBatch(t *testing.T, conn *mcp.ClientSession) {
	t.Helper()
	dir := t.TempDir()
	input, output := filepath.Join(dir, "input.wav"), filepath.Join(dir, "output.wav")
	// One 16-bit mono PCM sample at 8 kHz.
	wave := "RIFF&\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00@\x1f\x00\x00" +
		"\x80>\x00\x00\x02\x00\x10\x00data\x02\x00\x00\x00\x00 "
	if err := os.WriteFile(input, []byte(wave), 0600); err != nil {
		t.Fatal(err)
	}
	reply := callBatch(t, conn, "audacity_process_batch", audio.Batch{Jobs: []audio.Job{
		{ID: "ready", Input: input, Output: output},
		{ID: "missing", Input: filepath.Join(dir, "missing.wav"), Output: filepath.Join(dir, "pending.wav")},
	}}, false)
	if reply.Status != jobs.Partial || len(reply.Jobs) != 2 || reply.Jobs[0].ID != "ready" ||
		reply.Jobs[0].Status != jobs.Succeeded || reply.Jobs[0].Published.WAV != output ||
		reply.Jobs[1].Status != jobs.Failed || reply.Jobs[1].ErrorCode != jobs.InputNotFound {
		t.Fatalf("%+v", reply)
	}
}
