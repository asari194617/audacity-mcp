package server_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWAVDryRunCLIAndMCP(t *testing.T) {
	t.Setenv("AUDACITY_MCP_REDUCED_DETAIL", "0")
	app := command.App{Audio: audio.NewEngine(), Projects: projects.NewEngine("")}
	conn := connectJobClient(t, app)
	source, err := filepath.Abs("../../testdata/wavs/stereo-pcm16.wav")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	manifest := fmt.Sprintf(`{"dry_run":true,"jobs":[
		{"id":"ok","input":%[1]q,"output":%[2]q},
		{"id":"invalid","input":%[1]q,"output":%[3]q,"end_seconds":0}
	]}`, source, filepath.Join(dir, "ready.wav"), filepath.Join(dir, "bad.wav"))
	cli := runManifest[audio.BatchResult](t, app, "batch", manifest, 1)
	response := callJobTool(t, conn, "audacity_process_batch", manifest)
	got := decodeJSON[audio.BatchResult](t, response.StructuredContent)
	if response.IsError || !reflect.DeepEqual(got, cli) || !got.DryRun || got.Status != jobs.Partial ||
		len(got.Jobs) != 2 || got.Jobs[0].ID != "ok" || got.Jobs[0].Published != (jobs.Artifacts{}) ||
		got.Jobs[1].ErrorCode != jobs.InvalidJob || len(got.Jobs[1].Checks) == 0 {
		t.Fatal(got, cli)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}

	t.Setenv("AUDACITY_MCP_REDUCED_DETAIL", "1")
	reduced := callJobTool(t, connectJobClient(t, app), "audacity_process_batch", manifest)
	text := reduced.Content[0].(*mcp.TextContent).Text
	if strings.Contains(text, dir) || strings.Contains(text, source) || !strings.Contains(text, "invalid_job") {
		t.Fatal(text)
	}
}
