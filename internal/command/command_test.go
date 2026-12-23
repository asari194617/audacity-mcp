package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/desktop"
	"github.com/asari194617/audacity-mcp/internal/filescope"
	"github.com/asari194617/audacity-mcp/internal/jobs"
	"github.com/asari194617/audacity-mcp/internal/projects"
	"github.com/asari194617/audacity-mcp/internal/server"
)

func TestHeadlessCLI(t *testing.T) {
	app := App{Audio: audio.NewEngine(), Projects: projects.NewEngine("missing-worker")}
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
		{[]string{"project-history", "-"}, `{"action":"status"}`, 2, "invalid history state"},
		{[]string{"project-history", "-", "-"}, "", 2, "one manifest"},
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

func TestServeWriteOptions(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		want server.Options
	}{
		{name: "default"},
		{name: "file output", args: []string{"--enable-file-output"}, want: server.Options{FileOutput: true}},
		{name: "desktop writes", args: []string{"--enable-desktop-writes"}, want: server.Options{DesktopWrites: true}},
		{name: "both", args: []string{"--enable-file-output", "--enable-desktop-writes"}, want: server.Options{FileOutput: true, DesktopWrites: true}},
		{name: "compatibility", args: []string{"--enable-writes"}, want: server.Options{FileOutput: true, DesktopWrites: true}},
		{name: "compatibility plus explicit false", args: []string{"--enable-writes", "--enable-desktop-writes=false"}, want: server.Options{FileOutput: true, DesktopWrites: true}},
		{name: "compatibility disabled", args: []string{"--enable-writes=false", "--enable-desktop-writes"}, want: server.Options{DesktopWrites: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var called bool
			app := App{Serve: func(_ context.Context, got server.Options, policy *filescope.Policy) error {
				called = true
				if got.FileOutput != test.want.FileOutput || got.DesktopWrites != test.want.DesktopWrites {
					t.Errorf("serve options = %+v, want %+v", got, test.want)
				}
				if policy != nil {
					t.Errorf("default filesystem scope = %+v, want unrestricted", policy.Describe())
				}
				return nil
			}}
			var out, diagnostics bytes.Buffer
			if code := app.Run(t.Context(), append([]string{"serve"}, test.args...), nil, &out, &diagnostics); code != 0 || !called || out.Len() != 0 {
				t.Fatalf("serve exit = %d, called = %t, stdout = %q, stderr = %q", code, called, &out, &diagnostics)
			}
		})
	}
}

func TestServeDiagnostics(t *testing.T) {
	for _, test := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--help"}, 0, "-enable-file-output"},
		{[]string{"--unknown"}, 2, "flag provided but not defined"},
		{[]string{"extra"}, 2, "unexpected command arguments"},
		{[]string{"--output-root", "relative"}, 2, "must be absolute"},
		{nil, 1, "server failed"},
	} {
		var called bool
		app := App{Serve: func(context.Context, server.Options, *filescope.Policy) error {
			called = true
			return errors.New("server failed")
		}}
		var out, diagnostics bytes.Buffer
		code := app.Run(t.Context(), append([]string{"serve"}, test.args...), nil, &out, &diagnostics)
		if code != test.code || called != (test.code == 1) || out.Len() != 0 || !strings.Contains(diagnostics.String(), test.want) {
			t.Errorf("serve %v: exit = %d, called = %t, stdout = %q, stderr = %q", test.args, code, called, &out, &diagnostics)
		}
	}
}

func TestServeFilesystemScope(t *testing.T) {
	first, second, output := t.TempDir(), t.TempDir(), t.TempDir()
	var scope filescope.Description
	app := App{Serve: func(_ context.Context, options server.Options, policy *filescope.Policy) error {
		if !options.FileOutput || options.DesktopWrites {
			t.Errorf("serve options = %+v, want only file output", options)
		}
		scope = policy.Describe()
		return nil
	}}
	var out, diagnostics bytes.Buffer
	args := []string{"serve", "--enable-file-output", "--read-root", first, "--read-root=" + second, "--output-root", output}
	if code := app.Run(t.Context(), args, nil, &out, &diagnostics); code != 0 || scope.Mode != "restricted" ||
		!slices.Equal(scope.ReadRoots, []string{first, second}) || !slices.Equal(scope.OutputRoots, []string{output}) {
		t.Fatal(code, scope, diagnostics.String())
	}
}

