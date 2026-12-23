package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestStructuredBatchOutcomes(t *testing.T) {
	dir := t.TempDir()
	conn := connect(t, New(desktop.New(trustedDesktop{}), audio.NewEngine(), projects.NewEngine(filepath.Join(dir, "missing-worker")), true))
	unavailable := callBatch(t, conn, "audacity_inspect_projects", ProjectInspection{Inputs: []string{filepath.Join(dir, "project.aup4")}}, true)
	if unavailable.Status != jobs.Failed || unavailable.ErrorCode != jobs.WorkerUnavailable ||
		len(unavailable.Jobs) != 1 || unavailable.Jobs[0].ErrorCode != jobs.WorkerUnavailable {
		t.Fatalf("%+v", unavailable)
	}
	failed := callBatch(t, conn, "audacity_process_batch", audio.Batch{
		Jobs: []audio.Job{{Input: filepath.Join(dir, "missing.wav"), Output: filepath.Join(dir, "never-created.wav")}},
	}, true)
	if failed.Status != jobs.Failed || len(failed.Jobs) != 1 || failed.Jobs[0].ErrorCode != jobs.InputNotFound ||
		failed.Jobs[0].Requested.WAV != filepath.Join(dir, "never-created.wav") || failed.Jobs[0].Published != (jobs.Artifacts{}) {
		t.Fatalf("%+v", failed)
	}
	invalid := callBatch(t, conn, "audacity_process_batch", audio.Batch{Jobs: []audio.Job{}}, true)
	if invalid.Status != jobs.Invalid || invalid.ErrorCode != jobs.InvalidBatch || len(invalid.Jobs) != 0 {
		t.Fatalf("%+v", invalid)
	}
	testMixedBatch(t, conn)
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
