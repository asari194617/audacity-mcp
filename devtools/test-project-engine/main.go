// Command test-project-engine runs the native Audacity worker through the CLI,
// MCP, and the direct worker protocol.
package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/asari194617/audacity-tools/devtools/internal/buildsource"
	"github.com/asari194617/audacity-tools/devtools/internal/testworkflow"
)

func main() {
	workerPath := flag.String("worker", "", "use a separate development worker")
	contractPath := flag.String("contract-worker", "", "run direct protocol checks on an extracted worker")
	cliPath := flag.String("cli", "", "path to the CLI executable")
	legacyPath := flag.String("legacy", "", "path to the synthetic Audacity 3 test project")
	modernPath := flag.String("modern", "", "path to the upstream Audacity 4 test project")
	flag.Parse()
	if *cliPath == "" || *legacyPath == "" || *modernPath == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}

	distribution, err := testworkflow.TemporaryDirectory("audacity-distribution-test-")
	must(err)
	defer os.RemoveAll(distribution)
	var env []string
	for _, value := range os.Environ() {
		name, _, _ := strings.Cut(value, "=")
		if name == "AUDACITY_PROJECT_WORKER" || strings.HasPrefix(name, "DYLD_") ||
			strings.HasPrefix(name, "QT_") || strings.HasPrefix(name, "QML") {
			continue
		}
		env = append(env, value)
	}
	env = environment(env, "AUDACITY_MCP_REDUCED_DETAIL=0")
	cli := resolve(*cliPath)
	contractWorker := *contractPath
	if contractWorker == "" {
		contractWorker = *workerPath
	}
	if contractWorker != "" {
		contractWorker = resolve(contractWorker)
	}

	var temporary string
	if *workerPath != "" {
		env = environment(env, "AUDACITY_PROJECT_WORKER="+resolve(*workerPath))
	} else {
		isolated := filepath.Join(distribution, "bin")
		must(os.Mkdir(isolated, 0o700))
		standaloneCLI := filepath.Join(isolated, filepath.Base(cli))
		must(os.WriteFile(standaloneCLI, readFile(cli), 0o700))
		cli = standaloneCLI
		must(os.Symlink(filepath.Base(cli), filepath.Join(isolated, "audacity-mcp")))
		temporary = filepath.Join(distribution, "tmp")
		must(os.Mkdir(temporary, 0o700))
		env = environment(env, "PATH=/usr/bin:/bin", "TMPDIR="+temporary)

		pins, err := buildsource.Load(".")
		must(err)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, cli, "project-licenses")
		command.Env = env
		notices, err := command.Output()
		must(err)
		require(strings.Contains(string(notices), "Qt "+pins.QT.Version) &&
			strings.Contains(string(notices), "GNU GENERAL PUBLIC LICENSE"), "missing license notices")
		files, err := os.ReadDir(isolated)
		must(err)
		require(len(files) == 2 && exists(cli) && exists(filepath.Join(isolated, "audacity-mcp")),
			"unexpected files in the isolated distribution: ", files)
	}

	suite{cli, env}.exercise(resolve(*legacyPath), resolve(*modernPath), contractWorker)
	if temporary != "" {
		leftover, err := filepath.Glob(filepath.Join(temporary, "audacity-runtime-*"))
		must(err)
		require(len(leftover) == 0, "embedded runtime was not cleaned up: ", leftover)
	}
}

func resolve(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	must(err)
	absolute, err := filepath.Abs(resolved)
	must(err)
	return absolute
}

