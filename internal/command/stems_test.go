package command

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
)

func TestStemManifestCLI(t *testing.T) {
	app := App{Projects: projects.NewEngine("")}
	for _, tc := range []struct {
		stem   string
		code   int
		reason jobs.Code
	}{
		{`{"output_wav":"demo.wav"}`, 2, jobs.InvalidBatch},
		{`{"track":0,"output_wav":"demo.wav","typo":true}`, 2, jobs.InvalidBatch},
		{`{"track":0,"output_wav":"demo.wav"}`, 1, jobs.WorkerUnavailable},
	} {
		reader := strings.NewReader(`{"input":"mix.aup3","stems":[` + tc.stem + `]}`)
		var out, diagnostics bytes.Buffer
		code := app.Run(t.Context(), []string{"stems", "-"}, reader, &out, &diagnostics)
		var reply projects.StemBatchResult
		if code != tc.code || diagnostics.Len() != 0 || json.Unmarshal(out.Bytes(), &reply) != nil || reply.ErrorCode != tc.reason {
			t.Fatal(code, out.String(), diagnostics.String())
		}
	}
}
