package server_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
)

func TestPreviewRequestParity(t *testing.T) {
	dir := t.TempDir()
	input, err := filepath.Abs("../../testdata/wavs/stereo-pcm16.wav")
	if err != nil {
		t.Fatal(err)
	}
	app := command.App{Audio: audio.NewEngine(), Projects: projects.NewEngine("")}
	conn := connectJobClient(t, app)
	manifest := func(prefix string) string {
		// The source contains two stereo frames at 22050 Hz.
		return fmt.Sprintf(`{"jobs":[
			{"input":%[1]q,"output":%[2]q,"preview":{"start_seconds":0.000045,"end_seconds":0.00009}},
			{"input":%[1]q,"output":%[3]q,"preview":{"start_seconds":0}}
		]}`, input, filepath.Join(dir, prefix+".wav"), filepath.Join(dir, prefix+"-invalid.wav"))
	}
	cli := runManifest[audio.BatchResult](t, app, "batch", manifest("cli"), 1)
	reply := callJobTool(t, conn, "audacity_process_batch", manifest("mcp"))
	if reply.IsError {
		t.Fatal(reply.Content)
	}
	mcp := decodeJSON[audio.BatchResult](t, reply.StructuredContent)
	for _, result := range []audio.BatchResult{cli, mcp} {
		if result.Status != jobs.Partial || len(result.Jobs) != 2 ||
			result.Jobs[0].Frames != 1 || result.Jobs[0].Preview == nil ||
			*result.Jobs[0].Preview != (audio.PreviewResult{StartFrame: 1, EndFrame: 2}) ||
			result.Jobs[1].ErrorCode != jobs.InvalidJob || result.Jobs[1].Published.WAV != "" {
			t.Fatalf("unexpected preview result: %+v", result)
		}
	}
}
