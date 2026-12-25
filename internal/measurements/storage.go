package measurements

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/filescope"
)

const planName = "manifest.json"

// Ledger borrows the server's filesystem policy. A nil policy permits local paths.
type Ledger struct {
	Policy *filescope.Policy
}

type attemptRecord struct {
	RequestDigest string `json:"request_digest"`
	Attempt
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func attemptPrefix(point string) string {
	return "attempt-" + digest([]byte(point)) + "-"
}

func attemptName(point, attempt string) string {
	return attemptPrefix(point) + digest([]byte(attempt)) + ".json"
}

func readJSON[T any](reader io.Reader, limit int) (T, error) {
	var result T
	data, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err != nil {
		return result, diagnostic.FileError("read measurement JSON", err)
	}
	if len(data) > limit {
		return result, fmt.Errorf("measurement JSON exceeds %d bytes", limit)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		return result, fmt.Errorf("invalid measurement JSON: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return result, errors.New("measurement JSON must contain one value")
	}
	return result, nil
}

func readStoredJSON[T any](root *os.Root, name string, limit int) (T, error) {
	file, _, err := filescope.OpenRegular(root, name)
	if err != nil {
		var zero T
		return zero, diagnostic.FileError("open measurement ledger entry", err)
	}
	defer file.Close()
	return readJSON[T](file, limit)
}

func encodeJSON(value any, limit int) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("invalid measurement data: %w", err)
	}
	if len(data) >= limit {
		return nil, fmt.Errorf("measurement JSON exceeds %d bytes", limit)
	}
	return append(data, '\n'), nil
}

// publishEntry commits an entry with a no-clobber link. The boolean reports
// visibility even when syncing the parent after the link returns an error.
func publishEntry(ctx context.Context, root *os.Root, name string, data []byte) (bool, error) {
	staged := ".entry-" + rand.Text()
	file, err := root.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return false, diagnostic.FileError("stage measurement ledger entry", err)
	}
	defer root.Remove(staged)
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return false, diagnostic.FileError("sync measurement ledger entry", err)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := root.Link(staged, name); err != nil {
		return false, diagnostic.FileError("publish measurement ledger entry", err)
	}
	return true, syncDirectory(root)
}

func syncDirectory(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return diagnostic.FileError("open measurement ledger directory", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return diagnostic.FileError("sync measurement ledger directory", err)
	}
	return nil
}

type cancelableReader struct {
	ctx    context.Context
	reader io.Reader
}

func (reader cancelableReader) Read(buf []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.reader.Read(buf)
}

// copyWAV syncs the snapshot before an attempt can reference it. The caller
// removes the snapshot if the attempt fails before publication.
func (ledger Ledger) copyWAV(ctx context.Context, root *os.Root, source string) (string, error) {
	input, info, err := ledger.Policy.OpenInput(source)
	if err != nil {
		return "", err
	}
	defer input.Close()
	if err := audio.ValidateWAV(ctx, input, info.Size()); err != nil {
		return "", err
	}
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		return "", diagnostic.FileError("rewind measurement WAV", err)
	}
	name := "wav-" + rand.Text() + ".wav"
	output, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", diagnostic.FileError("create measurement WAV snapshot", err)
	}
	keep := false
	defer func() {
		output.Close()
		if !keep {
			root.Remove(name)
		}
	}()
	size, err := io.Copy(output, io.LimitReader(cancelableReader{ctx, input}, info.Size()))
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", diagnostic.FileError("copy measurement WAV", err)
	}
	current, err := input.Stat()
	if err != nil {
		return "", diagnostic.FileError("check measurement WAV after copying", err)
	}
	if size != info.Size() || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return "", errors.New("measurement WAV changed while copying")
	}
	if _, err := output.Seek(0, io.SeekStart); err != nil {
		return "", diagnostic.FileError("rewind measurement WAV snapshot", err)
	}
	if err := audio.ValidateWAV(ctx, output, size); err != nil {
		return "", err
	}
	if err := errors.Join(output.Sync(), output.Close()); err != nil {
		return "", diagnostic.FileError("sync measurement WAV snapshot", err)
	}
	if err := syncDirectory(root); err != nil {
		return "", err
	}
	keep = true
	return name, nil
}

