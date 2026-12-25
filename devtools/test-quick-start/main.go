// test-quick-start exercises the README through a release or Homebrew executable.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	test "github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

type record = map[string]any

func readExample(readme, command string) string {
	// Use the documented input without executing shell code from Markdown.
	_, body, found := strings.Cut(readme, "audacity-cli "+command+" - <<'JSON'\n")
	manifest, _, ended := strings.Cut(body, "\nJSON\n")
	test.Check(found && ended, "missing %s quick start", command)
	return manifest
}

func verifyBuild(cli, tag, revision string, portable bool) bool {
	if tag == "v0.2.0" {
		test.Must(test.RunCLI(cli, []string{"--version"}, test.CLIOptions{
			Status: 2, NoJSON: true, StderrContains: "unknown command",
		}))
		return false
	}

	worker := test.Must(filepath.Abs("worker"))
	test.MustDo(os.WriteFile(worker, []byte("#!/bin/sh\ntouch \"$0-started\"\n"), 0o700))
	environment := append(os.Environ(), "AUDACITY_PROJECT_WORKER="+worker)
	modern := filepath.Base(cli) == "audacity-cli"
	versionFlags := []string{"--version"}
	if modern {
		versionFlags = append(versionFlags, "--json")
	}
	build := test.Must(test.RunCLI(cli, versionFlags, test.CLIOptions{Environment: environment}))
	if modern {
		mcp := filepath.Join(filepath.Dir(cli), "audacity-mcp")
		for _, executable := range []string{cli, mcp} {
			for _, versionFlag := range []string{"-v", "--version"} {
				checkTextVersion(executable, versionFlag, environment, build)
				metadata := test.Must(test.RunCLI(executable, []string{versionFlag, "--json"},
					test.CLIOptions{Environment: environment}))
				test.Check(reflect.DeepEqual(metadata, build), "version metadata differs for %s %s: %v", executable, versionFlag, metadata)
			}
		}
	}
	test.Check(!test.Exists(worker+"-started"), "--version started a worker")
	test.Check(tag == "" || build["version"] == tag, "wrong build version: %v", build)
	test.Check(revision == "" || build["revision"] == revision, "wrong build revision: %v", build)
	bundled := build["project_runtime_bundled"] == true
	test.Check((tag == "" && !portable) || bundled, "runtime must be bundled: %v", build)
	fmt.Println(test.JSON(build))
	return bundled
}

func checkTextVersion(executable, versionFlag string, environment []string, build record) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, versionFlag)
	cmd.Env = environment
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	stdout := test.Must(cmd.Output())
	want := fmt.Sprintf("%s version %s\n", filepath.Base(executable), build["version"])
	test.Check(diagnostics.Len() == 0 && string(stdout) == want, "unexpected version from %s %s: %q %q", executable, versionFlag, stdout, diagnostics.String())
}

func checkExamples(cli, root, tag, revision string, portable bool) {
	bundled := verifyBuild(cli, tag, revision, portable)
	readme := string(test.Must(os.ReadFile(filepath.Join(root, "README.md"))))
	test.MustDo(test.WritePCM16("source.wav", 48000, make([]int16, 48000)))
	var effects []any
	test.Must(test.RunCLI(cli, []string{"effects"}, test.CLIOptions{Result: &effects}))
	test.Check(len(effects) != 0, "effects returned an empty catalog")
	test.Must(test.RunCLI(cli, []string{"batch", "-"}, test.CLIOptions{Input: readExample(readme, "batch")}))
	for _, output := range []string{"voice.wav", "low-band.wav"} {
		test.Check(test.Must(os.Stat(output)).Size() > 44, "empty output file %s", output)
	}
	if tag != "v0.2.0" {
		probe := test.Must(test.RunCLI(cli, []string{"probe", "source.wav"}, test.CLIOptions{}))
		test.Check(probe["frames"] == float64(48000), "wrong source length: %v", probe)
	}
	if bundled {
		project := test.Must(os.ReadFile(filepath.Join(root, "testdata", "projects", "tone.aup3")))
		test.MustDo(os.WriteFile("project.aup3", project, 0o600))
		result := test.Must(test.RunCLI(cli, []string{"projects", "-"}, test.CLIOptions{Input: readExample(readme, "projects")}))
		test.Check(result["status"] == "succeeded", "README projects example failed: %v", result)
	}
	if modernRelease(tag) {
		checkCreation(cli)
	}
	checkTools(cli, tag)
}

func modernRelease(tag string) bool {
	switch tag {
	case "v0.4.0", "v0.4.1", "v0.4.2", "v0.5.0":
		return true
	}
	return false
}

