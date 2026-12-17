package command

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/projects"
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
		{[]string{"batch"}, "{bad}", 1, "invalid manifest"},
		{[]string{"batch"}, "{\"jobs\":[],\"typo\":0}", 1, "unknown field"},
		{[]string{"batch"}, "{} {}", 1, "one JSON object"},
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
	defer engine.Close()
	app := App{Projects: engine}
	var out, diagnostics bytes.Buffer
	if code := app.Run(t.Context(), []string{"projects", "-"}, bytes.NewReader(manifest), &out, &diagnostics); code != 0 {
		t.Fatalf("projects returned %d: %s", code, diagnostics.String())
	}
	var result projects.BatchResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Jobs) != 2 || result.Failed() {
		t.Fatalf("unexpected project results: %+v", result)
	}
	for i, input := range []string{legacy, modern} {
		if result.Jobs[i].Input != input || result.Jobs[i].SampleRate != 44100 {
			t.Errorf("projects result %d = %+v", i, result.Jobs[i])
		}
	}
	if code := app.Run(t.Context(), []string{"projects", "-"}, strings.NewReader("{} {}"), &out, &diagnostics); code != 1 {
		t.Fatalf("projects accepted multiple JSON objects, exit %d", code)
	}
}
