// test-cli-mcp checks executable validation, WAV parity, and project publication.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"time"

	test "github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
	"golang.org/x/sys/unix"
)

type record = map[string]any

const batch = "audacity_process_batch"

func checkCLIErrors(cli string) {
	for _, command := range [][]string{{}, {"unknown"}, {"serve"}, {"status"}, {"menu"}, {"invoke"}} {
		stderr := "unknown command"
		if len(command) == 0 {
			stderr = "Usage:"
		}
		test.Must(test.RunCLI(cli, command, test.CLIOptions{Status: 2, NoJSON: true, StderrContains: stderr}))
	}
	mcp := filepath.Join(filepath.Dir(cli), "audacity-mcp")
	for _, option := range []string{"--unknown", "--enable-desktop-writes"} {
		test.Must(test.RunCLI(mcp, []string{option}, test.CLIOptions{
			Status: 2, NoJSON: true, StderrContains: "flag provided but not defined",
		}))
	}
	for _, check := range []struct{ input, message string }{
		{"{", "invalid manifest"},
		{`{"jobs":[],"typo":1}`, "unknown field"},
		{"{} {}", "one JSON object"},
		{strings.Repeat(" ", (1<<20)+1), "exceeds 1 MiB"},
		{`{"jobs":[]}`, "provide 1–256 jobs"},
	} {
		result := test.Must(test.RunCLI(cli, []string{"batch", "-"}, test.CLIOptions{Status: 2, Input: check.input}))
		message, _ := result["error"].(string)
		test.Check(result["status"] == "invalid" && result["error_code"] == "invalid_batch" &&
			strings.Contains(message, check.message) && len(test.Objects(result["jobs"])) == 0,
			"wrong invalid manifest response for %s: %v", check.message, result)
	}
}

func checkManifestCancellation(cli, command string, interrupt syscall.Signal) {
	reader, writer, err := os.Pipe()
	test.MustDo(err)
	defer reader.Close()
	defer writer.Close()
	process := exec.Command(cli, command, "-")
	process.Stdin = reader
	var stdout, stderr bytes.Buffer
	process.Stdout, process.Stderr = &stdout, &stderr
	test.MustDo(process.Start())
	waited := false
	defer func() {
		if !waited {
			process.Process.Kill()
			process.Wait()
		}
	}()
	test.Must(writer.WriteString(`{"jobs":[`))

	// Keep the writer open. Wait for the child to consume the prefix, so the
	// signal arrives while it is blocked reading the rest of the manifest.
	deadline := time.Now().Add(10 * time.Second)
	fd := int(reader.Fd())
	for {
		var reads unix.FdSet
		reads.Set(fd)
		var immediate unix.Timeval
		ready, err := unix.Select(fd+1, &reads, nil, nil, &immediate)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		test.MustDo(err)
		if ready == 0 {
			break
		}
		test.Check(time.Now().Before(deadline), "%s did not consume the manifest prefix before %s", command, interrupt)
		time.Sleep(10 * time.Millisecond)
	}

	test.MustDo(process.Process.Signal(interrupt))
	finished := make(chan error, 1)
	go func() { finished <- process.Wait() }()
	waited = true
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case err := <-finished:
		var exit *exec.ExitError
		test.Check(errors.As(err, &exit) && exit.ExitCode() == 1 && stderr.Len() == 0,
			"%s canceled with %s: exit %v, stdout %q, stderr %q", command, interrupt, err, &stdout, &stderr)
	case <-timer.C:
		process.Process.Kill()
		<-finished
		test.Check(false, "%s did not exit after %s", command, interrupt)
	}
	var outcome record
	test.MustDo(json.Unmarshal(stdout.Bytes(), &outcome))
	message, _ := outcome["error"].(string)
	test.Check(outcome["status"] == "canceled" && outcome["error_code"] == "canceled" &&
		len(test.Objects(outcome["jobs"])) == 0 && message != "", "wrong cancellation outcome: %v", outcome)
}

func request(job record, output string) record {
	result := maps.Clone(job)
	result["output"] = output
	return result
}

type brokenJob struct {
	fields record
	code   string
}

