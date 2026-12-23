package server

import (
	"encoding/json"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/asari194617/audacity-tools/internal/transport"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTransportMCPPermissionsAndGuard(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		wav, project := audio.NewEngine(), projects.NewEngine("")
		player := transport.New(wav, project)
		t.Cleanup(player.Close)
		conn := connect(t, NewWithOptions(desktop.New(trustedDesktop{}), wav, project, Options{FileOutput: enabled, Transport: player}))
		status, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: "audacity_transport_status"})
		if err != nil || status.IsError {
			t.Fatal(status, err)
		}
		data, err := json.Marshal(status.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var state transport.State
		if err := json.Unmarshal(data, &state); err != nil || state.ObservationID == "" || state.Mode != "empty" {
			t.Fatal(state, err)
		}

		call := mcp.CallToolParams{Name: "audacity_transport", Arguments: transport.Request{Action: "play", ObservationID: "stale"}}
		assertToolCall(t, conn, call, enabled, "stale_observation")
		if !enabled {
			continue
		}
		result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: "audacity_transport", Arguments: transport.Request{Action: "play", ObservationID: state.ObservationID}})
		if err != nil || !result.IsError {
			t.Fatal(result, err)
		}
		data, err = json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var failed transport.Result
		if err := json.Unmarshal(data, &failed); err != nil || failed.ErrorCode != jobs.InvalidJob || failed.State.ObservationID != state.ObservationID {
			t.Fatal(failed, err)
		}
	}
}