func (s suite) exercise(legacy, upstreamModern, contractWorker string) {
	inputs := []string{legacy, upstreamModern}
	legacyHash, modernUpstreamHash := digest(legacy), digest(upstreamModern)
	upstream := s.manifest([]object{{"input": upstreamModern}})
	require(len(objects(upstream[0]["tracks"])) >= 2, upstream)

	folder, err := testworkflow.TemporaryDirectory("audacity-engine-test-")
	must(err)
	defer os.RemoveAll(folder)
	checkHistory(s, legacy, folder)
	if contractWorker != "" {
		checkWorkerContract(contractWorker, legacy, folder)
	}

	// The upstream fixture has silent clips. Use the synthetic legacy tone
	// through the real writer to check an audible modern mix as well.
	modern := filepath.Join(folder, "audacity-4-tone.aup4")
	converted := s.manifest([]object{{
		"input": legacy, "output_project": modern,
		"edits": []object{{"track": 0, "name": "Converted by CLI", "pan": 0.25}},
	}})
	require(converted[0]["saved_project"] == modern, converted)
	inputs[1] = modern
	modernHash := digest(modern)
	loaded := s.manifest([]object{{"input": legacy}, {"input": modern}})
	modernTracks := objects(loaded[1]["tracks"])
	require(modernTracks[0]["name"] == "Converted by CLI" &&
		near(num(modernTracks[0]["pan"]), 0.25, 0.25e-9), loaded)
	for _, job := range loaded {
		require(len(objects(job["tracks"])) > 0 && num(job["sample_rate"]) > 0, job)
	}

	var references, jobs []object
	for i, source := range inputs {
		references = append(references, object{
			"input": source, "output_wav": filepath.Join(folder, fmt.Sprintf("reference-%d.wav", i)),
		})
		var edits []object
		tracks := objects(loaded[i]["tracks"])
		for _, track := range tracks {
			index := integer(track["index"])
			edits = append(edits, object{"track": index, "name": fmt.Sprintf("Headless %d-%d", i, index),
				"gain_db": -12})
		}
		if i == 0 {
			track := tracks[0]
			require(integer(track["clip_count"]) == 1, track)
			edits[0]["split_at_seconds"] = (num(track["start_seconds"]) + num(track["end_seconds"])) / 2
		}
		jobs = append(jobs, object{
			"input": source, "edits": edits,
			"output_project": filepath.Join(folder, fmt.Sprintf("edited-%d.aup4", i)),
			"output_wav":     filepath.Join(folder, fmt.Sprintf("edited-%d.wav", i)),
		})
	}
	originals := s.manifest(references)
	edited := s.mcp(object{"workers": 2, "jobs": jobs}, mcpExportProgress())
	require(len(edited) == 2, edited)
	var savedInputs []object
	for i, returned := range edited {
		_, failed := returned["error"]
		require(!failed && returned["saved_project"] == jobs[i]["output_project"] &&
			returned["exported_wav"] == jobs[i]["output_wav"], returned)
		before, after := peak(str(originals[i]["exported_wav"])), peak(str(returned["exported_wav"]))
		require(after > 0 && after < before*0.6, before, " ", after)
		savedInputs = append(savedInputs, object{"input": returned["saved_project"]})
	}
	require(integer(objects(edited[0]["tracks"])[0]["clip_count"]) == 2, edited[0])
	saved := s.manifest(savedInputs)
	for i, record := range saved {
		actual := objects(record["tracks"])[0]
		expected := objects(edited[i]["tracks"])[0]
		gain := math.Pow(10, -12.0/20.0)
		require(actual["name"] == fmt.Sprintf("Headless %d-0", i) &&
			near(num(actual["gain_linear"]), gain, gain*1e-5) &&
			actual["clip_count"] == expected["clip_count"] &&
			record["label_count"] == loaded[i]["label_count"], record)
	}

	split := str(edited[0]["saved_project"])
	splitHash := digest(split)
	mutedProject := filepath.Join(folder, "muted.aup4")
	muted := s.mcp(object{"jobs": []object{
		{"input": split, "output_project": mutedProject, "output_wav": filepath.Join(folder, "muted-mono.wav"),
			"edits": []object{{"track": 0, "mute": true}}},
		{"input": modern, "output_wav": filepath.Join(folder, "muted-stereo.wav"),
			"edits": []object{{"track": 0, "mute": true}}},
	}})
	require(len(muted) == 2, muted)
	for i, reference := range []object{edited[0], originals[1]} {
		_, failed := muted[i]["error"]
		require(!failed, muted[i])
		assertSilence(str(muted[i]["exported_wav"]), str(reference["exported_wav"]))
	}
	mutedHash := digest(mutedProject)
	reexported := s.mcp(object{"jobs": []object{
		{"input": mutedProject, "output_wav": filepath.Join(folder, "muted-reexport.wav")},
	}})[0]
	_, failed := reexported["error"]
	require(!failed, reexported)
	mutedTrack := objects(saved[0]["tracks"])[0]
	mutedTrack["mute"] = true
	require(equal(reexported["tracks"], []object{mutedTrack}), reexported)
	assertSilence(str(reexported["exported_wav"]), str(edited[0]["exported_wav"]))
	require(digest(split) == splitHash && digest(mutedProject) == mutedHash, "saved projects changed during export")

	// The read-only worker may open ancillary WAL files. The original
	// project bytes must be identical once the worker has exited.
	require(digest(legacy) == legacyHash && digest(upstreamModern) == modernUpstreamHash &&
		digest(modern) == modernHash, "source projects changed")
	reference := str(originals[0]["exported_wav"])
	checkProjectFailures(s, legacy, modern, reference, folder)
	checkScopedProjects(s, legacy, folder)
	checkEditBoundaries(s, legacy, objects(loaded[0]["tracks"]), folder)
	checkLiveWAL(s, legacy, reference, folder)
	checkRealtimeEffects(s, legacy, reference, folder)
	checkRealtimeEffectEdits(s, legacy, reference, folder)
	checkEmptyExports(s, modern, folder)
	checkClipIntervals(s, legacy, folder)
	checkLabels(s, legacy, folder)
	checkRangeEdits(s, legacy, folder)
	checkClipEdits(s, legacy, folder)
	checkClipNames(s, reference, folder)
	checkClipPitch(s, legacy, folder)
	checkEnvelopes(s, legacy, reference, folder)
	checkDryRun(s, legacy, folder)
	checkProjectCreation(s, folder)
	checkStems(s, legacy, reference, folder)
	checkConfigurableExport(s, legacy, folder)
	checkTrackEdits(s, legacy, reference, folder)
	fmt.Println("Headless CLI and MCP opened, edited, saved, exported and reopened Audacity 3 and 4 projects.")
	fmt.Println("Mixed CLI and MCP batches isolated rejected edits and preserved exact gain and pan limits.")
	fmt.Println("Invalid projects and unsafe destinations produced structured failed outcomes without overwriting files.")
	fmt.Println("Parallel snapshots included committed WAL changes and preserved the source database.")
	fmt.Println("Realtime track and master effects rendered to WAV and survived project save and reopen.")
	fmt.Println("Inspection returned bounded clip intervals and eligibility consistent with save and export.")
}