func checkWAVBatch(cli, folder string) {
	source := filepath.Join(folder, "tone.wav")
	corrupt := filepath.Join(folder, "corrupt.wav")
	existing := filepath.Join(folder, "existing.wav")
	samples := make([]int16, 800)
	for frame := range samples {
		samples[frame] = int16(16000 * math.Sin(2*math.Pi*1000*float64(frame)/8000))
	}
	test.MustDo(test.WritePCM16(source, 8000, samples))
	original := test.Must(os.ReadFile(source))
	test.MustDo(os.WriteFile(corrupt, []byte("invalid WAVE data"), 0o600))
	sentinel := []byte("existing output")
	test.MustDo(os.WriteFile(existing, sentinel, 0o600))
	valid := record{
		"input": source, "start_seconds": 0.025, "end_seconds": 0.075,
		"effects": []record{{"type": "low_pass", "cutoff_hz": 240}, {"type": "invert"}},
	}
	broken := []brokenJob{
		{record{"input": filepath.Join(folder, "missing.wav")}, "input_not_found"},
		{record{"input": corrupt}, "invalid_wav"},
		{record{"start_seconds": 0.09, "end_seconds": 0.01}, "invalid_job"},
		{record{"effects": []record{{"type": "unknown"}}}, "invalid_job"},
		{record{"output": existing}, "output_exists"},
	}
	environment := append(os.Environ(), "AUDACITY_MCP_REDUCED_DETAIL=0")
	client := test.Must(test.StartMCP(cli, environment, "wav-e2e", "--enable-file-output"))
	defer func() { test.MustDo(client.Close()) }()
	test.Must(client.Send("unknown/method", nil, test.ExpectCode(-32601)))
	test.Check(len(test.Must(client.Send("ping", nil))) == 0, "unexpected MCP ping reply")

	var rendered [][]byte
	var lastJob record
	for _, entry := range []string{"cli", "mcp"} {
		output := filepath.Join(folder, entry+".wav")
		job := request(valid, output)
		var jobs []record
		for index, failure := range broken {
			failed := request(job, filepath.Join(folder, fmt.Sprintf("%s-failed-%d.wav", entry, index)))
			maps.Copy(failed, failure.fields)
			jobs = append(jobs, failed)
		}
		jobs = slices.Insert(jobs, 1, job)
		manifest := record{"workers": 3, "jobs": jobs}
		var result record
		if entry == "cli" {
			path := filepath.Join(folder, "wav.json")
			test.MustDo(os.WriteFile(path, []byte(test.JSON(manifest)), 0o600))
			result = test.Must(test.RunCLI(cli, []string{"batch", path}, test.CLIOptions{Status: 1}))
		} else {
			reply := test.Must(client.Call(batch, manifest))
			test.Check(reply["isError"] != true, "mixed batch returned a tool error: %v", reply)
			result = test.Object(reply["structuredContent"])
		}
		verifyWAVJobs(result, jobs, broken, existing, output)
		rendered = append(rendered, test.Must(os.ReadFile(output)))
		lastJob = job
	}
	test.Check(bytes.Equal(rendered[0], rendered[1]), "CLI and MCP rendered different WAV data")
	output := lastJob["output"].(string)
	floatSamples := test.Must(test.ReadFloatMono(output, 8000))
	test.Check(len(floatSamples) == 400, "wrong number of output samples: %d", len(floatSamples))
	peak := 0.0
	for _, sample := range floatSamples[100:] {
		peak = max(peak, math.Abs(float64(sample)))
	}
	test.Check(0.001 < peak && peak < 0.1, "low-pass did not attenuate the tone: peak = %g", peak)

	clean := filepath.Join(folder, "cli-success.wav")
	result := test.Must(test.RunCLI(cli, []string{"batch", "-"}, test.CLIOptions{
		Input: test.JSON(record{"jobs": []record{request(valid, clean)}}),
	}))
	test.Check(result["status"] == "succeeded" && bytes.Equal(test.Must(os.ReadFile(clean)), rendered[0]),
		"standalone WAV render differed: %v", result)
	repeated := test.Must(test.RunCLI(cli, []string{"batch", "-"}, test.CLIOptions{
		Status: 1, Input: test.JSON(record{"jobs": []record{lastJob}}),
	}))
	repeatedJobs := test.Objects(repeated["jobs"])
	test.Check(len(repeatedJobs) == 1 && repeatedJobs[0]["error_code"] == "output_exists" &&
		bytes.Equal(test.Must(os.ReadFile(output)), rendered[1]), "existing WAV changed or not rejected: %v", repeated)

	duplicate := record{"jobs": []record{lastJob, lastJob}}
	result = test.Must(test.RunCLI(cli, []string{"batch", "-"}, test.CLIOptions{Status: 2, Input: test.JSON(duplicate)}))
	test.Check(result["error_code"] == "invalid_batch", "duplicate CLI job accepted: %v", result)
	reply := test.Must(client.Call(batch, duplicate))
	test.Check(reply["isError"] == true && test.Field(reply, "structuredContent", "error_code") == "invalid_batch",
		"duplicate MCP job accepted: %v", reply)

	collision := filepath.Join(folder, "collision.wav")
	checkCollision(cli, environment, valid, collision, rendered[0])
	test.Check(bytes.Equal(test.Must(os.ReadFile(existing)), sentinel) &&
		bytes.Equal(test.Must(os.ReadFile(source)), original), "WAV batch changed its input or an existing output")
}

