package command

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"

	"github.com/asari194617/audacity-tools/internal/headless"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/transport"
)

// Keep one transport alive for the lifetime of a JSON-lines CLI session.
func (app App) runTransport(ctx context.Context, args []string, in io.Reader, out, diagnostics io.Writer) int {
	if len(args) != 0 {
		return inputError(diagnostics, "transport accepts JSON lines on stdin and no arguments")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	controller := transport.New(app.Audio, app.Projects)
	defer controller.Close()
	type input struct {
		line []byte
		err  error
	}
	lines := make(chan input)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(in)
		scanner.Buffer(make([]byte, 4096), headless.RequestBytes)
		for scanner.Scan() {
			select {
			case lines <- input{line: bytes.Clone(scanner.Bytes())}:
			case <-ctx.Done():
				return
			}
		}
		if err := scanner.Err(); err != nil {
			select {
			case lines <- input{err: err}:
			case <-ctx.Done():
			}
		}
	}()
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	for {
		select {
		case <-ctx.Done():
			return 0
		case item, ok := <-lines:
			if !ok {
				return 0
			}
			if item.err != nil {
				return executionError(diagnostics, item.err)
			}
			request, err := readManifest[transport.Request](bytes.NewReader(item.line))
			var result transport.Result
			if err != nil {
				result = transport.Result{Outcome: jobs.NewOutcome(err), State: controller.Status()}
			} else {
				result = controller.Execute(ctx, request)
			}
			if err := encoder.Encode(result); err != nil {
				return executionError(diagnostics, err)
			}
		}
	}
}
