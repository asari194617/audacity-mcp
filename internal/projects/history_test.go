package projects

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func historyAction(t *testing.T, engine *Engine, request HistoryRequest) HistoryResult {
	t.Helper()
	result, err := engine.History(t.Context(), request)
	if err != nil || result.Status != jobs.Succeeded || result.State == nil {
		t.Fatalf("%s: %+v, %v", request.Action, result, err)
	}
	return result
}

func historyTransition(state *HistoryState, action string) HistoryRequest {
	return HistoryRequest{Action: action, State: state, ExpectedObservationID: state.ObservationID}
}

func historyEdit(state *HistoryState, output string) HistoryRequest {
	request := historyTransition(state, "apply")
	track, name := 0, "Renamed"
	request.Edits = []Edit{{Track: &track, Name: &name}}
	request.OutputProject, request.Description = output, "Rename track"
	return request
}

func TestHeadlessProjectHistoryTransitions(t *testing.T) {
	dir := t.TempDir()
	input, initial, edited, branch := filepath.Join(dir, "input.aup3"), filepath.Join(dir, "first.aup4"), filepath.Join(dir, "second.aup4"), filepath.Join(dir, "branch.aup4")
	files(t, input)
	worker := testWorker(t)
	engine := NewEngine(worker)
	first := historyAction(t, engine, HistoryRequest{Action: "begin", Input: input, OutputProject: initial})
	if first.CanUndo || first.CanRedo || first.PublishedProject != initial || first.State.Revision != 1 || !validHistoryDigest(first.State.Snapshots[0].SHA256) {
		t.Fatal(first)
	}
	// A state can cross process lifetimes via JSON, without a server cache.
	encoded, err := json.Marshal(first.State)
	if err != nil {
		t.Fatal(err)
	}
	var restored HistoryState
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}
	second := historyAction(t, NewEngine(worker), historyEdit(&restored, edited))
	if !second.CanUndo || second.CanRedo || second.State.CurrentIndex != 1 || second.State.Snapshots[1].Description != "Rename track" {
		t.Fatal(second)
	}
	stale := historyTransition(second.State, "undo")
	stale.ExpectedObservationID = first.State.ObservationID
	if result, _ := engine.History(t.Context(), stale); result.ErrorCode != staleHistoryCode {
		t.Fatalf("stale result: %+v", result)
	}
	undo := historyAction(t, engine, historyTransition(second.State, "undo"))
	if undo.CanUndo || !undo.CanRedo || undo.PublishedProject != "" || undo.State.Snapshots[undo.State.CurrentIndex].Project != initial {
		t.Fatal(undo)
	}
	redo := historyAction(t, engine, historyTransition(undo.State, "redo"))
	if !redo.CanUndo || redo.CanRedo || redo.State.Snapshots[redo.State.CurrentIndex].Project != edited || redo.State.ObservationID == second.State.ObservationID {
		t.Fatal(redo)
	}
	status := historyAction(t, engine, HistoryRequest{Action: "status", State: redo.State, IncludeProjectDetails: true})
	if status.State.ObservationID != redo.State.ObservationID || status.ProjectDetails == nil || status.ProjectDetails.SampleRate != 48000 {
		t.Fatal(status)
	}
	newBranch := historyAction(t, engine, historyEdit(undo.State, branch))
	if newBranch.CanRedo || newBranch.State.Snapshots[1].Project != branch || second.State.Snapshots[1].Project != edited || undo.State.Snapshots[1].Project != edited {
		t.Fatal(newBranch, second, undo)
	}
	if result, _ := engine.History(t.Context(), historyTransition(newBranch.State, "redo")); result.ErrorCode != noHistoryCode {
		t.Fatal(result)
	}
	if result, _ := engine.History(t.Context(), historyEdit(newBranch.State, edited)); result.ErrorCode != jobs.OutputExists {
		t.Fatalf("existing output result: %+v", result)
	}
	for _, path := range []string{initial, edited, branch} {
		if data, err := os.ReadFile(path); err != nil || string(data) != "saved project" {
			t.Fatal(path, string(data), err)
		}
	}
	if data, err := os.ReadFile(input); err != nil || string(data) != "untouched input" {
		t.Fatal(string(data), err)
	}
}

