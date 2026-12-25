package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

type object = map[string]any

// A failed integration assertion ends the command and retains the call site in
// the stack trace, as well as any process output supplied by the check.
func require(ok bool, details ...any) {
	if !ok {
		panic(fmt.Sprint(details...))
	}
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func obj(value any) object {
	result, ok := value.(object)
	require(ok, "expected a JSON object: ", value)
	return result
}

func objects(value any) []object {
	items := array(value)
	results := make([]object, len(items))
	for i, item := range items {
		results[i] = obj(item)
	}
	return results
}

func array(value any) []any {
	if values, ok := value.([]object); ok {
		result := make([]any, len(values))
		for i, item := range values {
			result[i] = item
		}
		return result
	}
	if values, ok := value.([]string); ok {
		result := make([]any, len(values))
		for i, item := range values {
			result[i] = item
		}
		return result
	}
	values, ok := value.([]any)
	require(ok, "expected a JSON array: ", value)
	return values
}

func str(value any) string {
	result, ok := value.(string)
	require(ok, "expected a JSON string: ", value)
	return result
}

func num(value any) float64 {
	switch value := value.(type) {
	case float64:
		return value
	case int:
		return float64(value)
	default:
		panic(fmt.Sprintf("expected a JSON number, got %v", value))
	}
}

func integer(value any) int {
	result := num(value)
	require(result == math.Trunc(result), "expected an integer: ", result)
	return int(result)
}

func equal(left, right any) bool {
	return jsonText(left) == jsonText(right)
}

func near(actual, expected, tolerance float64) bool {
	return math.Abs(actual-expected) <= tolerance
}

func jsonText(value any) string {
	data, err := json.Marshal(value)
	must(err)
	return string(data)
}

func readFile(path string) []byte {
	data, err := os.ReadFile(path)
	must(err)
	return data
}

func writeFile(path string, data []byte) {
	must(os.WriteFile(path, data, 0o600))
}

func copyFile(source, destination string) {
	writeFile(destination, readFile(source))
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false
	}
	must(err)
	return true
}

func digest(path string) string {
	return fmt.Sprintf("%x", sha256.Sum256(readFile(path)))
}

func environment(base []string, overrides ...string) []string {
	result := append([]string{}, base...)
	for _, override := range overrides {
		name, _, _ := strings.Cut(override, "=")
		index := len(result)
		for i, variable := range result {
			if strings.HasPrefix(variable, name+"=") {
				index = i
				break
			}
		}
		if index == len(result) {
			result = append(result, override)
		} else {
			result[index] = override
		}
	}
	return result
}

type suite struct {
	cli string
	env []string
}

func (s suite) cliJSON(args []string, options testworkflow.CLIOptions) object {
	if options.Environment == nil {
		options.Environment = s.env
	}
	result, err := testworkflow.RunCLI(s.cli, args, options)
	must(err)
	return result
}

func (s suite) manifest(jobs []object, expectedExit ...int) []object {
	status := 0
	if len(expectedExit) != 0 {
		status = expectedExit[0]
	}
	reply := s.cliJSON([]string{"projects", "-"}, testworkflow.CLIOptions{
		Input: jsonText(object{"workers": 2, "jobs": jobs}), Status: status,
	})
	results := objects(reply["jobs"])
	if status == 0 {
		for _, job := range results {
			_, failed := job["error"]
			require(!failed, reply)
		}
	}
	return results
}

type mcpOptions struct {
	tool           string
	expectError    bool
	exportProgress bool
	flags          []string
}

type mcpOption func(*mcpOptions)

func mcpTool(name string) mcpOption {
	return func(o *mcpOptions) { o.tool = name }
}

func mcpError() mcpOption {
	return func(o *mcpOptions) { o.expectError = true }
}

func mcpFlags(flags ...string) mcpOption {
	return func(o *mcpOptions) { o.flags = flags }
}

func mcpExportProgress() mcpOption {
	return func(o *mcpOptions) { o.exportProgress = true }
}

