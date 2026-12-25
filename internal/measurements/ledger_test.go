package measurements

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func newLedger(t *testing.T, points []Point) (Ledger, string, string) {
	t.Helper()
	ledger, directory := Ledger{}, t.TempDir()
	planPath := filepath.Join(t.TempDir(), "plan.json")
	plan, err := json.Marshal(Plan{Version: Version, Points: points})
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, planPath, plan)
	initialized, err := ledger.Init(t.Context(), directory, planPath)
	if err != nil || initialized.Points != len(points) {
		t.Fatalf("init = %+v, %v", initialized, err)
	}
	return ledger, directory, planPath
}

func writeFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func waveFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../../testdata/wavs/stereo-pcm16.wav")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestResumeMeasurementLedgerWithRetakes(t *testing.T) {
	points := []Point{
		{MeasurementID: "low/condition A", TargetFrequencyHz: 1000, Metadata: map[string]any{"condition": "A, again", "repeat": 1}},
		{MeasurementID: "high", TargetFrequencyHz: 2000},
		{MeasurementID: "missing", TargetFrequencyHz: 3000},
	}
	ledger, directory, planPath := newLedger(t, points)
	wave := waveFixture(t)
	source := filepath.Join(t.TempDir(), "capture.wav")
	writeFixture(t, source, wave)
	csvPath := filepath.Join(t.TempDir(), "readings.csv")
	writeFixture(t, csvPath, []byte("name,value,unit\nactual_frequency,1.004,kHz\ndrive_voltage,0,V\ncurrent,2.7,mA\n"))
	analysisPath := filepath.Join(t.TempDir(), "frequency.json")
	writeFixture(t, analysisPath, []byte(`{"measurements":[{"frequency_hz":1004,"channel":0,"windows":[{"clipped_samples":2}]}]}`))
	first := AttemptInput{
		MeasurementID: points[0].MeasurementID, AttemptID: "capture-0", WAVPath: source, CapturedAt: time.Unix(1700000000, 5),
		ReadingsPath: csvPath, AnalysisPath: analysisPath, Analysis: &Analysis{Status: "flagged", Reasons: []string{"clipping"}},
	}
	flagged, err := ledger.Add(t.Context(), directory, first)
	if err != nil || flagged.Analysis.Result["measurements"] == nil || *flagged.Readings["drive_voltage"].Value != 0 {
		t.Fatalf("save flagged capture = %+v, %v", flagged, err)
	}
	high := AttemptInput{MeasurementID: "high", AttemptID: "capture-0", WAVPath: source, CapturedAt: first.CapturedAt, Analysis: &Analysis{Status: "passed"}}
	if _, err := ledger.Add(t.Context(), directory, high); err != nil {
		t.Fatal(err)
	}

	// Reopen with a fresh service and replay the committed request even after
	// its input WAV and imported sidecars have been removed or replaced.
	reopened := Ledger{}
	if _, err := reopened.Init(t.Context(), directory, planPath); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{source, csvPath, analysisPath} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	replayed, err := reopened.Add(t.Context(), directory, first)
	if err != nil || replayed.WAV != flagged.WAV {
		t.Fatalf("retry = %+v, %v", replayed, err)
	}
	first.CapturedAt = first.CapturedAt.Add(time.Minute)
	if _, err := reopened.Add(t.Context(), directory, first); err == nil {
		t.Fatal("reused attempt ID with different input")
	}
	pending, err := reopened.Pending(t.Context(), directory, Page{})
	if err != nil || pending.TotalPoints != 3 || pending.PendingPoints != 2 || pending.Points[0].Status != "flagged" || pending.Points[1].Status != "missing" {
		t.Fatalf("pending = %+v, %v", pending, err)
	}

	retake := bytes.Clone(wave)
	retake[len(retake)-5] ^= 255
	writeFixture(t, source, retake)
	readingsPath := filepath.Join(t.TempDir(), "readings.json")
	writeFixture(t, readingsPath, []byte(`{"actual_frequency":{"value":1003,"unit":"Hz"},"current":{"value":3,"unit":"mA"}}`))
	latest, err := reopened.Add(t.Context(), directory, AttemptInput{
		MeasurementID: points[0].MeasurementID, AttemptID: "retake-1", WAVPath: source, CapturedAt: first.CapturedAt,
		ReadingsPath: readingsPath, Analysis: &Analysis{Status: "passed"},
	})
	if err != nil || latest.WAV == flagged.WAV {
		t.Fatalf("retake = %+v, %v", latest, err)
	}
	for name, expected := range map[string][]byte{flagged.WAV: wave, latest.WAV: retake} {
		data, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil || !bytes.Equal(data, expected) {
			t.Fatalf("stored WAV %q changed: %v", name, err)
		}
	}
	history, err := reopened.History(t.Context(), directory, points[0].MeasurementID, Page{})
	if err != nil || len(history.Attempts) != 2 || history.Attempts[0].AttemptID != "retake-1" || history.Attempts[1].Analysis.Status != "flagged" {
		t.Fatalf("history = %+v, %v", history, err)
	}
	if history.Summary.TargetFrequencyHz != 1000 || *history.Summary.Readings["actual_frequency"].Value != 1003 || history.Summary.Readings["actual_frequency"].Unit != "Hz" {
		t.Fatalf("target and actual frequency = %+v", history.Summary)
	}
	pending, err = reopened.Pending(t.Context(), directory, Page{})
	if err != nil || pending.PendingPoints != 1 || pending.Points[0].MeasurementID != "missing" {
		t.Fatalf("pending after retake = %+v, %v", pending, err)
	}
	export := filepath.Join(t.TempDir(), "summary.csv")
	if result, err := reopened.Export(t.Context(), directory, export); err != nil || result.Points != 3 {
		t.Fatalf("export = %+v, %v", result, err)
	}
	if _, err := reopened.Export(t.Context(), directory, export); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing export was not protected: %v", err)
	}
	summary, err := os.ReadFile(export)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(summary)).ReadAll()
	if err != nil || len(rows) != 4 || !slices.Equal(rows[1][:7], []string{points[0].MeasurementID, "1000", "1003", "Hz", "passed", "2", "retake-1"}) {
		t.Fatalf("CSV summary = %v, %v", rows, err)
	}
}

