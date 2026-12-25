package projects

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

const (
	MaxHistorySnapshots        = 64
	MaxHistoryDescriptionBytes = 1024
	maxHistoryPathBytes        = 4096

	staleHistoryCode   jobs.Code = "stale_history"
	changedHistoryCode jobs.Code = "history_snapshot_changed"
	noHistoryCode      jobs.Code = "history_unavailable"
)

// HistorySnapshot identifies an ordinary published AUP4 project by its bytes.
// Both the path and description are untrusted data supplied by the caller.
type HistorySnapshot struct {
	Project     string `json:"project"`
	SHA256      string `json:"sha256"`
	Description string `json:"description"`
}

// HistoryState is an immutable, caller-owned history revision. It contains no
// process-local state so transitions also work across separate CLI invocations.
type HistoryState struct {
	Snapshots     []HistorySnapshot `json:"snapshots"`
	CurrentIndex  int               `json:"current_index"`
	Revision      uint64            `json:"revision"`
	ObservationID string            `json:"observation_id"`
}

type HistoryRequest struct {
	Action                string        `json:"action" jsonschema:"begin, status, apply, undo, or redo."`
	State                 *HistoryState `json:"state,omitempty" jsonschema:"Complete state from the latest history result."`
	ExpectedObservationID string        `json:"expected_observation_id,omitempty" jsonschema:"Required for apply, undo and redo; must match the current state."`
	Input                 string        `json:"input,omitempty" jsonschema:"Existing closed project path for begin, absolute."`
	OutputProject         string        `json:"output_project,omitempty" jsonschema:"New absolute AUP4 path for begin or apply; never overwritten."`
	RecoverAutosave       bool          `json:"recover_autosave,omitempty" jsonschema:"Recover autosave contents when beginning a history."`
	Description           string        `json:"description,omitempty" jsonschema:"Optional description of the initial snapshot or edits."`
	Edits                 []Edit        `json:"edits,omitempty" jsonschema:"Ordered project edits for apply."`
	LabelEdits            []LabelEdit   `json:"label_edits,omitempty" jsonschema:"Ordered label edits for apply, after audio edits."`
	IncludeProjectDetails bool          `json:"include_project_details,omitempty" jsonschema:"Inspect the selected snapshot privately and return its project details."`
	IncludeClipIntervals  bool          `json:"include_clip_intervals,omitempty" jsonschema:"Include clip intervals when requesting project details."`
	IncludeClipDetails    bool          `json:"include_clip_details,omitempty" jsonschema:"Include clip names, indices and underlying bounds when requesting project details."`
	IncludeLabels         bool          `json:"include_labels,omitempty" jsonschema:"Include bounded label tracks when requesting project details."`
}

type HistoryProjectDetails struct {
	SampleRate           float64       `json:"sample_rate"`
	LabelCount           int           `json:"label_count"`
	LabelTracks          *[]LabelTrack `json:"label_tracks,omitempty"`
	LabelTracksTruncated bool          `json:"label_tracks_truncated,omitempty"`
	Tracks               []Track       `json:"tracks"`
}

type HistoryResult struct {
	jobs.Outcome
	State            *HistoryState          `json:"state,omitempty"`
	CanUndo          bool                   `json:"can_undo"`
	CanRedo          bool                   `json:"can_redo"`
	PublishedProject string                 `json:"published_project,omitempty"`
	ProjectDetails   *HistoryProjectDetails `json:"project_details,omitempty"`
}

