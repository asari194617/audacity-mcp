package measurements

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func (ledger Ledger) importReadings(ctx context.Context, path string) (map[string]Reading, error) {
	file, _, err := ledger.Policy.OpenInput(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	reader := cancelableReader{ctx, file}
	var readings map[string]Reading
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		readings, err = readJSON[map[string]Reading](reader, maxEventBytes)
	case ".csv":
		readings, err = readReadingsCSV(reader)
	default:
		return nil, errors.New("readings_path must end in .json or .csv")
	}
	if err != nil {
		return nil, err
	}
	if readings == nil {
		return nil, errors.New("instrument readings JSON must contain an object")
	}
	return readings, validateReadings(readings)
}

func validateReadings(readings map[string]Reading) error {
	for name, reading := range readings {
		if !validID(name) || !validID(reading.Unit) || reading.Value == nil || math.IsNaN(*reading.Value) || math.IsInf(*reading.Value, 0) {
			return errors.New("each instrument reading requires a name, finite numeric value, and explicit unit")
		}
		if name == "actual_frequency" && !positiveFinite(*reading.Value) {
			return errors.New("actual_frequency must be positive")
		}
	}
	return nil
}

func readReadingsCSV(reader io.Reader) (map[string]Reading, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxEventBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxEventBytes {
		return nil, fmt.Errorf("instrument readings CSV exceeds %d bytes", maxEventBytes)
	}
	rows := csv.NewReader(bytes.NewReader(data))
	rows.FieldsPerRecord = 3
	header, err := rows.Read()
	if err != nil || !slices.Equal(header, []string{"name", "value", "unit"}) {
		return nil, errors.New("instrument readings CSV requires the header name,value,unit")
	}
	readings := make(map[string]Reading)
	for index := 2; ; index++ {
		row, err := rows.Read()
		if errors.Is(err, io.EOF) {
			return readings, nil
		}
		if err != nil {
			return nil, fmt.Errorf("invalid instrument reading CSV row %d: %w", index, err)
		}
		name := row[0]
		if _, exists := readings[name]; exists {
			return nil, fmt.Errorf("instrument reading CSV row %d duplicates a name", index)
		}
		value, err := strconv.ParseFloat(row[1], 64)
		if err != nil {
			return nil, fmt.Errorf("instrument reading CSV row %d requires a numeric value", index)
		}
		readings[name] = Reading{Value: &value, Unit: row[2]}
	}
}
