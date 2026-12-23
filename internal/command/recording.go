package command

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/asari194617/audacity-tools/internal/recording"
)

type recordingResponse struct {
	State recording.State `json:"state"`
	Error string          `json:"error,omitempty"`
}

// Run a bounded capture or a sequence of interactive, newline-delimited JSON
// recording requests. EOF and process cancellation release the device.
func (app App) record(ctx context.Context, args []string, in io.Reader, out, diagnostics io.Writer) int {
	if len(args) != 0 {
		return inputError(diagnostics, "record takes newline-delimited JSON on standard input")
	}
	return app.recordWithBackend(ctx, in, out, diagnostics, recording.Native{})
}

func (app App) recordWithBackend(ctx context.Context, in io.Reader, out, diagnostics io.Writer, backend recording.Backend) int {
	manager := recording.New(ctx, app.Audio, backend)
	defer manager.Close()
	encoder := json.NewEncoder(out)
	type entry struct {
		line []byte
		err  error
	}
	entries := make(chan entry)
	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer close(entries)
		scanner := bufio.NewScanner(in)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		for scanner.Scan() {
			select {
			case entries <- entry{line: bytes.Clone(scanner.Bytes())}:
			case <-lifetime.Done():
				return
			}
		}
		if err := scanner.Err(); err != nil {
			select {
			case entries <- entry{err: err}:
			case <-lifetime.Done():
			}
		}
	}()
	exit := 0
	for {
		select {
		case <-ctx.Done():
			return executionError(diagnostics, ctx.Err())
		case next, ok := <-entries:
			if !ok {
				return exit
			}
			if next.err != nil {
				return executionError(diagnostics, next.err)
			}
			response := recordingResponse{State: manager.Status()}
			request, err := decodeRecordingRequest(next.line)
			if err == nil {
				if request.Action == "status" {
					if request.RecordingID != "" || request.Settings != nil || request.RetryOutput != "" {
						err = errors.New("status takes no arguments")
					}
				} else {
					response.State, err = manager.Apply(ctx, request)
				}
			}
			if err != nil {
				response.Error, exit = err.Error(), 1
			}
			if err := encoder.Encode(response); err != nil {
				return executionError(diagnostics, err)
			}
		}
	}
}

func decodeRecordingRequest(raw []byte) (recording.Request, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var request recording.Request
	if err := decoder.Decode(&request); err != nil {
		return request, fmt.Errorf("invalid recording request: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return request, errors.New("recording request must be a single JSON object per line")
	}
	if request.Action == "" {
		return request, errors.New("recording action is required")
	}
	return request, nil
}
