package command

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
)

func TestAnalyzeCLIRejectsInvalidInputs(t *testing.T) {
	app := App{Audio: audio.NewEngine()}
	for _, tc := range []struct {
		args []string
		exit int
	}{
		{[]string{"analyze"}, 2},
		{[]string{"analyze", ""}, 2},
		{[]string{"analyze", "a.wav", "b.wav"}, 2},
		{[]string{"analyze", filepath.Join(t.TempDir(), "missing.wav")}, 1},
	} {
		var out, diagnostics bytes.Buffer
		if code := app.Run(t.Context(), tc.args, nil, &out, &diagnostics); code != tc.exit ||
			out.Len() != 0 || diagnostics.Len() == 0 {
			t.Fatalf("analyze %v: exit %d, stdout %q, stderr %q", tc.args, code, &out, &diagnostics)
		}
	}
}