func TestHistoryAfterUnrestrictedInspection(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "history-inspection-input.aup4")
	initial := filepath.Join(dir, "history-inspection-initial.aup4")
	edited := filepath.Join(dir, "history-inspection-edited.aup4")
	files(t, input)
	engine := NewEngine(testWorker(t))
	inspect := func(path string, dryRun bool) {
		t.Helper()
		job := Job{Input: path}
		if dryRun {
			job.OutputProject = filepath.Join(dir, "dry-run-output.aup4")
		}
		result, err := engine.Run(t.Context(), Batch{Jobs: []Job{job}, DryRun: dryRun})
		if err != nil || result.Failed() {
			t.Fatal(result, err)
		}
		for _, suffix := range sqliteSidecars {
			if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("inspection left source sidecar %s: %v", path+suffix, err)
			}
		}
	}
	inspect(input, false)
	first := historyAction(t, engine, HistoryRequest{Action: "begin", Input: input, OutputProject: initial})
	inspect(initial, true)
	second := historyAction(t, engine, historyEdit(first.State, edited))
	inspect(edited, false)
	undo := historyAction(t, engine, historyTransition(second.State, "undo"))
	redo := historyAction(t, engine, historyTransition(undo.State, "redo"))
	if !redo.CanUndo || redo.CanRedo || redo.State.Snapshots[1].Project != edited {
		t.Fatal(redo)
	}
	for path, expected := range map[string]string{input: "untouched input", initial: "saved project", edited: "saved project"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != expected {
			t.Fatal(path, string(data), err)
		}
	}
}

func TestHistoryDetectsSnapshotChangesAndSidecars(t *testing.T) {
	dir := t.TempDir()
	input, initial, edited, next := filepath.Join(dir, "input.aup3"), filepath.Join(dir, "first.aup4"), filepath.Join(dir, "second.aup4"), filepath.Join(dir, "third.aup4")
	files(t, input)
	engine := NewEngine(testWorker(t))
	first := historyAction(t, engine, HistoryRequest{Action: "begin", Input: input, OutputProject: initial})
	second := historyAction(t, engine, historyEdit(first.State, edited))
	if err := os.Remove(initial); err != nil {
		t.Fatal(err)
	}
	if result, _ := engine.History(t.Context(), historyEdit(second.State, initial)); result.ErrorCode != jobs.OutputExists {
		t.Fatalf("reused missing history path: %+v", result)
	}
	if _, err := os.Lstat(initial); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected output", err)
	}
	if err := os.WriteFile(initial, []byte("saved project"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(edited, []byte("changed project"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, request := range []HistoryRequest{
		{Action: "status", State: second.State},
		historyTransition(second.State, "undo"), historyEdit(second.State, next),
	} {
		if result, _ := engine.History(t.Context(), request); result.ErrorCode != changedHistoryCode {
			t.Fatalf("%s: %+v", request.Action, result)
		}
	}
	if _, err := os.Lstat(next); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected output", err)
	}
	if err := os.WriteFile(edited, []byte("saved project"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(initial+"-wal", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if result, _ := engine.History(t.Context(), historyTransition(second.State, "undo")); result.ErrorCode != jobs.InputUnreadable {
		t.Fatalf("undo into open snapshot: %+v", result)
	}
	modified := *second.State
	modified.CurrentIndex = 0
	if result, _ := engine.History(t.Context(), HistoryRequest{Action: "status", State: &modified}); result.ErrorCode != staleHistoryCode {
		t.Fatal(result)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if result, _ := engine.History(ctx, historyEdit(second.State, next)); result.Status != jobs.Canceled {
		t.Fatal(result)
	}
}

func TestScopedHistoryUsesOnlyAuthorizedSnapshotPaths(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	input, output, denied := filepath.Join(dir, "input.aup3"), filepath.Join(dir, "initial.aup4"), filepath.Join(outside, "outside.aup4")
	files(t, input, denied)
	policy, err := filescope.New([]string{dir}, []string{dir, outside})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	engine := NewEngineWithScope(testWorker(t), policy)
	begin := HistoryRequest{Action: "begin", Input: input, OutputProject: filepath.Join(outside, "new.aup4")}
	if result, _ := engine.History(t.Context(), begin); result.ErrorCode != jobs.InputUnreadable {
		t.Fatal(result)
	}
	begin.OutputProject = output
	first := historyAction(t, engine, begin)
	forged := *first.State
	forged.Snapshots = []HistorySnapshot{{Project: denied, SHA256: first.State.Snapshots[0].SHA256}}
	forged.ObservationID = historyObservation(forged)
	if result, _ := engine.History(t.Context(), HistoryRequest{Action: "status", State: &forged}); result.ErrorCode != jobs.InputUnreadable {
		t.Fatal(result)
	}
	second := historyAction(t, engine, historyEdit(first.State, filepath.Join(dir, "edit.aup4")))
	if !second.CanUndo {
		t.Fatal(second)
	}
}