func TestLedgerPublishesAnAttemptOnceAndPreservesInputOnFailure(t *testing.T) {
	ledger, directory, _ := newLedger(t, []Point{{MeasurementID: "point", TargetFrequencyHz: 1000}})
	source := filepath.Join(t.TempDir(), "capture.wav")
	bad := []byte("unusable recording")
	writeFixture(t, source, bad)
	capture := AttemptInput{MeasurementID: "point", AttemptID: "capture", WAVPath: source, CapturedAt: time.Unix(1700000000, 0)}
	if _, err := ledger.Add(t.Context(), directory, capture); err == nil {
		t.Fatal("invalid WAV was accepted")
	}
	if data, err := os.ReadFile(source); err != nil || !bytes.Equal(data, bad) {
		t.Fatalf("source changed after failed attempt: %v, %v", data, err)
	}
	if pending, err := ledger.Pending(t.Context(), directory, Page{}); err != nil || pending.Points[0].Status != "missing" {
		t.Fatalf("pending after failure = %+v, %v", pending, err)
	}
	writeFixture(t, source, waveFixture(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ledger.Add(ctx, directory, capture); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled add = %v", err)
	}
	type outcome struct {
		attempt Attempt
		err     error
	}
	results := make(chan outcome, 8)
	for range cap(results) {
		go func() {
			attempt, err := ledger.Add(t.Context(), directory, capture)
			results <- outcome{attempt, err}
		}()
	}
	var wave string
	for range cap(results) {
		result := <-results
		if result.err != nil || result.attempt.WAV == "" || (wave != "" && result.attempt.WAV != wave) {
			t.Fatalf("concurrent add = %+v", result)
		}
		wave = result.attempt.WAV
	}
	files, err := os.ReadDir(directory)
	if err != nil || len(files) != 3 { // Manifest, attempt, and exactly one WAV.
		t.Fatalf("files after concurrent retries = %v, %v", files, err)
	}
	failure := AttemptInput{
		MeasurementID: "point", AttemptID: "failed-retake", CapturedAt: capture.CapturedAt.Add(time.Second),
		Analysis: &Analysis{Status: "failed", Reasons: []string{"input disconnected"}},
	}
	if _, err := ledger.Add(t.Context(), directory, failure); err != nil {
		t.Fatal(err)
	}
	pending, err := ledger.Pending(t.Context(), directory, Page{})
	if err != nil || pending.Points[0].Status != "failed" || pending.Points[0].AttemptCount != 2 {
		t.Fatalf("pending after failed retake = %+v, %v", pending, err)
	}
}

func TestLedgerThousandsOfPlannedPoints(t *testing.T) {
	points := make([]Point, 4000)
	for i := range points {
		points[i] = Point{MeasurementID: fmt.Sprintf("condition-a-%04d", i), TargetFrequencyHz: 100 + float64(i)}
	}
	ledger, directory, _ := newLedger(t, points)
	page, err := ledger.Pending(t.Context(), directory, Page{Offset: 100, Limit: 25})
	if err != nil || page.TotalPoints != 4000 || page.PendingPoints != 4000 || len(page.Points) != 25 || *page.NextOffset != 125 || page.Points[0].MeasurementID != points[100].MeasurementID {
		t.Fatalf("pending page = %+v, %v", page, err)
	}
}

func TestLedgerReviewAfterRestartPreservesCapture(t *testing.T) {
	ledger, directory, _ := newLedger(t, []Point{{MeasurementID: "p", TargetFrequencyHz: 1100}})
	source := filepath.Join(t.TempDir(), "capture.wav")
	writeFixture(t, source, waveFixture(t))
	capture, err := ledger.Add(t.Context(), directory, AttemptInput{
		MeasurementID: "p", AttemptID: "original", WAVPath: source, CapturedAt: time.Unix(1700000000, 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	reopened := Ledger{}
	analysisPath := filepath.Join(t.TempDir(), "result.json")
	writeFixture(t, analysisPath, []byte(`{"measurements":[{"frequency_hz":1102.25,"quality_reasons":[]}]}`))
	input := ReviewInput{MeasurementID: "p", AttemptID: "original", AnalysisPath: analysisPath, Analysis: &Analysis{Status: "passed"}}
	first, err := reopened.Review(t.Context(), directory, input)
	if err != nil || first.WAV != capture.WAV || first.Analysis.Result["measurements"] == nil {
		t.Fatalf("review = %+v, %v", first, err)
	}
	if err := os.Remove(analysisPath); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Review(t.Context(), directory, input); err != nil {
		t.Fatalf("replaying review after removing its inputs: %v", err)
	}
	input.Analysis = &Analysis{Status: "flagged", Reasons: []string{"clipping"}}
	if _, err := reopened.Review(t.Context(), directory, input); err == nil {
		t.Fatal("conflicting review was accepted")
	}
	history, err := reopened.History(t.Context(), directory, "p", Page{})
	if err != nil || len(history.Attempts) != 1 || history.Attempts[0].WAV != capture.WAV || history.Summary.Status != "passed" {
		t.Fatalf("reviewed history = %+v, %v", history, err)
	}
	pending, err := reopened.Pending(t.Context(), directory, Page{})
	if err != nil || pending.PendingPoints != 0 {
		t.Fatalf("pending after review = %+v, %v", pending, err)
	}
	files, err := os.ReadDir(directory)
	if err != nil || len(files) != 4 { // Manifest, attempt, review, and one WAV.
		t.Fatalf("files after review = %v, %v", files, err)
	}
}

func TestLedgerPageBoundsLargeHistoryAndPending(t *testing.T) {
	ledger, directory, _ := newLedger(t, []Point{{MeasurementID: "p", TargetFrequencyHz: 1100}, {MeasurementID: "q", TargetFrequencyHz: 900}})
	large := strings.Repeat("a", 2250000)
	for i, point := range []string{"p", "p", "q"} {
		_, err := ledger.Add(t.Context(), directory, AttemptInput{
			MeasurementID: point, AttemptID: fmt.Sprintf("a%d", i), CapturedAt: time.Unix(1700000000+int64(i), 0),
			Analysis: &Analysis{Status: "failed", Reasons: []string{large}, Result: map[string]any{"source": "diagnostics"}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	page := Page{Limit: 100, MaxBytes: MaxPageBytes}
	history, err := ledger.History(t.Context(), directory, "p", page)
	if err != nil || history.NextOffset == nil || *history.NextOffset != 1 || len(history.Attempts) != 1 || history.Attempts[0].AttemptID != "a1" {
		t.Fatalf("first bounded history page got %d attempts and next_offset %v: %v", len(history.Attempts), history.NextOffset, err)
	}
	if data, err := json.Marshal(history); err != nil || len(data) > MaxPageBytes {
		t.Fatalf("history page size = %d: %v", len(data), err)
	}
	page.Offset = *history.NextOffset
	history, err = ledger.History(t.Context(), directory, "p", page)
	if err != nil || history.NextOffset != nil || len(history.Attempts) != 1 || history.Attempts[0].AttemptID != "a0" {
		t.Fatalf("second bounded history page got %d attempts and next_offset %v: %v", len(history.Attempts), history.NextOffset, err)
	}
	page.Offset = 0
	pending, err := ledger.Pending(t.Context(), directory, page)
	if err != nil || pending.NextOffset == nil || *pending.NextOffset != 1 || len(pending.Points) != 1 || pending.PendingPoints != 2 {
		t.Fatalf("bounded pending page got %d/%d points and next_offset %v: %v", len(pending.Points), pending.PendingPoints, pending.NextOffset, err)
	}
	if data, err := json.Marshal(pending); err != nil || len(data) > MaxPageBytes {
		t.Fatalf("pending page size = %d: %v", len(data), err)
	}
}
