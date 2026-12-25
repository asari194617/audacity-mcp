package projects

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/asari194617/audacity-tools/internal/batchrun"
	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

const (
	MaxLabelEdits             = 128
	MaxLabelTextBytes         = 8192
	MaxLabelImportBytes       = 128 << 10
	MaxLabelImportRecords     = 1024
	MaxLabelInspectionTracks  = 128
	MaxLabelInspectionRecords = 256
	MaxLabelInspectionBytes   = 16 << 10
	labelPaginationFeature    = "label_pagination"
)

type LabelInspection struct {
	LabelTrack  *int `json:"label_track,omitempty" jsonschema:"Zero-based label-track index to inspect. Requires include_labels."`
	LabelOffset *int `json:"label_offset,omitempty" jsonschema:"First zero-based label index to return, default 0. Requires label_track."`
	LabelLimit  *int `json:"label_limit,omitempty" jsonschema:"Maximum labels to return, 1 to 256, default 256. Requires label_track."`
}

// LabelEdit operates on the separate label-track index space. Indices are
// resolved again after each edit, including after sorting labels by start time.
type LabelEdit struct {
	Operation    string   `json:"operation" jsonschema:"create_track, rename_track, delete_track, add_label, update_label, delete_label, or import_labels."`
	Track        *int     `json:"track,omitempty" jsonschema:"Current zero-based label-track index. Omit for create_track."`
	LabelIndex   *int     `json:"label_index,omitempty" jsonschema:"Current zero-based label index within the selected label track."`
	Name         *string  `json:"name,omitempty"`
	StartSeconds *float64 `json:"start_seconds,omitempty"`
	EndSeconds   *float64 `json:"end_seconds,omitempty"`
	Text         *string  `json:"text,omitempty"`
	Input        string   `json:"input,omitempty" jsonschema:"UTF-8 Audacity label text file, used only by import_labels."`
}

type LabelRecord struct {
	Index        *int     `json:"index,omitempty" jsonschema:"Current zero-based label index in the specified track. Present in inspection results."`
	StartSeconds float64  `json:"start_seconds"`
	EndSeconds   float64  `json:"end_seconds"`
	Text         string   `json:"text" jsonschema:"Untrusted text from the project or an imported label file."`
	TextOmitted  bool     `json:"text_omitted,omitempty" jsonschema:"The text exceeds the byte budget of an otherwise empty page."`
	LowHz        *float64 `json:"low_hz,omitempty"`
	HighHz       *float64 `json:"high_hz,omitempty"`
}

type LabelTrack struct {
	Index           int           `json:"index"`
	Name            string        `json:"name" jsonschema:"Untrusted label track name."`
	NameOmitted     bool          `json:"name_omitted,omitempty" jsonschema:"The track name exceeds the byte budget of an otherwise empty page."`
	LabelCount      int           `json:"label_count"`
	Labels          []LabelRecord `json:"labels"`
	LabelsTruncated bool          `json:"labels_truncated,omitempty"`
	NextLabelOffset *int          `json:"next_label_offset,omitempty" jsonschema:"First label index not returned. Pass as label_offset with the same label_track."`
}

type workerLabelEdit struct {
	LabelEdit
	Records []LabelRecord `json:"records,omitempty"`
}

func validLabelIndex(index *int) bool {
	return index != nil && *index >= 0 && *index <= math.MaxInt32
}

func validLabelText(s string) bool {
	return len(s) <= MaxLabelTextBytes && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\t\r\n")
}

func validLabelRecord(start, end float64, value string) bool {
	return start >= 0 && end >= start && !math.IsInf(end, 0) && validLabelText(value)
}

func labelEditValid(edit LabelEdit) bool {
	trackOK := validLabelIndex(edit.Track)
	nameOK := edit.Name != nil && strings.TrimSpace(*edit.Name) != "" && len(*edit.Name) <= MaxTrackNameBytes && utf8.ValidString(*edit.Name) && !strings.ContainsRune(*edit.Name, '\x00')
	noRecord := edit.StartSeconds == nil && edit.EndSeconds == nil && edit.Text == nil
	recordOK := edit.StartSeconds != nil && edit.EndSeconds != nil && edit.Text != nil && validLabelRecord(*edit.StartSeconds, *edit.EndSeconds, *edit.Text)
	switch edit.Operation {
	case "create_track":
		return edit.Track == nil && edit.LabelIndex == nil && nameOK && noRecord && edit.Input == ""
	case "rename_track":
		return trackOK && edit.LabelIndex == nil && nameOK && noRecord && edit.Input == ""
	case "delete_track":
		return trackOK && edit.LabelIndex == nil && edit.Name == nil && noRecord && edit.Input == ""
	case "add_label":
		return trackOK && edit.LabelIndex == nil && edit.Name == nil && recordOK && edit.Input == ""
	case "update_label":
		return trackOK && validLabelIndex(edit.LabelIndex) && edit.Name == nil && recordOK && edit.Input == ""
	case "delete_label":
		return trackOK && validLabelIndex(edit.LabelIndex) && edit.Name == nil && noRecord && edit.Input == ""
	case "import_labels":
		return trackOK && edit.LabelIndex == nil && edit.Name == nil && noRecord && edit.Input != "" && strings.EqualFold(filepath.Ext(edit.Input), ".txt")
	default:
		return false
	}
}

