package command

import (
	"bytes"
	"encoding/json"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/asari194617/audacity-mcp/internal/projects"
)

func TestDescribeBuild(t *testing.T) {
	const revision = "0cf89914dbb3bad547af7ce86b81691fa4d2937e"
	for _, version := range []string{"v1.2.3", "v0.2.1-0.20261218063525-0cf89914dbb3+dirty"} {
		info := &debug.BuildInfo{
			Main: debug.Module{Version: version},
			Settings: []debug.BuildSetting{
				{Key: "vcs", Value: "git"},
				{Key: "vcs.revision", Value: revision},
			},
		}
		if got := describeBuild(info, "", true); got != (buildVersion{version, revision, true}) {
			t.Errorf("checkout: %+v", got)
		}
	}
	archive := &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}
	if got := describeBuild(archive, revision, false); got != (buildVersion{"devel", revision, false}) {
		t.Errorf("archive: %+v", got)
	}
	if got := describeBuild(nil, "", false); got != (buildVersion{"devel", "unknown", false}) {
		t.Errorf("missing build information: %+v", got)
	}
}

func TestVersionRequiresNoEngines(t *testing.T) {
	var out, diagnostics bytes.Buffer
	app := App{}
	code := app.Run(t.Context(), []string{"--version"}, nil, &out, &diagnostics)
	var result buildVersion
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || code != 0 || diagnostics.Len() != 0 ||
		result.Version == "" || result.Revision == "" || result.ProjectRuntimeBundled != projects.RuntimeBundled() {
		t.Fatalf("exit %d, stdout %q, stderr %q, error %v", code, &out, &diagnostics, err)
	}
	out.Reset()
	code = app.Run(t.Context(), []string{"--version", "extra"}, nil, &out, &diagnostics)
	if code != 2 || out.Len() != 0 || !strings.Contains(diagnostics.String(), "takes no arguments") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &diagnostics)
	}
}
