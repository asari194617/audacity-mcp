package command

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/asari194617/audacity-tools/internal/transport"
)

func TestTransportJSONLinesSession(t *testing.T) {
	app := App{Audio: audio.NewEngine(), Projects: projects.NewEngine("")}
	in := strings.NewReader("{\"action\":\"status\"}\n{\"action\":\"load\",\"input\":\"source.wav\",\"observation_id\":\"stale\"}\n{invalid}\n{\"action\":\"status\"}\n")
	var out, diagnostics bytes.Buffer
	if code := app.Run(t.Context(), []string{"transport"}, in, &out, &diagnostics); code != 0 {
		t.Fatal(code, diagnostics.String())
	}
	decoder := json.NewDecoder(&out)
	var results [4]transport.Result
	for i := range results {
		if err := decoder.Decode(&results[i]); err != nil {
			t.Fatal(err)
		}
	}
	id := results[0].State.ObservationID
	if id == "" || results[0].Status != jobs.Succeeded || results[1].ErrorCode != "stale_observation" ||
		results[2].Status != jobs.Invalid || results[3].State.ObservationID != id {
		t.Fatal(results)
	}
}