func (s suite) mcp(arguments object, options ...mcpOption) []object {
	opts := mcpOptions{tool: "audacity_process_projects"}
	for _, option := range options {
		option(&opts)
	}
	const token = "project-engine-ci-batch"
	entries, ok := arguments["jobs"]
	if !ok {
		entries = arguments["inputs"]
	}
	total := len(array(entries))
	var updates []object
	receivedExportProgress := false
	report := func(update object) {
		require(update["progressToken"] == token && num(update["total"]) == float64(total), update)
		require(len(updates) == 0 || num(update["progress"]) > num(updates[len(updates)-1]["progress"]), update)
		if message, ok := update["message"].(string); ok && strings.Contains(message, "exporting WAV") {
			receivedExportProgress = true
		}
		updates = append(updates, update)
	}

	var flags []string
	if opts.tool == "audacity_process_projects" {
		flags = append(flags, "--enable-file-output")
	}
	flags = append(flags, opts.flags...)
	client, err := testworkflow.StartMCPWithTimeout(s.cli, s.env, "project-engine-ci", 90*time.Second, flags...)
	must(err)
	defer func() { must(client.Close()) }()
	reply, err := client.Call(opts.tool, arguments, testworkflow.ProgressToken(token),
		testworkflow.OnProgress(report))
	must(err)
	require((reply["isError"] == true) == opts.expectError, reply)
	require(len(updates) != 0 && num(updates[0]["progress"]) == 0 &&
		num(updates[len(updates)-1]["progress"]) == float64(total), reply, updates)
	require(!opts.exportProgress || receivedExportProgress, updates)
	return objects(obj(reply["structuredContent"])["jobs"])
}

type wavFile struct {
	channels    int
	rate        int
	sampleBytes int
	data        []byte
}

func readWAV(path string) wavFile {
	data := readFile(path)
	require(len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE",
		"invalid WAV header: ", path)
	var wave wavFile
	for i := 12; i+8 <= len(data); {
		size := int(binary.LittleEndian.Uint32(data[i+4 : i+8]))
		end := i + 8 + size
		require(end <= len(data), "truncated WAV chunk: ", path)
		chunk := data[i+8 : end]
		switch string(data[i : i+4]) {
		case "fmt ":
			require(len(chunk) >= 16, "invalid WAV format: ", path)
			format := binary.LittleEndian.Uint16(chunk[:2])
			require(format == 1 || format == 0xfffe && len(chunk) >= 40 && binary.LittleEndian.Uint32(chunk[24:28]) == 1,
				"expected PCM WAV: ", path)
			wave.channels = int(binary.LittleEndian.Uint16(chunk[2:4]))
			wave.rate = int(binary.LittleEndian.Uint32(chunk[4:8]))
			wave.sampleBytes = int(binary.LittleEndian.Uint16(chunk[14:16])+7) / 8
		case "data":
			wave.data = chunk
		}
		i = end + size%2
	}
	require(wave.channels > 0 && wave.rate > 0 && wave.sampleBytes > 0 && wave.data != nil &&
		len(wave.data)%(wave.channels*wave.sampleBytes) == 0, "invalid WAV: ", path)
	return wave
}

func (w wavFile) samples() []int16 {
	require(w.sampleBytes == 2, "expected 16-bit PCM")
	samples := make([]int16, len(w.data)/2)
	for i := range samples {
		samples[i] = int16(binary.LittleEndian.Uint16(w.data[2*i:]))
	}
	return samples
}

func peak(path string) float64 {
	samples := readWAV(path).samples()
	require(len(samples) != 0, "empty WAV: ", path)
	peak := 0.0
	for _, sample := range samples {
		peak = max(peak, math.Abs(float64(sample)))
	}
	return peak
}

func assertSilence(path, reference string) {
	actual, expected := readWAV(path), readWAV(reference)
	require(actual.channels == expected.channels && actual.rate == expected.rate &&
		actual.sampleBytes == expected.sampleBytes && len(actual.data) == len(expected.data), path, reference)
	require(actual.sampleBytes == 2 && bytes.Count(actual.data, []byte{0}) == len(actual.data),
		"expected silence: ", path)
}