func validateLabelJob(job Job) error {
	if job.LabelTrack != nil && (!job.IncludeLabels || !validLabelIndex(job.LabelTrack)) {
		return errors.New("label_track requires include_labels and a nonnegative label-track index")
	}
	if job.LabelOffset != nil && (job.LabelTrack == nil || !validLabelIndex(job.LabelOffset)) {
		return errors.New("label_offset requires label_track and a nonnegative label index")
	}
	if job.LabelLimit != nil && (job.LabelTrack == nil || *job.LabelLimit < 1 || *job.LabelLimit > MaxLabelInspectionRecords) {
		return fmt.Errorf("label_limit requires label_track and a limit from 1 to %d", MaxLabelInspectionRecords)
	}
	if job.OutputLabels != "" && !strings.EqualFold(filepath.Ext(job.OutputLabels), ".txt") {
		return errors.New("label output must have a .txt extension")
	}
	if job.ExportLabelTrack != nil && (job.OutputLabels == "" || !validLabelIndex(job.ExportLabelTrack)) {
		return errors.New("export_label_track requires a nonnegative label-track index and output_labels")
	}
	if len(job.LabelEdits) > MaxLabelEdits || (len(job.LabelEdits) > 0 && job.OutputProject == "" && job.OutputLabels == "") {
		return fmt.Errorf("up to %d label edits are supported, and label edits require output_project or output_labels", MaxLabelEdits)
	}
	for i, edit := range job.LabelEdits {
		if !labelEditValid(edit) {
			return fmt.Errorf("invalid fields or time range for label edit %d (%s)", i, edit.Operation)
		}
	}
	return nil
}

func (job Job) labelInputs() []string {
	var paths []string
	for _, edit := range job.LabelEdits {
		if edit.Operation == "import_labels" {
			paths = append(paths, edit.Input)
		}
	}
	return paths
}

// Read UTF-8 start<TAB>end<TAB>text records in Audacity's plain-text label
// format, including point shorthand and spectral continuation rows.
// A BOM and Windows line endings are accepted.
func readLabelRecords(ctx context.Context, reader io.Reader) ([]LabelRecord, error) {
	data, err := io.ReadAll(io.LimitReader(contextReader{ctx: ctx, in: reader}, MaxLabelImportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxLabelImportBytes || !utf8.Valid(data) {
		return nil, errors.New("label input exceeds 128 KiB or is not UTF-8")
	}
	scanner := bufio.NewScanner(strings.NewReader(strings.TrimPrefix(string(data), "\ufeff")))
	var records []LabelRecord
	for line := 1; scanner.Scan(); line++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := scanner.Text()
		if row == "" {
			continue
		}
		fields := strings.SplitN(row, "\t", 3)
		if fields[0] == "\\" {
			if len(fields) != 3 || len(records) == 0 || records[len(records)-1].LowHz != nil {
				return nil, fmt.Errorf("invalid spectral label continuation on line %d", line)
			}
			low, lowErr := parseLabelNumber(fields[1])
			high, highErr := parseLabelNumber(fields[2])
			if lowErr != nil || highErr != nil || !validSpectralBounds(low, high) {
				return nil, fmt.Errorf("invalid spectral frequency bounds on line %d", line)
			}
			record := &records[len(records)-1]
			record.LowHz, record.HighHz = &low, &high
			continue
		}
		if len(fields) < 2 {
			return nil, fmt.Errorf("invalid label input line %d: expected tab-separated fields", line)
		}
		start, startErr := parseLabelNumber(fields[0])
		end, labelText := start, fields[1]
		if len(fields) == 3 {
			var endErr error
			end, endErr = parseLabelNumber(fields[1])
			if endErr != nil {
				return nil, fmt.Errorf("invalid label end time on line %d", line)
			}
			labelText = fields[2]
		} else if parsedEnd, err := parseLabelNumber(fields[1]); err == nil {
			end, labelText = parsedEnd, ""
		}
		if startErr != nil || !validLabelRecord(start, end, labelText) {
			return nil, fmt.Errorf("invalid label input line %d: expected finite nonnegative start <= end and valid label text", line)
		}
		if len(records) == MaxLabelImportRecords {
			return nil, fmt.Errorf("a label import supports up to %d labels", MaxLabelImportRecords)
		}
		records = append(records, LabelRecord{StartSeconds: start, EndSeconds: end, Text: labelText})
	}
	if err := scanner.Err(); err != nil {
		return nil, errors.New("label input line is too long or unreadable")
	}
	return records, nil
}

func parseLabelNumber(value string) (float64, error) {
	// Audacity accepts both decimal points and decimal commas regardless of locale.
	return strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(value), ",", "."), 64)
}

