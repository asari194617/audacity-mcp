package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/command"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/asari194617/audacity-tools/internal/timeline"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCompressedInspectionCLIAndMCP(t *testing.T) {
	root, scratch, fixtures := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", scratch)
	policy, err := filescope.New([]string{root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(policy.Close)
	app := command.App{Audio: audio.NewEngineWithScope(policy), Projects: projects.NewEngine("")}
	conn := connectTestClient(t, app, false)
	response, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: "audacity_capabilities"})
	if err != nil || response.IsError {
		t.Fatalf("read-only capabilities: %v, %v", response, err)
	}
	caps := decodeJSON[struct {
		Codecs []codecs.Format `json:"audio_codecs"`
	}](t, response.StructuredContent)

	fixtureApp := command.App{Audio: audio.NewEngine()}
	source := filepath.Join(fixtures, "test-signal.wav")
	runBatch := func(t *testing.T, job audio.Job) {
		t.Helper()
		result, err := fixtureApp.Audio.Run(t.Context(), audio.Batch{Jobs: []audio.Job{job}})
		if err != nil || result.Failed() {
			t.Fatalf("fixture generation: %+v, %v", result, err)
		}
	}
	amplitude, frequency, shape := 0.25, 1000.0, "sine"
	runBatch(t, audio.Job{Output: source, Generator: &audio.Generator{
		Type: audio.GenerateTone, SampleRate: 48000, Channels: 2, DurationSeconds: 1.5,
		Amplitude: &amplitude, FrequencyHz: &frequency, Waveform: &shape,
	}})

	tested := 0
	for _, format := range caps.Codecs {
		if !format.Encode || !format.Decode || (format.Codec != "flac" && format.Codec != "mp3") {
			continue
		}
		tested++
		t.Run(format.Name, func(t *testing.T) {
			compressed := filepath.Join(root, "source"+strings.ToUpper(format.OutputExtensions[0]))
			decoded := filepath.Join(fixtures, format.Codec+".wav")
			start, end := 0.6, 1.3
			runBatch(t, audio.Job{Input: source, Output: compressed, RangeEdits: []timeline.Edit{
				{Type: timeline.Silence, StartSeconds: &start, EndSeconds: &end},
			}})
			runBatch(t, audio.Job{Input: compressed, Output: decoded})
			before, err := os.ReadFile(compressed)
			if err != nil {
				t.Fatal(err)
			}

			for _, tc := range []struct {
				tool string
				cli  []string
				args map[string]any
			}{
				{"audacity_analyze_audio", []string{"analyze"}, map[string]any{}},
				{"audacity_detect_silence", []string{"detect-silence"}, map[string]any{}},
				{"audacity_waveform", []string{"waveform", "--bins", "12", "--start-seconds", "0.25"},
					map[string]any{"bins": 12, "start_seconds": 0.25}},
				{"audacity_spectrogram", []string{"spectrogram", "--fft-size", "64", "--window-offset", "1", "--max-windows", "2"},
					map[string]any{"fft_size": 64, "window_offset": 1, "max_windows": 2}},
			} {
				t.Run(tc.tool, func(t *testing.T) {
					runCLI := func(app command.App, path string) map[string]any {
						t.Helper()
						var out, diagnostics bytes.Buffer
						if code := app.Run(t.Context(), append(tc.cli, path), nil, &out, &diagnostics); code != 0 {
							t.Fatalf("CLI exited %d: %s", code, &diagnostics)
						}
						return decodeJSON[map[string]any](t, json.RawMessage(out.Bytes()))
					}
					want := runCLI(fixtureApp, decoded)
					if tc.tool == "audacity_detect_silence" && want["total_intervals"] != float64(1) {
						t.Fatalf("fixture needs one pause: %v", want)
					}
					if got := runCLI(app, compressed); !reflect.DeepEqual(got, want) {
						t.Fatalf("CLI = %v, decoded WAV = %v", got, want)
					}
					tc.args["path"] = compressed
					response, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
					if err != nil || response.IsError {
						t.Fatalf("read-only tool: %v, %v", response, err)
					}
					if got := decodeJSON[map[string]any](t, response.StructuredContent); !reflect.DeepEqual(got, want) {
						t.Fatalf("MCP = %v, decoded WAV = %v", got, want)
					}
				})
			}

			malformed := filepath.Join(fixtures, "malformed"+format.OutputExtensions[0])
			if err := os.WriteFile(malformed, []byte("invalid compressed input"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := fixtureApp.Audio.AnalyzeAudio(t.Context(), malformed); jobs.NewOutcome(err).ErrorCode != "invalid_audio" {
				t.Fatalf("malformed compressed input: %v", err)
			}

			after, err := os.ReadFile(compressed)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("input changed: %v", err)
			}
		})
	}
	if tested == 0 {
		t.Skip("FLAC and MP3 round-trip codecs are unavailable")
	}

	if entries, err := os.ReadDir(root); err != nil || len(entries) != tested {
		t.Fatalf("unexpected published files: %v, %v", entries, err)
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("private decode left scratch files: %v, %v", entries, err)
	}
}

func TestCompressedInspectionUnavailableAndScope(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	policy, err := filescope.New([]string{root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(policy.Close)
	engine := audio.NewEngineWithScope(policy)

	input := filepath.Join(root, "source.mp3")
	if err := os.WriteFile(input, []byte("decoder required"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.AnalyzeAudio(t.Context(), input); jobs.NewOutcome(err).ErrorCode != "codec_unavailable" ||
		!strings.Contains(err.Error(), "Install FFmpeg") {
		t.Fatalf("missing decoder: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "outside.mp3")
	if _, err := engine.AnalyzeAudio(t.Context(), outside); err == nil ||
		!strings.Contains(err.Error(), "filesystem scope") || strings.Contains(err.Error(), outside) {
		t.Fatalf("out-of-scope compressed input: %v", err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := engine.AnalyzeAudio(canceled, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled compressed inspection: %v", err)
	}
}
