package measurements

import (
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asari194617/audacity-tools/internal/diagnostic"
)

func eachAttempt(ctx context.Context, root *os.Root, prefix string, accept func(string, Attempt, bool) error) error {
	directory, err := root.Open(".")
	if err != nil {
		return diagnostic.FileError("open measurement ledger directory", err)
	}
	defer directory.Close()
	for {
		names, err := directory.Readdirnames(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return diagnostic.FileError("list measurement ledger entries", err)
		}
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".json") {
				continue
			}
			attempt, reviewed, err := loadAttemptHeader(root, name, true)
			if err != nil {
				return err
			}
			if err := accept(name, attempt, reviewed); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return ctx.Err()
		}
	}
}

func attemptOrder(leftTime time.Time, leftID string, rightTime time.Time, rightID string) int {
	if order := leftTime.Compare(rightTime); order != 0 {
		return order
	}
	return cmp.Compare(leftID, rightID)
}

func summarize(point Point, latest Attempt, count int) Summary {
	summary := Summary{Point: point, Status: "missing", AttemptCount: count}
	if count > 0 {
		summary.Status = "unreviewed"
		summary.AttemptID, summary.CapturedAt = latest.AttemptID, &latest.CapturedAt
		summary.WAV, summary.Readings = latest.WAV, latest.Readings
		if latest.Analysis != nil {
			summary.Status, summary.Reasons = latest.Analysis.Status, latest.Analysis.Reasons
		}
	}
	return summary
}

type pointProgress struct {
	point      Point
	latestName string
	attemptID  string
	capturedAt time.Time
	count      int
	passed     bool
	reviewed   bool
}

func (progress pointProgress) summary(ctx context.Context, root *os.Root) (Summary, error) {
	if err := ctx.Err(); err != nil {
		return Summary{}, err
	}
	var latest Attempt
	if progress.count > 0 {
		attempt, _, err := loadAttemptHeader(root, progress.latestName, progress.reviewed)
		if err != nil {
			return Summary{}, err
		}
		latest = attempt
	}
	return summarize(progress.point, latest, progress.count), nil
}

// scanProgress keeps only identifiers and status for the latest attempt at
// each planned point. Callers load readings and reasons as they emit each row.
func scanProgress(ctx context.Context, root *os.Root) ([]pointProgress, error) {
	plan, err := loadPlan(root)
	if err != nil {
		return nil, err
	}
	progress := make([]pointProgress, len(plan.Points))
	indices := make(map[string]int, len(plan.Points))
	for index, point := range plan.Points {
		indices[point.MeasurementID] = index
		progress[index].point = point
	}
	err = eachAttempt(ctx, root, "attempt-", func(name string, attempt Attempt, reviewed bool) error {
		index, ok := indices[attempt.MeasurementID]
		if !ok {
			return errors.New("measurement attempt refers to an unplanned point")
		}
		current := &progress[index]
		if current.count == 0 || attemptOrder(attempt.CapturedAt, attempt.AttemptID, current.capturedAt, current.attemptID) > 0 {
			current.latestName, current.attemptID, current.capturedAt = name, attempt.AttemptID, attempt.CapturedAt
			current.passed, current.reviewed = attempt.Analysis != nil && attempt.Analysis.Status == "passed", reviewed
		}
		current.count++
		return nil
	})
	return progress, err
}

// readPage applies both item and byte limits. It always returns the first
// selected item, so an individual valid attempt can be retrieved on its own.
func readPage[T any](page Page, count int, base any, load func(int) (T, error)) ([]T, *int, error) {
	if page.Offset < 0 || page.Limit < 0 || page.MaxBytes < 0 {
		return nil, nil, errors.New("offset and limits must be nonnegative")
	}
	remaining := page.MaxBytes
	if remaining > 0 {
		envelope, err := json.Marshal(base)
		if err != nil {
			return nil, nil, err
		}
		remaining -= len(envelope) + 64 // Reserve space for continuation.
	}
	items := []T{}
	for index := min(page.Offset, count); index < count; index++ {
		if page.Limit > 0 && len(items) == page.Limit {
			return items, &index, nil
		}
		item, err := load(index)
		if err != nil {
			return nil, nil, err
		}
		if page.MaxBytes > 0 {
			encoded, err := json.Marshal(item)
			if err != nil {
				return nil, nil, err
			}
			remaining -= len(encoded) + 1
			if len(items) > 0 && remaining < 0 {
				return items, &index, nil
			}
		}
		items = append(items, item)
	}
	return items, nil, nil
}