func verifyWAVJobs(result record, jobs []record, broken []brokenJob, existing, output string) {
	results := test.Objects(result["jobs"])
	test.Check(result["status"] == "partial" && len(results) == len(jobs), "wrong mixed WAV outcome: %v", result)
	for index, job := range results {
		test.Check(test.Field(job, "requested", "wav") == jobs[index]["output"], "requested output is out of order: %v", result)
	}
	success := results[1]
	test.Check(success["status"] == "succeeded" && reflect.DeepEqual(success["published"], record{"wav": output}), "wrong success: %v", success)
	test.Check(success["frames"] == float64(400) && success["channels"] == float64(1) && success["sample_rate"] == float64(8000),
		"wrong output WAV details: %v", success)
	for index, failed := range slices.Concat(results[:1], results[2:]) {
		test.Check(failed["status"] == "failed" && failed["error_code"] == broken[index].code &&
			len(test.Object(failed["published"])) == 0, "wrong failure: %v, want %s", failed, broken[index].code)
		path := test.Field(failed, "requested", "wav").(string)
		test.Check(path == existing || !test.Exists(path), "failed job published %s", path)
	}
}

func checkCollision(cli string, env []string, job record, path string, expected []byte) {
	manifest := record{"jobs": []record{request(job, path)}}
	type result struct {
		reply record
		err   error
	}
	finished := make(chan result, 2)
	for range 2 {
		go func() {
			session, err := test.StartMCP(cli, env, "wav-collision", "--enable-file-output")
			if err != nil {
				finished <- result{err: err}
				return
			}
			reply, err := session.Call(batch, manifest)
			finished <- result{reply: reply, err: errors.Join(err, session.Close())}
		}()
	}
	first, second := <-finished, <-finished
	test.MustDo(errors.Join(first.err, second.err))
	var statuses []string
	var rejected bool
	for _, response := range []record{first.reply, second.reply} {
		rows := test.Objects(test.Field(response, "structuredContent", "jobs"))
		test.Check(len(rows) == 1, "wrong collision reply: %v", response)
		status, _ := rows[0]["status"].(string)
		statuses = append(statuses, status)
		rejected = rejected || rows[0]["error_code"] == "output_exists"
	}
	slices.Sort(statuses)
	test.Check(slices.Equal(statuses, []string{"failed", "succeeded"}) && rejected,
		"concurrent same-path writes did not report one conflict: %v, %v", first.reply, second.reply)
	test.Check(bytes.Equal(test.Must(os.ReadFile(path)), expected), "colliding WAV output changed: %s", path)
}

func sqlite(directory, database, script string) []byte {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sqlite3", "-batch", "-bail", "-init", os.DevNull, database)
	cmd.Dir = directory
	cmd.Stdin = strings.NewReader(script)
	output, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("%s: %w: %s", database, err, exit.Stderr)
		}
		test.MustDo(err)
	}
	return output
}

