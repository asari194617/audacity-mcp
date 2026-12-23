package server_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
)

func TestProjectEditFailuresInCLIAndMCP(t *testing.T) {
	dir := t.TempDir()
	input, worker := filepath.Join(dir, "source.aup3"), filepath.Join(dir, "worker")
	if err := os.WriteFile(input, nil, 0600); err != nil {
		t.Fatal(err)
	}
	// Leave staged output and untrusted diagnostics even for failed edits.
	// Simulate a crash after writing an otherwise recognizable failure.
	const script = `#!/bin/sh
set -eu
if [ "$1" = --protocol-version ]; then
    echo 1
    exit 0
fi
target=$(sed -n 's/.*"staged_wave":"\([^"]*\)".*/\1/p' "$1")
echo staged > "$target"
echo 'private worker stderr: split position must be inside an audio clip' >&2
case "$(cat "$1")" in
    *'"track":9'*) echo '{"error":{"reason":"track_not_found","edit_index":0,"message":"private worker message"}}' > "$2" ;;
    *'"track":8'*) echo '{"error":{"reason":"private worker reason","edit_index":0}}' > "$2" ;;
    *'"track":7'*) exit 1 ;; # Older worker
    *'"track":6'*) echo '{"error":{"reason":"track_not_found","edit_index":0}}' > "$2"; kill -KILL "$$" ;;
    *) echo '{"error":{"reason":"invalid_split_point","edit_index":1},"saved_project":"private worker path"}' > "$2" ;;
esac
exit 1
`
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	app := command.App{Audio: audio.NewEngine(), Projects: projects.NewEngineWithDebug(worker, dir)}
	conn := connectJobClient(t, app)
	batch := projects.Batch{}
	for _, track := range []int{9, 0, 8, 7, 6} {
		split := 0.5
		batch.Jobs = append(batch.Jobs, projects.Job{
			Input: input, OutputWAV: filepath.Join(dir, fmt.Sprintf("track-%d.wav", track)),
			Edits: []projects.Edit{{Track: &track, Mute: new(bool)}, {Track: &track, SplitAtSeconds: &split}},
		})
	}
	data, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	var out, diagnostics bytes.Buffer
	if code := app.Run(t.Context(), []string{"projects", "-"}, bytes.NewReader(data), &out, &diagnostics); code != 1 || diagnostics.Len() != 0 {
		t.Fatalf("unexpected CLI exit %d, stderr %q", code, diagnostics.String())
	}
	reply := callJobTool(t, conn, "audacity_process_projects", string(data))
	encoded, err := json.Marshal(reply)
	if err != nil || !reply.IsError || strings.Contains(string(encoded)+out.String(), "private worker") {
		t.Fatalf("unexpected MCP or CLI diagnostics: %s %s %v", encoded, out.String(), err)
	}
	cli := decodeJSON[projects.BatchResult](t, json.RawMessage(out.Bytes()))
	mcp := decodeJSON[projects.BatchResult](t, reply.StructuredContent)
	for _, result := range []projects.BatchResult{cli, mcp} {
		if result.Status != jobs.Failed || len(result.Jobs) != len(batch.Jobs) {
			t.Fatal(result)
		}
		for i, code := range []jobs.Code{jobs.TrackNotFound, jobs.InvalidSplitPoint, jobs.WorkerFailed, jobs.WorkerFailed, jobs.WorkerFailed} {
			job := result.Jobs[i]
			if job.ErrorCode != code || job.Error == "" || job.Status != jobs.Failed || job.Published != (jobs.Artifacts{}) {
				t.Fatal(job)
			}
			if code == jobs.WorkerFailed {
				if job.EditIndex != nil || job.Error != "Audacity project worker failed" {
					t.Fatal(job)
				}
			} else if job.EditIndex == nil || *job.EditIndex != i {
				t.Fatalf("expected edit_index %d, got %+v", i, job)
			}
			if _, err := os.Lstat(batch.Jobs[i].OutputWAV); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("failed edit published output", job, err)
			}
		}
	}
}
