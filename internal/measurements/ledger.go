package measurements

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"unicode"
)

// Init installs the plan from a caller-supplied JSON file in an existing directory.
func (ledger Ledger) Init(ctx context.Context, directory, planPath string) (InitResult, error) {
	if err := ctx.Err(); err != nil {
		return InitResult{}, err
	}
	planFile, _, err := ledger.Policy.OpenInput(planPath)
	if err != nil {
		return InitResult{}, err
	}
	defer planFile.Close()
	plan, err := readJSON[Plan](cancelableReader{ctx, planFile}, maxPlanBytes)
	if err != nil {
		return InitResult{}, err
	}
	if err := validatePlan(plan); err != nil {
		return InitResult{}, err
	}
	data, err := encodeJSON(plan, maxPlanBytes)
	if err != nil {
		return InitResult{}, err
	}
	root, err := ledger.Policy.OpenDirectory(directory, true)
	if err != nil {
		return InitResult{}, err
	}
	defer root.Close()
	if _, err := publishEntry(ctx, root, planName, data); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return InitResult{}, err
		}
		// An identical plan can be replayed when the directory can also be read.
		read, err := ledger.Policy.OpenDirectory(directory, false)
		if err != nil {
			return InitResult{}, err
		}
		defer read.Close()
		if err := sameDirectory(read, root); err != nil {
			return InitResult{}, err
		}
		existing, err := readStoredJSON[Plan](read, planName, maxPlanBytes)
		if err != nil {
			return InitResult{}, errors.New("ledger already has a manifest entry")
		}
		previous, err := encodeJSON(existing, maxPlanBytes)
		if err != nil || !bytes.Equal(previous, data) {
			return InitResult{}, errors.New("ledger already has a different manifest")
		}
		if err := syncDirectory(root); err != nil {
			return InitResult{}, err
		}
	}
	return InitResult{Points: len(plan.Points)}, nil
}

func loadPlan(root *os.Root) (Plan, error) {
	plan, err := readStoredJSON[Plan](root, planName, maxPlanBytes)
	if err != nil {
		return Plan{}, err
	}
	return plan, validatePlan(plan)
}

func validatePlan(plan Plan) error {
	if plan.Version != Version {
		return fmt.Errorf("measurement manifest version must be %d", Version)
	}
	if len(plan.Points) == 0 || len(plan.Points) > MaxPoints {
		return fmt.Errorf("measurement manifest must contain 1 to %d points", MaxPoints)
	}
	seen := make(map[string]bool, len(plan.Points))
	for index, point := range plan.Points {
		if !validID(point.MeasurementID) {
			return fmt.Errorf("point %d requires a valid measurement_id", index+1)
		}
		if seen[point.MeasurementID] {
			return fmt.Errorf("point %d duplicates a measurement_id", index+1)
		}
		if !positiveFinite(point.TargetFrequencyHz) {
			return fmt.Errorf("point %d requires a finite positive target_frequency_hz", index+1)
		}
		if _, err := encodeJSON(point, maxPointBytes); err != nil {
			return fmt.Errorf("point %d exceeds the per-point metadata limit: %w", index+1, err)
		}
		seen[point.MeasurementID] = true
	}
	return nil
}

func validID(id string) bool {
	return len(id) > 0 && len(id) <= 256 && strings.TrimSpace(id) == id && strings.IndexFunc(id, unicode.IsControl) == -1
}

func positiveFinite(number float64) bool {
	return number > 0 && !math.IsInf(number, 0)
}

func validateAttempt(input AttemptInput) error {
	if !validID(input.MeasurementID) || !validID(input.AttemptID) {
		return errors.New("measurement_id and attempt_id must contain 1 to 256 bytes without control characters or surrounding whitespace")
	}
	if input.CapturedAt.IsZero() {
		return errors.New("captured_at is required and must be an RFC 3339 timestamp")
	}
	if input.ReadingsPath != "" && input.Readings != nil {
		return errors.New("supply either readings or readings_path")
	}
	if err := validateReadings(input.Readings); err != nil {
		return err
	}
	if err := validateAnalysis(input.Analysis, input.AnalysisPath); err != nil {
		return err
	}
	if input.WAVPath == "" && (input.Analysis == nil || input.Analysis.Status != "failed") {
		return errors.New("wav_path is required unless the attempt failed")
	}
	return nil
}

func findPoint(plan Plan, id string) (Point, error) {
	for _, point := range plan.Points {
		if point.MeasurementID == id {
			return point, nil
		}
	}
	return Point{}, errors.New("measurement_id is absent from the manifest")
}

// Add snapshots the capture and publishes one immutable attempt. Replay with
// the same attempt ID and request returns the committed attempt.
func (ledger Ledger) Add(ctx context.Context, directory string, input AttemptInput) (Attempt, error) {
	if err := ctx.Err(); err != nil {
		return Attempt{}, err
	}
	if err := validateAttempt(input); err != nil {
		return Attempt{}, err
	}
	input.CapturedAt = input.CapturedAt.UTC()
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
	requestDigest := digest(request)
	previous, err := replayAttempt(read, write, name, requestDigest)
	if !errors.Is(err, os.ErrNotExist) {
		return previous, err
	}
	attempt := Attempt{
		Capture: Capture{
			MeasurementID: input.MeasurementID, AttemptID: input.AttemptID, CapturedAt: input.CapturedAt,
			Readings: input.Readings,
		},
	}
	if input.ReadingsPath != "" {
		attempt.Readings, err = ledger.importReadings(ctx, input.ReadingsPath)
		if err != nil {
			return Attempt{}, err
		}
	}
	attempt.Analysis, err = ledger.importAnalysis(ctx, input.Analysis, input.AnalysisPath)
	if err != nil {
		return Attempt{}, err
	}
	published := false
	if input.WAVPath != "" {
		attempt.WAV, err = ledger.copyWAV(ctx, write, input.WAVPath)
		if err != nil {
			return Attempt{}, err
		}
		defer func() {
			if !published {
				write.Remove(attempt.WAV)
			}
		}()
	}
	data, err := encodeJSON(attemptRecord{RequestDigest: requestDigest, Attempt: attempt}, maxEventBytes)
	if err != nil {
		return Attempt{}, err
	}
	published, err = publishEntry(ctx, write, name, data)
	if errors.Is(err, os.ErrExist) {
		return replayAttempt(read, write, name, requestDigest)
	}
	return attempt, err
}

func replayAttempt(read, write *os.Root, name, requestDigest string) (Attempt, error) {
	record, err := readStoredJSON[attemptRecord](read, name, maxEventBytes)
	if err != nil {
		return Attempt{}, err
	}
	if err := record.validate(name); err != nil {
		return Attempt{}, err
	}
	if record.RequestDigest != requestDigest {
		return Attempt{}, errors.New("attempt_id already exists with different input; use a new attempt_id for a retake")
	}
	return record.Attempt, syncDirectory(write)
}

// ReadInput reads a CLI input document with the same number handling
// and validation used for the ledger's imported JSON files.
func ReadInput[T AttemptInput | ReviewInput](ctx context.Context, input io.Reader) (T, error) {
	return readJSON[T](cancelableReader{ctx, input}, maxEventBytes)
}

// JSON values in metadata, reasons or arbitrary readings are written as single
// CSV fields. Maps are sorted by encoding/json for reproducible exports.
func csvJSON(value any) (string, error) {
	data, err := json.Marshal(value)
	return string(data), err
}