func checkCreation(cli string) {
	generated := record{"jobs": []record{{
		"output": "generated.wav",
		"generator": record{
			"type": "silence", "sample_rate": 48000, "channels": 1, "duration_seconds": 0.1,
		},
	}}}
	result := test.Must(test.RunCLI(cli, []string{"batch", "-"}, test.CLIOptions{Input: test.JSON(generated)}))
	test.Check(result["status"] == "succeeded", "generate silence: %v", result)
	probe := test.Must(test.RunCLI(cli, []string{"probe", "generated.wav"}, test.CLIOptions{}))
	test.Check(probe["frames"] == float64(4800), "wrong generated length: %v", probe)
	creation := record{"jobs": []record{{
		"create_sample_rate": 48000,
		"imports":            []record{{"input": "generated.wav"}},
		"output_project":     "generated.aup4",
	}}}
	result = test.Must(test.RunCLI(cli, []string{"projects", "-"}, test.CLIOptions{Input: test.JSON(creation)}))
	test.Check(result["status"] == "succeeded", "create generated project: %v", result)
	test.Check(test.Must(os.Stat("generated.aup4")).Mode().IsRegular(), "generated.aup4 is not a regular file")
}

func checkTools(cli, tag string) {
	legacy := tag == "v0.2.0"
	writeFlag := "--enable-file-output"
	if legacy {
		writeFlag = "--enable-writes"
	}
	client := test.Must(test.StartMCP(cli, nil, "quick-start", writeFlag))
	defer func() { test.MustDo(client.Close()) }()
	response := test.Must(client.Send("tools/list", nil))
	names := make(map[string]bool)
	for _, tool := range test.Objects(response["tools"]) {
		name, ok := tool["name"].(string)
		test.Check(ok, "invalid tool name: %v", tool)
		names[name] = true
	}
	test.Check(names["audacity_process_batch"], "batch tool missing: %v", names)
	test.Check(names["audacity_invoke_menu"] == legacy, "wrong desktop tool profile: %v", names)
	switch tag {
	case "v0.2.0", "v0.3.0", "v0.4.0", "v0.4.1", "v0.4.2":
	default:
		test.Check(!names["audacity_status"] && !names["audacity_list_menu"] && !names["audacity_invoke_menu"],
			"unexpected desktop tools: %v", names)
	}
	if modernRelease(tag) {
		for _, name := range []string{"audacity_waveform", "audacity_spectrogram", "audacity_project_history",
			"audacity_transport", "audacity_record_audio", "audacity_apply_audio_unit"} {
			test.Check(names[name], "tool %s missing: %v", name, names)
		}
	}
	switch tag {
	case "v0.4.1", "v0.4.2", "v0.5.0":
		reply := test.Must(client.Call("audacity_capabilities", nil))
		capabilities := test.Object(reply["structuredContent"])
		features := test.Strings(test.Field(capabilities, "projects", "worker", "features"))
		test.Check(test.ContainsAll(features, "create_import", "export_settings", "envelope_edits"),
			"project worker features missing: %v", capabilities)
		if tag == "v0.5.0" {
			test.Check(names["audacity_describe_batch"] && names["audacity_list_project_realtime_effects"],
				"v0.5.0 tools missing: %v", names)
			_, desktop := capabilities["desktop"]
			test.Check(!desktop && test.ContainsAll(features, "realtime_effect_catalog"), "v0.5.0 capabilities: %v", capabilities)
			catalog := test.Must(test.RunCLI(cli, []string{"project-effects"}, test.CLIOptions{}))
			test.Check(catalog["available"] == true && len(test.Objects(catalog["effects"])) >= 4, "v0.5.0 project effects: %v", catalog)
		}
	}
}

func main() {
	cliFlag := flag.String("cli", "", "path to the CLI executable")
	tag := flag.String("tag", "", "expected portable release tag or v0.2.0 for the legacy cask")
	revision := flag.String("revision", "", "expected portable source commit")
	portable := flag.Bool("portable", false, "require a bundled runtime")
	flag.Parse()
	if *cliFlag == "" || (*tag == "v0.2.0" && (*portable || *revision != "")) {
		flag.Usage()
		os.Exit(2)
	}
	cli := test.Must(filepath.Abs(*cliFlag))
	root := test.Must(os.Getwd())
	test.MustDo(os.Unsetenv("AUDACITY_PROJECT_WORKER"))
	directory := test.Must(test.TemporaryDirectory("audacity-quick-start-"))
	defer os.RemoveAll(directory)
	test.MustDo(os.Chdir(directory))
	defer os.Chdir(root)
	checkExamples(cli, root, *tag, *revision, *portable)
	fmt.Printf("Quick start passed for %s\n", cli)
}
