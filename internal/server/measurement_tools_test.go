package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMeasurementToolsRespectScopeAndWriteOptIn(t *testing.T) {
	t.Setenv("AUDACITY_MCP_REDUCED_DETAIL", "0")
	input, ledger, elsewhere := t.TempDir(), t.TempDir(), t.TempDir()
	plan, source := filepath.Join(input, "plan.json"), filepath.Join(input, "source.wav")
	detail := []byte(`{"version":1,"points":[{"measurement_id":"p1","target_frequency_hz":1000}]}`)
	if err := os.WriteFile(plan, detail, 0600); err != nil {
		t.Fatal(err)
	}
	wav, err := os.ReadFile("../../testdata/wavs/stereo-pcm16.wav")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, wav, 0600); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{input, ledger}, []string{ledger})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(policy.Close)
	engine := audio.NewEngineWithScope(policy)
	project := projects.NewEngine(filepath.Join(input, "missing-worker"))
	conn := connect(t, New(engine, project, true))
	check := func(name string, args map[string]any, failed bool) *mcp.CallToolResult {
		t.Helper()
		result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError != failed {
			t.Fatalf("call %s = %+v, %v", name, result, err)
		}
		return result
	}
	const initName = "audacity_init_measurement_ledger"
	check(initName, map[string]any{"directory": input, "plan_path": plan}, true)
	check(initName, map[string]any{"directory": ledger, "plan_path": filepath.Join(elsewhere, "plan.json")}, true)
	check(initName, map[string]any{"directory": ledger, "plan_path": plan}, false)
	const addName = "audacity_add_measurement_attempt"
	arguments := map[string]any{
		"directory": ledger, "measurement_id": "p1", "attempt_id": "take-1", "captured_at": "2026-12-25T04:04:00Z",
		"wav_path": filepath.Join(elsewhere, "source.wav"), "analysis": map[string]any{"status": "passed", "result": map[string]any{"measurements": []map[string]any{{"channel": 0}}}},
		"readings": map[string]any{"actual_frequency": map[string]any{"value": 1004.5, "unit": "Hz"}},
	}
	check(addName, arguments, true)
	arguments["wav_path"] = source
	analysis := arguments["analysis"]
	delete(arguments, "analysis")
	check(addName, arguments, false)
	const reviewName = "audacity_review_measurement_attempt"
	review := map[string]any{"directory": ledger, "measurement_id": "p1", "attempt_id": "take-1", "analysis": analysis}
	check(reviewName, review, false)
	check(reviewName, review, false)
	const statusName = "audacity_measurement_ledger_pending"
	check(statusName, map[string]any{"directory": elsewhere}, true)
	check(statusName, map[string]any{"directory": ledger}, false)
	check("audacity_measurement_ledger_history", map[string]any{"directory": ledger, "measurement_id": "p1", "limit": 1}, false)
	const exportName = "audacity_export_measurement_ledger"
	check(exportName, map[string]any{"directory": ledger, "output": filepath.Join(input, "summary.csv")}, true)
	check(exportName, map[string]any{"directory": ledger, "output": filepath.Join(ledger, "summary.csv")}, false)

	readonly := connect(t, New(engine, project, false))
	assertToolCall(t, readonly, mcp.CallToolParams{Name: statusName, Arguments: map[string]any{"directory": ledger}}, true, "")
	for _, name := range []string{initName, addName, reviewName, exportName} {
		assertToolCall(t, readonly, mcp.CallToolParams{Name: name}, false, "")
	}
}