func (e *Engine) History(ctx context.Context, request HistoryRequest) (HistoryResult, error) {
	ctx, cancel := context.WithTimeout(ctx, e.jobTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return historyFailure(err)
	}
	if err := validateHistoryRequest(request); err != nil {
		return historyFailure(err)
	}
	if request.Action == "begin" {
		return e.saveHistorySnapshot(ctx, request, HistoryState{})
	}
	state := *request.State
	if request.ExpectedObservationID != "" && request.ExpectedObservationID != state.ObservationID {
		return historyFailure(jobs.WithCode(staleHistoryCode, errors.New("history observation changed; use the latest state and observation ID")))
	}
	if request.Action == "apply" {
		// The worker verifies the expected digest of its private copy, so a
		// change between observation and processing cannot enter the history.
		return e.saveHistorySnapshot(ctx, request, state)
	}
	if err := e.verifyHistorySnapshot(ctx, state.Snapshots[state.CurrentIndex]); err != nil {
		return historyFailure(err)
	}
	if request.Action == "status" {
		return e.historySelectionResult(ctx, state, request)
	}
	target := state.CurrentIndex
	if request.Action == "undo" {
		target--
	} else {
		target++
	}
	if target < 0 || target >= len(state.Snapshots) {
		return historyFailure(jobs.WithCode(noHistoryCode, errors.New("no snapshot available for this history action")))
	}
	if err := e.verifyHistorySnapshot(ctx, state.Snapshots[target]); err != nil {
		return historyFailure(err)
	}
	state.CurrentIndex = target
	state.Revision++
	state.ObservationID = historyObservation(state)
	return e.historySelectionResult(ctx, state, request)
}

func (e *Engine) saveHistorySnapshot(ctx context.Context, request HistoryRequest, state HistoryState) (HistoryResult, error) {
	// Also require the destination to be readable in scoped mode; every
	// published snapshot can then serve as a subsequent history input.
	if e.policy != nil {
		parent, _, err := e.policy.OpenInputDirectory(request.OutputProject)
		if err != nil {
			return historyFailure(jobs.WithCode(jobs.InputUnreadable, errors.New("history snapshots must be within both configured read and output roots")))
		}
		parent.Close()
	}
	job := Job{OutputProject: request.OutputProject, historyOutput: true, IncludeClipIntervals: request.IncludeClipIntervals, IncludeClipDetails: request.IncludeClipDetails, IncludeLabels: request.IncludeLabels}
	if request.Action == "begin" {
		job.Input, job.RecoverAutosave = request.Input, request.RecoverAutosave
	} else {
		if state.CurrentIndex+1 >= MaxHistorySnapshots {
			return historyFailure(invalidHistory(fmt.Errorf("history is limited to %d snapshots", MaxHistorySnapshots)))
		}
		for _, snapshot := range state.Snapshots {
			if request.OutputProject == snapshot.Project {
				return historyFailure(jobs.WithCode(jobs.OutputExists, errors.New("history output path already identifies a snapshot")))
			}
		}
		current := state.Snapshots[state.CurrentIndex]
		job.Input, job.historyInputSHA, job.Edits, job.LabelEdits = current.Project, current.SHA256, request.Edits, request.LabelEdits
	}
	batch, err := e.Run(ctx, Batch{Workers: 1, Jobs: []Job{job}})
	if batch.Status != jobs.Succeeded {
		return historyBatchFailure(batch), err
	}
	result := batch.Jobs[0]
	if state.Revision != 0 {
		// Discard the redo entries in the new state, never the files. Clone
		// the slice first so the request's original revision remains usable.
		state.Snapshots = slices.Clone(state.Snapshots[:state.CurrentIndex+1])
	}
	description := request.Description
	if description == "" {
		if request.Action == "begin" {
			description = "Initial snapshot"
		} else {
			description = "Project edit"
		}
	}
	state.Snapshots = append(state.Snapshots, HistorySnapshot{
		Project: request.OutputProject, SHA256: result.historyOutputSHA, Description: description,
	})
	state.CurrentIndex = len(state.Snapshots) - 1
	state.Revision++
	state.ObservationID = historyObservation(state)
	response := historySuccess(state, result.SavedProject)
	if request.IncludeProjectDetails {
		response.ProjectDetails = historyDetails(result)
	}
	return response, nil
}