// Pending reports planned points whose latest attempt has not passed.
func (ledger Ledger) Pending(ctx context.Context, directory string, page Page) (PendingResult, error) {
	if err := ctx.Err(); err != nil {
		return PendingResult{}, err
	}
	root, err := ledger.Policy.OpenDirectory(directory, false)
	if err != nil {
		return PendingResult{}, err
	}
	defer root.Close()
	all, err := scanProgress(ctx, root)
	if err != nil {
		return PendingResult{}, err
	}
	pending := make([]pointProgress, 0, len(all))
	for _, point := range all {
		if !point.passed {
			pending = append(pending, point)
		}
	}
	result := PendingResult{TotalPoints: len(all), PendingPoints: len(pending)}
	result.Points, result.NextOffset, err = readPage(page, len(pending), result, func(i int) (Summary, error) {
		return pending[i].summary(ctx, root)
	})
	return result, err
}

// History returns attempts for one point in reverse capture order. The first
// scan collects ordering data and skips analyzer results. Only the returned
// page and its first excluded attempt are decoded in full.
func (ledger Ledger) History(ctx context.Context, directory, measurementID string, page Page) (HistoryResult, error) {
	if err := ctx.Err(); err != nil {
		return HistoryResult{}, err
	}
	root, err := ledger.Policy.OpenDirectory(directory, false)
	if err != nil {
		return HistoryResult{}, err
	}
	defer root.Close()
	plan, err := loadPlan(root)
	if err != nil {
		return HistoryResult{}, err
	}
	point, err := findPoint(plan, measurementID)
	if err != nil {
		return HistoryResult{}, err
	}
	type entry struct {
		name       string
		attemptID  string
		capturedAt time.Time
		reviewed   bool
	}
	var latest Attempt
	var entries []entry
	err = eachAttempt(ctx, root, attemptPrefix(measurementID), func(name string, attempt Attempt, reviewed bool) error {
		if len(entries) == 0 || attemptOrder(attempt.CapturedAt, attempt.AttemptID, latest.CapturedAt, latest.AttemptID) > 0 {
			latest = attempt
		}
		entries = append(entries, entry{name, attempt.AttemptID, attempt.CapturedAt, reviewed})
		return nil
	})
	if err != nil {
		return HistoryResult{}, err
	}
	slices.SortFunc(entries, func(left, right entry) int {
		return attemptOrder(right.capturedAt, right.attemptID, left.capturedAt, left.attemptID)
	})
	result := HistoryResult{Point: point, Summary: summarize(point, latest, len(entries))}
	if page.MaxBytes > 0 {
		// The point and attempt already carry these fields in the MCP response.
		result.Summary.Metadata, result.Summary.Readings, result.Summary.Reasons = nil, nil, nil
	}
	result.Attempts, result.NextOffset, err = readPage(page, len(entries), result, func(i int) (Attempt, error) {
		if err := ctx.Err(); err != nil {
			return Attempt{}, err
		}
		record, err := loadAttempt(root, entries[i].name, entries[i].reviewed)
		return record.Attempt, err
	})
	return result, err
}

// Export publishes a new CSV with the latest attempt and count for every point.
func (ledger Ledger) Export(ctx context.Context, directory, path string) (InitResult, error) {
	output, err := ledger.Policy.OpenOutput(path)
	if err != nil {
		return InitResult{}, err
	}
	defer output.Close()
	if err := output.CheckNew(); err != nil {
		return InitResult{}, err
	}
	root, err := ledger.Policy.OpenDirectory(directory, false)
	if err != nil {
		return InitResult{}, err
	}
	defer root.Close()
	points, err := scanProgress(ctx, root)
	if err != nil {
		return InitResult{}, err
	}
	err = output.Publish(ctx, func(out io.Writer) error {
		return exportCSV(ctx, out, root, points)
	})
	return InitResult{Points: len(points)}, err
}

func exportCSV(ctx context.Context, out io.Writer, root *os.Root, points []pointProgress) error {
	writer := csv.NewWriter(out)
	err := writer.Write([]string{
		"measurement_id", "target_frequency_hz", "actual_frequency", "actual_frequency_unit", "status",
		"attempt_count", "attempt_id", "captured_at", "wav", "metadata", "readings", "analysis_reasons",
	})
	if err != nil {
		return err
	}
	for _, progress := range points {
		point, err := progress.summary(ctx, root)
		if err != nil {
			return err
		}
		metadata, err := csvJSON(point.Metadata)
		if err != nil {
			return err
		}
		readings, err := csvJSON(point.Readings)
		if err != nil {
			return err
		}
		reasons, err := csvJSON(point.Reasons)
		if err != nil {
			return err
		}
		var actual, unit, captured string
		if reading, ok := point.Readings["actual_frequency"]; ok {
			actual, unit = strconv.FormatFloat(*reading.Value, 'g', -1, 64), reading.Unit
		}
		if point.CapturedAt != nil {
			captured = point.CapturedAt.Format(time.RFC3339Nano)
		}
		err = writer.Write([]string{
			point.MeasurementID, strconv.FormatFloat(point.TargetFrequencyHz, 'g', -1, 64), actual, unit,
			point.Status, strconv.Itoa(point.AttemptCount), point.AttemptID, captured, point.WAV, metadata, readings, reasons,
		})
		if err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}
