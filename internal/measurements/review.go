package measurements

import (
	"context"
	"errors"
	"os"
	"strings"
)

type reviewRecord struct {
	RequestDigest string    `json:"request_digest"`
	Analysis      *Analysis `json:"analysis"`
}

func validateAnalysis(analysis *Analysis, path string) error {
	if analysis == nil {
		if path != "" {
			return errors.New("analysis_path requires analysis.status")
		}
		return nil
	}
	switch analysis.Status {
	case "passed":
	case "flagged", "failed":
		if len(analysis.Reasons) == 0 {
			return errors.New("flagged or failed analysis requires at least one reason")
		}
	default:
		return errors.New("analysis.status must be passed, flagged, or failed")
	}
	for _, reason := range analysis.Reasons {
		if strings.TrimSpace(reason) == "" {
			return errors.New("analysis reasons must be nonempty")
		}
	}
	if path != "" && analysis.Result != nil {
		return errors.New("supply either analysis.result or analysis_path")
	}
	return nil
}

func (ledger Ledger) importAnalysis(ctx context.Context, analysis *Analysis, path string) (*Analysis, error) {
	if path == "" {
		return analysis, nil
	}
	file, _, err := ledger.Policy.OpenInput(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	result, err := readJSON[map[string]any](cancelableReader{ctx, file}, 8<<20)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, errors.New("analysis_path must contain a JSON object")
	}
	withResult := *analysis
	withResult.Result = result
	return &withResult, nil
}

func reviewName(attempt string) string {
	return "review-" + strings.TrimPrefix(attempt, "attempt-")
}

// Review attaches one immutable analysis to an existing unreviewed attempt.
func (ledger Ledger) Review(ctx context.Context, directory string, input ReviewInput) (Attempt, error) {
	if err := ctx.Err(); err != nil {
		return Attempt{}, err
	}
	if !validID(input.MeasurementID) || !validID(input.AttemptID) || input.Analysis == nil {
		return Attempt{}, errors.New("review requires measurement_id, attempt_id, and analysis")
	}
	if err := validateAnalysis(input.Analysis, input.AnalysisPath); err != nil {
		return Attempt{}, err
	}
	request, err := encodeJSON(input, maxEventBytes)
	if err != nil {
		return Attempt{}, err
	}
	read, write, err := ledger.openForUpdate(directory)
	if err != nil {
		return Attempt{}, err
	}
	defer read.Close()
	defer write.Close()
	plan, err := loadPlan(read)
	if err != nil {
		return Attempt{}, err
	}
	if _, err := findPoint(plan, input.MeasurementID); err != nil {
		return Attempt{}, err
	}
	name := attemptName(input.MeasurementID, input.AttemptID)
	record, err := loadAttempt(read, name, false)
	if err != nil {
		return Attempt{}, err
	}
	if record.Analysis != nil {
		return Attempt{}, errors.New("the attempt already has capture-time analysis")
	}
	reviewPath, requestDigest := reviewName(name), digest(request)
	replay := func() (Attempt, error) {
		review, err := readStoredJSON[reviewRecord](read, reviewPath, maxEventBytes)
		if err != nil {
			return Attempt{}, err
		}
		if review.RequestDigest != requestDigest {
			return Attempt{}, errors.New("the attempt already has different analysis")
		}
		record.Analysis = review.Analysis
		return record.Attempt, syncDirectory(write)
	}
	if previous, err := replay(); !errors.Is(err, os.ErrNotExist) {
		return previous, err
	}
	analysis, err := ledger.importAnalysis(ctx, input.Analysis, input.AnalysisPath)
	if err != nil {
		return Attempt{}, err
	}
	record.Analysis = analysis
	if _, err := encodeJSON(record, maxEventBytes); err != nil {
		return Attempt{}, err
	}
	data, err := encodeJSON(reviewRecord{RequestDigest: requestDigest, Analysis: analysis}, maxEventBytes)
	if err != nil {
		return Attempt{}, err
	}
	if _, err := publishEntry(ctx, write, reviewPath, data); errors.Is(err, os.ErrExist) {
		return replay()
	} else if err != nil {
		return Attempt{}, err
	}
	return record.Attempt, nil
}