func (e *Engine) historySelectionResult(ctx context.Context, state HistoryState, request HistoryRequest) (HistoryResult, error) {
	response := historySuccess(state, "")
	if request.IncludeProjectDetails {
		selected := state.Snapshots[state.CurrentIndex]
		job := Job{Input: selected.Project, historyInputSHA: selected.SHA256, IncludeClipIntervals: request.IncludeClipIntervals, IncludeClipDetails: request.IncludeClipDetails, IncludeLabels: request.IncludeLabels}
		batch, err := e.Run(ctx, Batch{Workers: 1, Jobs: []Job{job}})
		if batch.Status != jobs.Succeeded {
			return historyBatchFailure(batch), err
		}
		response.ProjectDetails = historyDetails(batch.Jobs[0])
	}
	return response, nil
}

func historyDetails(job JobResult) *HistoryProjectDetails {
	return &HistoryProjectDetails{SampleRate: job.SampleRate, LabelCount: job.LabelCount, Tracks: job.Tracks, LabelTracks: job.LabelTracks, LabelTracksTruncated: job.LabelTracksTruncated}
}

func historyBatchFailure(batch BatchResult) HistoryResult {
	if len(batch.Jobs) == 1 {
		result := batch.Jobs[0]
		return HistoryResult{Outcome: result.Outcome, PublishedProject: result.SavedProject}
	}
	return HistoryResult{Outcome: batch.Outcome}
}

func validateHistoryRequest(request HistoryRequest) error {
	if request.IncludeClipIntervals && !request.IncludeProjectDetails {
		return invalidHistory(errors.New("include_clip_intervals requires include_project_details"))
	}
	if request.IncludeClipDetails && !request.IncludeProjectDetails {
		return invalidHistory(errors.New("include_clip_details requires include_project_details"))
	}
	if request.IncludeLabels && !request.IncludeProjectDetails {
		return invalidHistory(errors.New("include_labels requires include_project_details"))
	}
	if request.Action == "begin" || request.Action == "apply" {
		if !validHistoryPath(request.OutputProject) || !strings.EqualFold(filepath.Ext(request.OutputProject), ".aup4") {
			return invalidHistory(errors.New("begin and apply require a new absolute .aup4 output_project path"))
		}
		if !validHistoryDescription(request.Description) {
			return invalidHistory(fmt.Errorf("history description may contain up to %d bytes and no NUL characters", MaxHistoryDescriptionBytes))
		}
	} else if request.OutputProject != "" || request.Description != "" {
		return invalidHistory(errors.New("output_project and description are only valid for begin and apply"))
	}
	if request.Action == "begin" {
		if !validHistoryPath(request.Input) || request.State != nil || request.ExpectedObservationID != "" || len(request.Edits) != 0 || len(request.LabelEdits) != 0 {
			return invalidHistory(errors.New("begin requires an absolute input project and no prior state, observation or edits"))
		}
		return nil
	}
	if request.Input != "" || request.RecoverAutosave {
		return invalidHistory(errors.New("input and recover_autosave are only valid for begin"))
	}
	switch request.Action {
	case "status", "undo", "redo":
		if len(request.Edits) != 0 || len(request.LabelEdits) != 0 {
			return invalidHistory(errors.New("only apply accepts edits"))
		}
	case "apply":
		if len(request.Edits)+len(request.LabelEdits) == 0 || len(request.Edits) > MaxEdits || len(request.LabelEdits) > MaxLabelEdits {
			return invalidHistory(fmt.Errorf("apply requires edits, with up to %d audio edits and %d label edits", MaxEdits, MaxLabelEdits))
		}
	default:
		return invalidHistory(errors.New("unknown history action; use begin, status, apply, undo or redo"))
	}
	if err := validateHistoryState(request.State); err != nil {
		return err
	}
	if request.Action != "status" && request.ExpectedObservationID == "" {
		return invalidHistory(errors.New("expected_observation_id is required for apply, undo and redo"))
	}
	return nil
}

