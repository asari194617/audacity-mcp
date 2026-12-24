package command

import (
	"fmt"
	"io"
	"runtime/debug"

	"github.com/asari194617/audacity-tools/internal/projects"
)

// The macOS build scripts set this for a corresponding source archive,
// which has SOURCE_REVISION in place of a Git checkout.
var archiveRevision string

type buildVersion struct {
	Version               string `json:"version"`
	Revision              string `json:"revision"`
	ProjectRuntimeBundled bool   `json:"project_runtime_bundled"`
}

func version() buildVersion {
	info, _ := debug.ReadBuildInfo()
	return describeBuild(info, archiveRevision, projects.RuntimeBundled())
}

func describeBuild(info *debug.BuildInfo, revision string, bundled bool) buildVersion {
	result := buildVersion{Version: "devel", Revision: revision, ProjectRuntimeBundled: bundled}
	if info != nil {
		if info.Main.Version != "" && info.Main.Version != "(devel)" {
			result.Version = info.Main.Version
		}
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				result.Revision = setting.Value
			}
		}
	}
	if result.Revision == "" {
		result.Revision = "unknown"
	}
	return result
}

func writeVersion(name string, args []string, out, diagnostics io.Writer) int {
	build := version()
	switch {
	case len(args) == 0:
		if _, err := fmt.Fprintf(out, "%s version %s\n", name, build.Version); err != nil {
			fmt.Fprintln(diagnostics, name+":", err)
			return 1
		}
		return 0
	case len(args) == 1 && args[0] == "--json":
		return writeJSON(out, diagnostics, build, 0)
	default:
		fmt.Fprintln(diagnostics, name+": --version accepts only --json")
		return 2
	}
}
