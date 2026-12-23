package server_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/projects"
)

func TestProjectRealtimeEffectDiscoveryCLIAndMCPParity(t *testing.T) {
	worker := filepath.Join(t.TempDir(), "worker")
	const script = `#!/bin/sh
case "$1" in
--protocol-version) echo 1;;
--features) echo 'realtime_effects realtime_effect_catalog';;
--list-realtime-effects)
    echo '{"effects":[{"id":"native-id","name":"Native effect","track":true,"master":true,"parameters":[{"name":"Gain","type":"number","default":"-6","minimum":-30,"maximum":30,"unit":"dB"}]}]}';;
*) exit 2;;
esac
`
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	app := command.App{Audio: audio.NewEngine(), Projects: projects.NewEngine(worker)}
	conn := connectJobClient(t, app)
	var stdout, diagnostics bytes.Buffer
	if code := app.Run(t.Context(), []string{"project-effects"}, nil, &stdout, &diagnostics); code != 0 {
		t.Fatalf("project-effects exit code %d: %s", code, diagnostics.String())
	}
	var cli projects.RealtimeEffectCatalog
	if err := json.Unmarshal(stdout.Bytes(), &cli); err != nil {
		t.Fatal(err)
	}
	reply := callJobTool(t, conn, "audacity_list_project_realtime_effects", "{}")
	if reply.IsError {
		t.Fatal(reply.Content)
	}
	result := decodeJSON[projects.RealtimeEffectCatalog](t, reply.StructuredContent)
	if !result.Available || !reflect.DeepEqual(cli, result) {
		t.Fatalf("project effect discovery CLI/MCP mismatch: %+v vs %+v", cli, result)
	}
}