func validateHistoryState(state *HistoryState) error {
	if state == nil || len(state.Snapshots) < 1 || len(state.Snapshots) > MaxHistorySnapshots ||
		state.CurrentIndex < 0 || state.CurrentIndex >= len(state.Snapshots) || state.Revision == 0 || state.Revision >= math.MaxUint64-1 {
		return invalidHistory(errors.New("invalid history state"))
	}
	seen := make(map[string]bool, len(state.Snapshots))
	for _, snapshot := range state.Snapshots {
		if !validHistoryPath(snapshot.Project) || !strings.EqualFold(filepath.Ext(snapshot.Project), ".aup4") || seen[snapshot.Project] ||
			!validHistoryDigest(snapshot.SHA256) || !validHistoryDescription(snapshot.Description) {
			return invalidHistory(errors.New("invalid history snapshot"))
		}
		seen[snapshot.Project] = true
	}
	if state.ObservationID != historyObservation(*state) {
		return historyFailureCode(staleHistoryCode, "history state does not match its observation ID")
	}
	return nil
}

func validHistoryPath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && len(path) <= maxHistoryPathBytes && !strings.ContainsRune(path, '\x00')
}

func validHistoryDescription(description string) bool {
	return len(description) <= MaxHistoryDescriptionBytes && !strings.ContainsRune(description, '\x00')
}

func validHistoryDigest(digest string) bool {
	_, err := hex.DecodeString(digest)
	return err == nil && len(digest) == sha256.Size*2 && strings.ToLower(digest) == digest
}

func historyObservation(state HistoryState) string {
	state.ObservationID = ""
	// HistoryState contains only JSON-encodable strings, integers and slices.
	encoded, _ := json.Marshal(state)
	return fmt.Sprintf("%x", sha256.Sum256(encoded))
}

func historySuccess(state HistoryState, published string) HistoryResult {
	return HistoryResult{
		Outcome: jobs.NewOutcome(nil), State: &state,
		CanUndo: state.CurrentIndex > 0, CanRedo: state.CurrentIndex+1 < len(state.Snapshots), PublishedProject: published,
	}
}

func historyFailure(err error) (HistoryResult, error) {
	return HistoryResult{Outcome: jobs.NewOutcome(err)}, err
}

func invalidHistory(err error) error { return jobs.WithCode(jobs.InvalidBatch, err) }

func historyFailureCode(code jobs.Code, message string) error {
	return jobs.WithCode(code, errors.New(message))
}

func historyChangedError() error {
	return historyFailureCode(changedHistoryCode, "history snapshot contents changed; use an unchanged closed copy or begin a new history")
}

func copyLocalHistoryProject(ctx context.Context, path, destination string) error {
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return diagnostic.FileError("open history project directory", err)
	}
	defer parent.Close()
	return copyClosedProject(ctx, parent, filepath.Base(path), destination)
}

func (e *Engine) verifyHistorySnapshot(ctx context.Context, snapshot HistorySnapshot) error {
	var parent *os.Root
	var name string
	var err error
	if e.policy == nil {
		parent, err = os.OpenRoot(filepath.Dir(snapshot.Project))
		name = filepath.Base(snapshot.Project)
		if err != nil {
			return jobs.InputError(diagnostic.FileError("open history snapshot directory", err))
		}
	} else {
		parent, name, err = e.policy.OpenInputDirectory(snapshot.Project)
		if err != nil {
			return jobs.InputError(err)
		}
	}
	defer parent.Close()
	var digest string
	err = readClosedProject(parent, name, func(source *os.File) error {
		var err error
		digest, err = historyDigest(ctx, source)
		return err
	})
	if err != nil {
		return jobs.InputError(err)
	}
	if digest != snapshot.SHA256 {
		return historyChangedError()
	}
	return nil
}

func historyFileDigest(ctx context.Context, path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", diagnostic.FileError("inspect project snapshot for fingerprinting", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return "", errors.New("project snapshot must be a nonempty regular file")
	}
	file, opened, err := filescope.OpenRegular(nil, path)
	if err != nil {
		return "", diagnostic.FileError("open project snapshot for fingerprinting", err)
	}
	defer file.Close()
	if !os.SameFile(info, opened) {
		return "", errors.New("project snapshot changed before fingerprinting")
	}
	return historyDigest(ctx, file)
}

func historyDigest(ctx context.Context, file *os.File) (string, error) {
	hash := sha256.New()
	if _, err := io.Copy(hash, contextReader{ctx, file}); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", diagnostic.FileError("fingerprint project snapshot", err)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