func checkProjectDestinations(cli, folder string) {
	// Capture a committed WAL from a different version of the same database
	// before SQLite closes the connection and checkpoints it.
	sqlite(folder, "seed.aup4", "PRAGMA journal_mode=WAL; CREATE TABLE project(value); INSERT INTO project VALUES ('new');\n")
	fresh := test.Must(os.ReadFile(filepath.Join(folder, "seed.aup4")))
	oldWAL := sqlite(folder, "seed.aup4", "UPDATE project SET value = 'old';\n.shell cat seed.aup4-wal\n")
	test.Check(len(oldWAL) > 32, "SQLite did not produce a committed WAL")

	// Run this binary as a mock worker to stage a database and simulate a
	// competing writer just before publication, with no timing dependency.
	worker := filepath.Join(folder, "worker")
	test.MustDo(os.Symlink(test.Must(os.Executable()), worker))
	environment := append(os.Environ(), "AUDACITY_PROJECT_WORKER="+worker, "AUDACITY_MCP_REDUCED_DETAIL=0")
	conflicts := []struct {
		name, suffix string
		contents     []byte
	}{
		{"existing", "", []byte("existing project")},
		{"wal", "-wal", oldWAL},
		{"shm", "-shm", []byte{}},
		{"journal", "-journal", []byte("old journal")},
		{"late", "-wal", []byte("other writer")},
	}
	client := test.Must(test.StartMCP(cli, environment, "project-outputs", "--enable-file-output"))
	defer func() { test.MustDo(client.Close()) }()
	for _, entry := range []string{"cli", "mcp"} {
		directory := filepath.Join(folder, entry)
		test.MustDo(os.Mkdir(directory, 0o700))
		var jobs []record
		for _, conflict := range conflicts {
			source := filepath.Join(directory, conflict.name+".aup3")
			output := filepath.Join(directory, conflict.name+".aup4")
			test.MustDo(os.WriteFile(source, fresh, 0o600))
			jobs = append(jobs, record{"input": source, "output_project": output})
			if conflict.name != "late" {
				test.MustDo(os.WriteFile(output+conflict.suffix, conflict.contents, 0o600))
			}
		}
		clean := filepath.Join(directory, "clean.aup4")
		cleanSource := filepath.Join(directory, "clean.aup3")
		test.MustDo(os.WriteFile(cleanSource, fresh, 0o600))
		jobs = append(jobs, record{"input": cleanSource, "output_project": clean})
		manifest := record{"jobs": jobs}
		var result record
		if entry == "cli" {
			result = test.Must(test.RunCLI(cli, []string{"projects", "-"}, test.CLIOptions{
				Status: 1, Input: test.JSON(manifest), Environment: environment,
			}))
		} else {
			reply := test.Must(client.Call("audacity_process_projects", manifest))
			test.Check(reply["isError"] != true, "mixed projects returned a tool error: %v", reply)
			result = test.Object(reply["structuredContent"])
		}
		rows := test.Objects(result["jobs"])
		test.Check(result["status"] == "partial" && len(rows) == len(jobs), "wrong mixed project outcome: %v", result)
		for index, conflict := range conflicts {
			job := rows[index]
			output := filepath.Join(directory, conflict.name+".aup4")
			_, saved := job["saved_project"]
			test.Check(reflect.DeepEqual(job["requested"], record{"project": output}) &&
				job["status"] == "failed" && job["error_code"] == "output_exists" &&
				len(test.Object(job["published"])) == 0 && !saved,
				"wrong project conflict outcome for %s: %v", conflict.name, job)
			test.Check(test.Exists(filepath.Join(directory, conflict.name+".started")) == (conflict.name == "late"),
				"worker startup differed for %s: %v", conflict.name, job)
			test.Check(bytes.Equal(test.Must(os.ReadFile(output+conflict.suffix)), conflict.contents) &&
				test.Exists(output) == (conflict.name == "existing"), "project conflict changed %s", output)
		}
		saved := rows[len(rows)-1]
		test.Check(saved["status"] == "succeeded" && reflect.DeepEqual(saved["published"], record{"project": clean}),
			"project publication failed: %v", saved)
		test.Check(string(sqlite(directory, "clean.aup4", "SELECT value FROM project;\n")) == "new\n",
			"clean project contents differed: %s", clean)
		test.Check(len(test.Must(filepath.Glob(filepath.Join(directory, ".audacity-project-*")))) == 0,
			"project staging directories leaked into %s", directory)
	}
}

func runWorker(args []string) {
	if slices.Equal(args, []string{"--protocol-version"}) {
		fmt.Println(1)
		return
	}
	test.Check(len(args) == 2, "invalid mock worker call: %v", args)
	var request struct {
		Input         string `json:"input"`
		StagedProject string `json:"staged_project"`
	}
	test.MustDo(json.Unmarshal(test.Must(os.ReadFile(args[0])), &request))
	stem := strings.TrimSuffix(request.Input, filepath.Ext(request.Input))
	test.MustDo(os.WriteFile(stem+".started", nil, 0o600))
	test.MustDo(os.WriteFile(request.StagedProject, test.Must(os.ReadFile(request.Input)), 0o600))
	if filepath.Base(stem) == "late" {
		test.MustDo(os.WriteFile(stem+".aup4-wal", []byte("other writer"), 0o600))
	}
	test.MustDo(os.WriteFile(args[1], []byte(`{"sample_rate":48000,"tracks":[]}`), 0o600))
}

func main() {
	if filepath.Base(os.Args[0]) == "worker" {
		runWorker(os.Args[1:])
		return
	}
	cliFlag := flag.String("cli", "", "path to the CLI executable")
	flag.Parse()
	if *cliFlag == "" {
		flag.Usage()
		os.Exit(2)
	}
	cli := test.Must(filepath.EvalSymlinks(*cliFlag))
	cli = test.Must(filepath.Abs(cli))
	checkCLIErrors(cli)
	for _, command := range []string{"batch", "projects", "stems"} {
		for _, interrupt := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
			checkManifestCancellation(cli, command, interrupt)
		}
	}
	directory := test.Must(test.TemporaryDirectory("audacity-cli-mcp-"))
	defer os.RemoveAll(directory)
	checkWAVBatch(cli, directory)
	checkProjectDestinations(cli, directory)
	fmt.Println("CLI cancellation, CLI/MCP WAV parity, partial failures, collisions and project sidecar checks passed.")
}
