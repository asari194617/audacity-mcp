package server_test

import (
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
)

func TestNormalizationRequestParity(t *testing.T) {
	dir := t.TempDir()
	input, err := filepath.Abs("../../testdata/wavs/stereo-pcm16.wav")
	if err != nil {
		t.Fatal(err)
	}
	app := command.App{Audio: audio.NewEngine(), Projects: projects.NewEngine("")}
	conn := connectJobClient(t, app)
	manifest := func(prefix string) string {
		return fmt.Sprintf(`{"jobs":[
			{"input":%[1]q,"output":%[2]q,"normalization":{"mode":"peak","target":0,"peak_ceiling_dbfs":-1}},
			{"input":%[1]q,"output":%[3]q,"normalization":{"mode":"peak"}}
		]}`, input, filepath.Join(dir, prefix+".wav"), filepath.Join(dir, prefix+"-invalid.wav"))
	}
	cli := runManifest[audio.BatchResult](t, app, "batch", manifest("cli"), 1)
	reply := callJobTool(t, conn, "audacity_process_batch", manifest("mcp"))
	if reply.IsError {
		t.Fatal(reply.Content)
	}
	mcp := decodeJSON[audio.BatchResult](t, reply.StructuredContent)
	for _, batch := range []audio.BatchResult{cli, mcp} {
		if batch.Status != jobs.Partial || len(batch.Jobs) != 2 || batch.Jobs[0].Published.WAV == "" ||
			batch.Jobs[1].ErrorCode != jobs.InvalidJob || batch.Jobs[1].Published.WAV != "" {
			t.Fatalf("unexpected jobs: %+v", batch)
		}
		r := batch.Jobs[0].Normalization
		if r == nil || r.Mode != "peak" || !r.CeilingLimited || r.AchievedLevel == nil || math.Abs(*r.AchievedLevel+1) > 1e-5 {
			t.Fatalf("unexpected normalization: %+v", r)
		}
	}
	if !reflect.DeepEqual(cli.Jobs[0].Normalization, mcp.Jobs[0].Normalization) {
		t.Fatal("CLI and MCP returned different normalization measurements")
	}
}
