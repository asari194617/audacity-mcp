package command

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/jobs"
)

func TestHeadlessCLI(t *testing.T) {
	app := App{Audio: audio.NewEngine()}
	for _, test := range []struct {
		args     []string
		manifest string
		code     int
		contains string
	}{
		{nil, "", 2, "Usage"},
		{[]string{"--help"}, "", 0, "batch"},
		{[]string{"effects"}, "", 0, "low_pass"},
		{[]string{"effects", "extra"}, "", 2, "takes no arguments"},
		{[]string{"batch"}, "{bad}", 2, "invalid manifest"},
		{[]string{"batch"}, "{\"jobs\":[],\"typo\":0}", 2, "unknown field"},
		{[]string{"batch"}, "{} {}", 2, "one JSON object"},
		{[]string{"batch"}, "{\"jobs\":[{\"input\":\"missing.wav\",\"output\":\"never-created.wav\"}]}", 1, "missing.wav"},
		{[]string{"batch", "-", "-"}, "", 2, "one manifest"},
		{[]string{"batch", "missing-manifest.json"}, "", 1, "missing-manifest"},
		{[]string{"other"}, "", 2, "unknown command"},
		{[]string{"status", "extra"}, "", 2, "unexpected"},
		{[]string{"status", "--bad"}, "", 2, "not defined"},
		{[]string{"invoke", "--expect-window"}, "", 2, "requires one title"},
	} {
		var out, errOut bytes.Buffer
		code := app.Run(t.Context(), test.args, strings.NewReader(test.manifest), &out, &errOut)
		if code != test.code || !strings.Contains(out.String()+errOut.String(), test.contains) {
			t.Fatal(test.args, code, out.String(), errOut.String())
		}
	}
}

func TestServeAndInvokeArguments(t *testing.T) {
	var called bool
	app := App{Serve: func(_ context.Context, writes bool) error { called = writes; return nil }}
	var out, diagnostics bytes.Buffer
	if code := app.Run(t.Context(), []string{"serve", "--enable-writes"}, nil, &out, &diagnostics); code != 0 || !called {
		t.Fatal(code)
	}
	path, title, err := invokeFlags([]string{"Edit", "--expect-window", "Demo", "--", "Clip", "Split"})
	if err != nil || *title != "Demo" || strings.Join(path, " ") != "Edit Clip Split" {
		t.Fatal(path, title, err)
	}
}

func TestInvokeOptionEqualsSyntax(t *testing.T) {
	path, window, err := invokeFlags([]string{"Edit", "--expect-window=Demo", "Clip", "Split"})
	if err != nil || window == nil || *window != "Demo" || len(path) != 3 {
		t.Fatal(path, window, err)
	}
	if _, _, err := invokeFlags([]string{"--expect-window=One", "--expect-window=Two"}); err == nil {
		t.Fatal("accepted a duplicate window guard")
	}
}

func TestBatchCLIOutcomes(t *testing.T) {
	app := App{Audio: audio.NewEngine()}
	for _, test := range []struct {
		manifest string
		cancel   bool
		exit     int
		status   jobs.Status
		code     jobs.Code
	}{
		{"{bad}", false, 2, jobs.Invalid, jobs.InvalidBatch},
		{`{"jobs":[]}`, false, 2, jobs.Invalid, jobs.InvalidBatch},
		{`{"jobs":[{"input":"missing.wav","output":"out.wav"}]}`, false, 1, jobs.Failed, jobs.InputNotFound},
		{`{"jobs":[{"input":"missing.wav","output":"out.wav"}]}`, true, 1, jobs.Canceled, jobs.RequestCanceled},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		if test.cancel {
			cancel()
		}
		var out, diagnostics bytes.Buffer
		code := app.Run(ctx, []string{"batch"}, strings.NewReader(test.manifest), &out, &diagnostics)
		cancel()
		var result audio.BatchResult
		if err := json.Unmarshal(out.Bytes(), &result); err != nil || code != test.exit || result.Status != test.status || diagnostics.Len() != 0 {
			t.Fatalf("code=%d, JSON=%s, diagnostics=%s, error=%v", code, &out, &diagnostics, err)
		}
		errorCode := result.ErrorCode
		if len(result.Jobs) == 1 {
			errorCode = result.Jobs[0].ErrorCode
		}
		if errorCode != test.code {
			t.Fatalf("got %q, want %q", errorCode, test.code)
		}
	}
}