func validSpectralBounds(low, high float64) bool {
	return (low == -1 || low >= 0) && (high == -1 || high >= 0) && !math.IsInf(low, 0) && !math.IsInf(high, 0) && (low == -1 || high == -1 || low <= high)
}

func (e *Engine) prepareLabelEdits(ctx context.Context, edits []LabelEdit) ([]workerLabelEdit, error) {
	var result []workerLabelEdit
	totalBytes, totalRecords := 0, 0
	for _, edit := range edits {
		prepared := workerLabelEdit{LabelEdit: edit}
		if edit.Operation == "import_labels" {
			file, _, err := e.policy.OpenInput(edit.Input)
			if err != nil {
				return nil, jobs.InputError(err)
			}
			records, err := readLabelRecords(ctx, file)
			file.Close()
			if err != nil {
				return nil, jobs.WithCode(jobs.InvalidJob, err)
			}
			prepared.Input = ""
			prepared.Records = records
			for _, record := range records {
				totalBytes += len(record.Text)
			}
			totalRecords += len(records)
			if totalBytes > MaxLabelImportBytes || totalRecords > MaxLabelImportRecords {
				return nil, jobs.WithCode(jobs.InvalidJob, errors.New("combined label imports exceed the job record or text limit"))
			}
		}
		result = append(result, prepared)
	}
	return result, nil
}

// An empty label track exports a valid zero-byte text file.
func publishLabelOutput(ctx context.Context, staged, destination string, output *filescope.Output) error {
	info, err := os.Lstat(staged)
	if err != nil {
		return diagnostic.FileError("check staged label output", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("Audacity did not finish writing the label output")
	}
	if output != nil {
		file, err := os.Open(staged)
		if err != nil {
			return diagnostic.FileError("open staged label output", err)
		}
		defer file.Close()
		return output.Publish(ctx, func(dst io.Writer) error { return copyWithContext(ctx, dst, file) })
	}
	return batchrun.PublishNewFile(ctx, staged, destination)
}

// Recognize only label errors that correspond to an operation in this request.
// The worker's diagnostics and path information remain private.
func decodeLabelError(data []byte, request workerRequest) (*int, error) {
	var response struct {
		Error struct {
			Reason         jobs.Code `json:"reason"`
			LabelEditIndex *int      `json:"label_edit_index"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &response) != nil {
		return nil, nil
	}
	index := response.Error.LabelEditIndex
	if index != nil {
		if *index < 0 || *index >= len(request.LabelEdits) {
			return nil, nil
		}
		edit := request.LabelEdits[*index]
		switch response.Error.Reason {
		case jobs.LabelTrackNotFound:
			if edit.Track != nil {
				return index, jobs.WithCode(jobs.LabelTrackNotFound, errors.New("the selected label track does not exist in this project"))
			}
		case jobs.LabelNotFound:
			if edit.LabelIndex != nil {
				return index, jobs.WithCode(jobs.LabelNotFound, errors.New("the selected label does not exist in this label track"))
			}
		}
	} else {
		switch response.Error.Reason {
		case jobs.LabelTrackNotFound:
			if request.LabelTrack != nil {
				return nil, jobs.WithCode(jobs.LabelTrackNotFound, errors.New("the selected label track does not exist in this project"))
			}
			if request.ExportLabelTrack != nil {
				return nil, jobs.WithCode(jobs.LabelTrackNotFound, errors.New("the label track selected for export does not exist"))
			}
		case jobs.LabelTextNotExportable:
			if request.ExportLabelTrack != nil {
				return nil, jobs.WithCode(jobs.LabelTextNotExportable, errors.New("a label contains a tab, line break or NUL character and cannot be exported to label text"))
			}
		}
	}
	return nil, nil
}
