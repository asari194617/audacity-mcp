//go:build darwin

package plugins

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

type mockAudioUnitWorker struct {
	mode string
	gain float32
}

func (m *mockAudioUnitWorker) Close() {}
func (m *mockAudioUnitWorker) parameters() ([]AudioUnitParameter, error) {
	return []AudioUnitParameter{{ID: 2, Name: "Gain", Minimum: 0, Maximum: 2, Default: 1, Writable: true}}, nil
}
func (m *mockAudioUnitWorker) presets() ([]AudioUnitPreset, error) {
	return []AudioUnitPreset{{Number: 9, Name: "Half"}}, nil
}
func (m *mockAudioUnitWorker) setParameter(id uint32, value float32) error {
	if id != 2 {
		return errors.New("bad parameter")
	}
	m.gain = value
	return nil
}
func (m *mockAudioUnitWorker) setPreset(number int32) error {
	if number != 9 {
		return errors.New("bad preset")
	}
	m.gain = .5
	return nil
}
func (m *mockAudioUnitWorker) Process(samples []float32) error {
	switch m.mode {
	case "crash":
		os.Exit(77)
	case "hang":
		time.Sleep(time.Minute)
	}
	for i := range samples {
		samples[i] *= m.gain
	}
	return nil
}

// Run a controlled, synthetic host in a separate test process using the same
// protocol and inherited file descriptors as the actual Audio Unit worker.
func TestAudioUnitWorkerHelper(t *testing.T) {
	mode := os.Getenv("MCP_AUDIO_UNIT_TEST_WORKER")
	if mode == "" {
		return
	}
	input, output := os.NewFile(3, "test-request"), os.NewFile(4, "test-response")
	defer input.Close()
	defer output.Close()
	err := serveAudioUnitWorker(input, output, func(manufacturer, subtype string, rate, channels int) (AudioUnit, error) {
		if mode == "native_apple" && manufacturer == "appl" && subtype == "lpas" {
			return openNativeAudioUnit(manufacturer, subtype, rate, channels)
		}
		if manufacturer != "Tst1" || subtype != "gain" || rate != 48000 || channels != 2 {
			return nil, jobs.WithCode(AudioUnitUnavailable, errors.New("test component is missing"))
		}
		if mode == "hang_open" {
			time.Sleep(time.Minute)
		}
		return &mockAudioUnitWorker{mode: mode, gain: 1}, nil
	})
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func mockWorkerCommand(t *testing.T, mode string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestAudioUnitWorkerHelper$")
	cmd.Env = append(os.Environ(), "MCP_AUDIO_UNIT_TEST_WORKER="+mode)
	return cmd
}

func mockWorkerRequest() audioUnitWorkerRequest {
	return audioUnitWorkerRequest{Operation: "open", Manufacturer: "Tst1", Subtype: "gain", Rate: 48000, Channels: 2}
}

func TestIsolatedAudioUnitWorkerRoundTrip(t *testing.T) {
	host, err := startAudioUnitWorker(t.Context(), mockWorkerCommand(t, "normal"), 3*time.Second, mockWorkerRequest())
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	params, err := host.parameters()
	if err != nil || len(params) != 1 || params[0].ID != 2 || !params[0].Writable {
		t.Fatal(params, err)
	}
	presets, err := host.presets()
	if err != nil || len(presets) != 1 || presets[0].Number != 9 {
		t.Fatal(presets, err)
	}
	if err := host.setPreset(9); err != nil {
		t.Fatal(err)
	}
	samples := []float32{.5, -.25}
	if err := host.Process(samples); err != nil || samples[0] != .25 || samples[1] != -.125 {
		t.Fatal(samples, err)
	}
	if err := configureAudioUnit(t.Context(), host, AudioUnitSettings{Manufacturer: "Tst1", Subtype: "gain", Parameters: []AudioUnitValue{{ID: 2, Value: 2}}}); err != nil {
		t.Fatal(err)
	}
	if err := host.Process(samples); err != nil || samples[0] != .5 || samples[1] != -.25 {
		t.Fatal(samples, err)
	}
	if err := configureAudioUnit(t.Context(), host, AudioUnitSettings{Parameters: []AudioUnitValue{{ID: 2, Value: 3}}}); jobs.NewOutcome(err).ErrorCode != InvalidAudioUnit {
		t.Fatal(err)
	}
	host.Close()
	if host.command.ProcessState == nil {
		t.Fatal("worker was not reaped")
	}
}

func TestIsolatedAudioUnitWorkerFailureAndCancellation(t *testing.T) {
	for _, mode := range []string{"crash", "hang", "hang_open", "missing", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			started := time.Now()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			command := mockWorkerCommand(t, mode)
			request := mockWorkerRequest()
			if mode == "missing" {
				request.Manufacturer = "Nope"
			}
			timeout := 3 * time.Second
			if mode == "hang_open" {
				timeout = 500 * time.Millisecond
			}
			host, err := startAudioUnitWorker(ctx, command, timeout, request)
			if mode == "hang_open" || mode == "missing" {
				if host != nil || jobs.NewOutcome(err).ErrorCode != AudioUnitUnavailable || command.ProcessState == nil {
					t.Fatal(host, err, command.ProcessState)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				defer host.Close()
				host.timeout = 500 * time.Millisecond
				if mode == "cancel" {
					cancel()
				}
				err := host.Process([]float32{0, 0})
				want := AudioUnitUnavailable
				if mode == "cancel" {
					want = jobs.RequestCanceled
				}
				if jobs.NewOutcome(err).ErrorCode != want || command.ProcessState == nil {
					t.Fatal(err, command.ProcessState)
				}
			}
			if time.Since(started) > 6*time.Second {
				t.Fatal("external Audio Unit worker blocked after failure")
			}
		})
	}
}

// This uses Apple's known system low-pass fixture to exercise the real native
// host over the isolated process boundary without loading any custom plug-in.
func TestIsolatedAppleLowPassHost(t *testing.T) {
	request := mockWorkerRequest()
	request.Manufacturer, request.Subtype = "appl", "lpas"
	host, err := startAudioUnitWorker(t.Context(), mockWorkerCommand(t, "native_apple"), 3*time.Second, request)
	if err != nil {
		t.Skipf("system low-pass Audio Unit unavailable: %v", err)
	}
	defer host.Close()
	params, err := host.parameters()
	if err != nil || len(params) < 1 {
		t.Fatal(params, err)
	}
	if err := configureAudioUnit(t.Context(), host, AudioUnitSettings{Parameters: []AudioUnitValue{{ID: 0, Value: 200}}}); err != nil {
		t.Fatal(err)
	}
	samples := make([]float32, 8192)
	for i := 0; i < len(samples); i += 4 {
		samples[i] = .5
		samples[i+2] = -.5
	}
	if err := host.Process(samples); err != nil {
		t.Fatal(err)
	}
	for i := 4096; i < len(samples); i++ {
		if samples[i] < -.02 || samples[i] > .02 {
			t.Fatal("isolated system low-pass did not attenuate the high-frequency input", samples[i])
		}
	}
}