func (ledger Ledger) openForUpdate(directory string) (*os.Root, *os.Root, error) {
	read, err := ledger.Policy.OpenDirectory(directory, false)
	if err != nil {
		return nil, nil, err
	}
	write, err := ledger.Policy.OpenDirectory(directory, true)
	if err == nil {
		err = sameDirectory(read, write)
		if err == nil {
			return read, write, nil
		}
		write.Close()
	}
	read.Close()
	return nil, nil, err
}

func sameDirectory(left, right *os.Root) error {
	first, err := left.Stat(".")
	if err != nil {
		return diagnostic.FileError("inspect measurement read directory", err)
	}
	second, err := right.Stat(".")
	if err != nil {
		return diagnostic.FileError("inspect measurement output directory", err)
	}
	if !os.SameFile(first, second) {
		return errors.New("measurement ledger read and output paths refer to different directories")
	}
	return nil
}

func (record attemptRecord) validate(name string) error {
	if name != attemptName(record.MeasurementID, record.AttemptID) || len(record.RequestDigest) != sha256.Size*2 {
		return errors.New("invalid measurement attempt entry")
	}
	if record.WAV != "" && (!strings.HasPrefix(record.WAV, "wav-") || !strings.HasSuffix(record.WAV, ".wav") ||
		strings.ContainsAny(record.WAV, `/\`)) {
		return errors.New("invalid measurement WAV snapshot name")
	}
	return validateAttempt(AttemptInput{
		MeasurementID: record.MeasurementID, AttemptID: record.AttemptID, CapturedAt: record.CapturedAt,
		WAVPath: record.WAV, Readings: record.Readings, Analysis: record.Analysis,
	})
}

// ignoredJSON lets the summary scan validate and skip analyzer data without
// materializing a potentially large tree of numbers, maps and arrays.
type ignoredJSON struct{}

func (*ignoredJSON) UnmarshalJSON([]byte) error { return nil }

type analysisHeader struct {
	Status  string      `json:"status"`
	Reasons []string    `json:"reasons,omitempty"`
	Result  ignoredJSON `json:"result,omitempty"`
}

func (header *analysisHeader) analysis() *Analysis {
	if header == nil {
		return nil
	}
	return &Analysis{Status: header.Status, Reasons: header.Reasons}
}

func loadAttempt(root *os.Root, name string, reviewed bool) (attemptRecord, error) {
	record, err := readStoredJSON[attemptRecord](root, name, maxEventBytes)
	if err != nil {
		return attemptRecord{}, err
	}
	if err := record.validate(name); err != nil {
		return attemptRecord{}, err
	}
	if reviewed {
		review, err := readStoredJSON[reviewRecord](root, reviewName(name), maxEventBytes)
		if err != nil {
			return attemptRecord{}, err
		}
		if review.Analysis == nil || record.Analysis != nil {
			return attemptRecord{}, errors.New("invalid measurement review entry")
		}
		if err := validateAnalysis(review.Analysis, ""); err != nil {
			return attemptRecord{}, err
		}
		record.Analysis = review.Analysis
	}
	return record, nil
}

func loadAttemptHeader(root *os.Root, name string, includeReview bool) (Attempt, bool, error) {
	type headerRecord struct {
		RequestDigest string `json:"request_digest"`
		Capture
		Analysis *analysisHeader `json:"analysis,omitempty"`
	}
	header, err := readStoredJSON[headerRecord](root, name, maxEventBytes)
	if err != nil {
		return Attempt{}, false, err
	}
	attempt := Attempt{Capture: header.Capture, Analysis: header.Analysis.analysis()}
	record := attemptRecord{RequestDigest: header.RequestDigest, Attempt: attempt}
	if err := record.validate(name); err != nil {
		return Attempt{}, false, err
	}
	if attempt.Analysis != nil || !includeReview {
		return attempt, false, nil
	}
	type reviewHeader struct {
		RequestDigest string          `json:"request_digest"`
		Analysis      *analysisHeader `json:"analysis"`
	}
	review, err := readStoredJSON[reviewHeader](root, reviewName(name), maxEventBytes)
	if errors.Is(err, os.ErrNotExist) {
		return attempt, false, nil
	}
	if err != nil {
		return Attempt{}, false, err
	}
	attempt.Analysis = review.Analysis.analysis()
	if attempt.Analysis == nil {
		return Attempt{}, false, errors.New("invalid measurement review entry")
	}
	return attempt, true, validateAnalysis(attempt.Analysis, "")
}
