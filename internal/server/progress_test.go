package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type wireLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *wireLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *wireLog) progress(t *testing.T) []mcp.ProgressNotificationParams {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()

	var updates []mcp.ProgressNotificationParams
	for line := range strings.SplitSeq(l.buf.String(), "\n") {
		data, read := strings.CutPrefix(line, "read: ")
		if !read {
			continue
		}
		var message struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(data), &message); err != nil {
			t.Fatal(err)
		}
		if message.Method == "notifications/progress" {
			var params mcp.ProgressNotificationParams
			if err := json.Unmarshal(message.Params, &params); err != nil {
				t.Fatal(err)
			}
			updates = append(updates, params)
		}
	}
	return updates
}

func connectBatchClient(t *testing.T, ctx context.Context, server *mcp.Server, opts *mcp.ClientOptions, log *wireLog) *mcp.ClientSession {
	t.Helper()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	session, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, opts)
	conn, err := client.Connect(ctx, &mcp.LoggingTransport{Transport: clientTransport, Writer: log}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func TestBatchProgressWithAndWithoutToken(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dir := t.TempDir()
	input := filepath.Join(dir, "source.wav")
	// RIFF WAV with one signed 16-bit mono frame at 48000 Hz.
	wav := []byte("RIFF\x26\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x80\xbb\x00\x00\x00\x77\x01\x00\x02\x00\x10\x00data\x02\x00\x00\x00\x00\x00")
	if err := os.WriteFile(input, wav, 0600); err != nil {
		t.Fatal(err)
	}
	server := New(desktop.New(desktop.Native{}), audio.NewEngine(), projects.NewEngine(""), true)
	var log wireLog
	conn := connectBatchClient(t, ctx, server, nil, &log)

	for _, withToken := range []bool{false, true} {
		var jobs []audio.Job
		for i := range 12 {
			jobs = append(jobs, audio.Job{
				Input:  input,
				Output: filepath.Join(dir, fmt.Sprintf("%t-%d.wav", withToken, i)),
			})
		}
		params := &mcp.CallToolParams{Name: "audacity_process_batch", Arguments: audio.Batch{Jobs: jobs, Workers: 4}}
		if withToken {
			params.SetProgressToken(0)
		}
		started := time.Now()
		result, err := conn.CallTool(ctx, params)
		if err != nil || result.IsError {
			t.Fatal(result, err)
		}
		data, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var batch audio.BatchResult
		if err := json.Unmarshal(data, &batch); err != nil || batch.Failed() || len(batch.Jobs) != len(jobs) {
			t.Fatalf("unexpected WAV result: %s, %v", data, err)
		}
		updates := log.progress(t)
		if withToken {
			assertBatchProgress(t, updates, float64(0), float64(len(jobs)))
			// One update for each first phase, the final update, and any
			// rate-limited updates during the call.
			if limit := 6 + int(time.Since(started)/progressInterval); len(updates) > limit {
				t.Fatalf("received %d progress notifications, expected at most %d", len(updates), limit)
			}
			for _, phrase := range []string{"Queued", "running", "rendering WAV", "publishing", "finished"} {
				if !slices.ContainsFunc(updates, func(update mcp.ProgressNotificationParams) bool {
					return strings.Contains(update.Message, phrase)
				}) {
					t.Errorf("missing %q in %+v", phrase, updates)
				}
			}
			if updates[len(updates)-1].Progress != float64(len(jobs)) {
				t.Fatalf("batch did not report its final progress: %+v", updates)
			}
		} else if len(updates) != 0 {
			t.Fatalf("request without a token received progress: %+v", updates)
		}
		if _, err := conn.ListTools(ctx, nil); err != nil {
			t.Fatal(err)
		}
		if after := log.progress(t); len(after) != len(updates) {
			t.Fatalf("received progress after the result: %+v", after[len(updates):])
		}
	}
}

func assertBatchProgress(t *testing.T, updates []mcp.ProgressNotificationParams, token any, total float64) {
	t.Helper()
	if len(updates) < 2 || updates[0].Progress != 0 {
		t.Fatalf("missing queued or subsequent progress: %+v", updates)
	}
	last := -1.0
	for _, update := range updates {
		if update.ProgressToken != token || update.Progress <= last || update.Progress > total || update.Total != total {
			t.Fatalf("unexpected progress after %g: %+v", last, update)
		}
		last = update.Progress
	}
}

func TestBatchCancellationKeepsPublishedProject(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	dir := t.TempDir()
	input := filepath.Join(dir, "source.aup4")
	if err := os.WriteFile(input, []byte("project source"), 0600); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(dir, "worker")
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(executable, "'", "'\"'\"'") + "' -test.run='^TestProgressWorker$' -- \"$@\"\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	server := New(desktop.New(desktop.Native{}), audio.NewEngine(), projects.NewEngine(worker), true)
	handled := make(chan error, 1)
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			if method == "tools/call" {
				handled <- ctx.Err()
			}
			return result, err
		}
	})
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var log wireLog
	conn := connectBatchClient(t, ctx, server, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			if strings.Contains(req.Params.Message, "Job 2 exporting WAV") {
				cancel()
			}
		},
	}, &log)

	published := filepath.Join(dir, "published.aup4")
	unpublished := filepath.Join(dir, "cancelled.wav")
	unstarted := filepath.Join(dir, "unstarted.aup4")
	params := &mcp.CallToolParams{Name: "audacity_process_projects", Arguments: projects.Batch{Workers: 1, Jobs: []projects.Job{
		{Input: input, OutputProject: published},
		{Input: input, OutputWAV: unpublished},
		{Input: input, OutputProject: unstarted},
	}}}
	params.SetProgressToken("cancel-project-batch")
	if result, err := conn.CallTool(callCtx, params); result != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected a cancelled call, got %v, %v", result, err)
	}
	select {
	case err := <-handled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("server did not observe MCP cancellation: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("server did not stop the cancelled batch")
	}

	if publishedData, err := os.ReadFile(published); err != nil || string(publishedData) != "published project" {
		t.Fatalf("completed output: %q, %v", publishedData, err)
	}
	for _, path := range []string{unpublished, unstarted} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cancelled output %q: %v", path, err)
		}
	}
	if staged, err := filepath.Glob(filepath.Join(dir, ".audacity-project-*")); err != nil || len(staged) > 0 {
		t.Fatalf("worker staging was not cleaned up: %v, %v", staged, err)
	}
	if _, err := conn.ListTools(ctx, nil); err != nil {
		t.Fatal(err)
	}
	updates := log.progress(t)
	assertBatchProgress(t, updates, "cancel-project-batch", 3)
	if last := updates[len(updates)-1]; !strings.Contains(last.Message, "Job 2 exporting WAV (50%)") {
		t.Fatalf("unexpected progress around cancellation: %+v", updates)
	}
}

func TestProgressWorker(t *testing.T) {
	separator := slices.Index(os.Args, "--")
	if separator < 0 {
		return
	}
	args := os.Args[separator+1:]
	if slices.Equal(args, []string{"--protocol-version"}) {
		fmt.Println("1")
		os.Exit(0)
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		Project      string `json:"staged_project"`
		WAV          string `json:"staged_wave"`
		ReportExport bool   `json:"report_export_progress"`
	}
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatal(err)
	}
	if request.WAV != "" {
		if !request.ReportExport {
			t.Fatal("worker was not asked to report export progress")
		}
		if err := os.WriteFile(request.WAV, []byte("staged audio"), 0600); err != nil {
			t.Fatal(err)
		}
		fmt.Println("audacity-export-progress 50")
		time.Sleep(15 * time.Second)
		t.Fatal("worker was not cancelled")
	}
	if err := os.WriteFile(request.Project, []byte("published project"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(args[1], []byte(`{"sample_rate":48000,"tracks":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}
