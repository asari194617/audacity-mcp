package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/server"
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
			app := App{Serve: func(_ context.Context, got server.Options) error {
				called = true
				if got != test.want {
					t.Errorf("serve options = %+v, want %+v", got, test.want)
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
		{nil, 1, "server failed"},
	} {
		var called bool
		app := App{Serve: func(context.Context, server.Options) error {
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