func TestInvokeArguments(t *testing.T) {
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

func TestInvokeRejectionJSON(t *testing.T) {
	controller := desktop.New(nil)
	t.Cleanup(controller.Close)
	app := App{Desktop: controller}
	var out, diagnostics bytes.Buffer
	code := app.Run(t.Context(), []string{"invoke", "Edit"}, nil, &out, &diagnostics)
	var result desktop.ActionResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || code != 1 || result.Outcome != desktop.Rejected ||
		result.Dispatched || !strings.Contains(diagnostics.String(), "specify a command path") {
		t.Fatalf("exit %d, result %s, diagnostics %s, error %v", code, &out, &diagnostics, err)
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

type cancelAtEOF context.CancelFunc

func (cancel cancelAtEOF) Read([]byte) (int, error) {
	cancel()
	return 0, io.EOF
}

func TestCancellationAtManifestEOFSkipsDispatch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const manifest = `{"jobs":[{"input":"in.wav","output":"out.wav"}]}`
	in := io.MultiReader(strings.NewReader(manifest), cancelAtEOF(cancel))
	var out, diagnostics bytes.Buffer
	code := runManifest(ctx, nil, in, &out, &diagnostics, func(context.Context, audio.Batch) (jobs.Outcome, error) {
		t.Error("dispatched a canceled manifest")
		return jobs.Outcome{}, nil
	})
	var result audio.BatchResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || code != 1 || diagnostics.Len() != 0 ||
		result.Status != jobs.Canceled || result.ErrorCode != jobs.RequestCanceled || result.Jobs == nil || len(result.Jobs) != 0 {
		t.Fatalf("exit %d, result %s, diagnostics %s, error %v", code, &out, &diagnostics, err)
	}
}

func TestReadManifestByteLimit(t *testing.T) {
	const maxBytes = 1 << 20
	const manifest = `{"workers":1,"jobs":[{"input":"source.wav","output":"output.wav"}]}`
	for _, tc := range []struct {
		name      string
		size      int
		wantError string
	}{
		{"one byte below the limit", maxBytes - 1, ""},
		{"exactly at the limit", maxBytes, ""},
		{"one byte above the limit", maxBytes + 1, "manifest exceeds 1 MiB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := manifest + strings.Repeat(" ", tc.size-len(manifest))
			batch, err := readManifest[audio.Batch](strings.NewReader(input))
			if tc.wantError != "" {
				if err == nil || err.Error() != tc.wantError {
					t.Fatalf("readManifest error = %v, want %q", err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if batch.Workers != 1 || len(batch.Jobs) != 1 || batch.Jobs[0].Input != "source.wav" || batch.Jobs[0].Output != "output.wav" {
				t.Fatalf("readManifest returned %+v", batch)
			}
		})
	}
}

func TestProjectsCLIUsesTheConfiguredWorker(t *testing.T) {
	dir := t.TempDir()
	worker := filepath.Join(dir, "worker")
	const script = `#!/bin/sh
if [ "$1" = "--protocol-version" ]; then
	printf '1\n'
else
	printf '{"sample_rate":44100,"tracks":[]}\n' > "$2"
fi
`
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(dir, "legacy.aup3")
	modern := filepath.Join(dir, "modern.aup4")
	for _, input := range []string{legacy, modern} {
		if err := os.WriteFile(input, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	manifest, err := json.Marshal(projects.Batch{
		Workers: 2, Jobs: []projects.Job{{Input: legacy}, {Input: modern}},
	})
	if err != nil {
		t.Fatal(err)
	}
	engine := projects.NewEngine(worker)
	app := App{Projects: engine}
	var out, diagnostics bytes.Buffer
	if code := app.Run(t.Context(), []string{"projects", "-"}, bytes.NewReader(manifest), &out, &diagnostics); code != 0 {
		t.Fatalf("projects returned %d: %s", code, diagnostics.String())
	}
	var result projects.BatchResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Jobs) != 2 || result.Status != jobs.Succeeded {
		t.Fatalf("unexpected project results: %+v", result)
	}
	for i, input := range []string{legacy, modern} {
		if result.Jobs[i].Input != input || result.Jobs[i].SampleRate != 44100 {
			t.Errorf("projects result %d = %+v", i, result.Jobs[i])
		}
	}
	if code := app.Run(t.Context(), []string{"projects", "-"}, strings.NewReader("{} {}"), &out, &diagnostics); code != 2 {
		t.Fatalf("projects accepted multiple JSON objects, exit %d", code)
	}
}
