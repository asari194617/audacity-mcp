package recording

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/transport"
)

type duplexFixture struct {
	t          *testing.T
	opened     int
	played     int
	events     []string
	consume    func([]byte, time.Time, bool)
	onPlayback func(int, time.Time) error
	inputFault error
}

type duplexInput struct{ *duplexFixture }
type duplexOutput struct{ *duplexFixture }
type duplexCapture struct{ *duplexFixture }
type duplexPlayer struct {
	*duplexFixture
	fault error
}

func (b duplexInput) Discover() Inventory {
	return Inventory{Available: true, Devices: []Device{
		{ID: "default-input", InputChannels: 1, NominalSampleRate: 8000, Default: true},
		{ID: "mic", InputChannels: 2, NominalSampleRate: 8000},
	}}
}

func (b duplexInput) OpenTimed(_ context.Context, device Device, rate int, consume func([]byte, time.Time, bool), _ func(error)) (TimedSource, error) {
	b.t.Helper()
	if device.ID != "mic" || rate != 8000 {
		b.t.Fatalf("unexpected input %+v, rate %d", device, rate)
	}
	b.opened++
	b.events = append(b.events, "input armed")
	b.consume = consume
	consume(pcm(10, 11, 12, 13), time.Now(), false)
	return duplexCapture{b.duplexFixture}, nil
}

func (duplexCapture) Pause() error        { return nil }
func (duplexCapture) Resume() error       { return nil }
func (c duplexCapture) CheckRoute() error { return c.inputFault }
func (c duplexCapture) Close() error {
	c.events = append(c.events, "close input")
	c.consume = nil
	return nil
}

func (b duplexOutput) Discover() transport.OutputInventory {
	return transport.OutputInventory{Available: true, Devices: []transport.OutputDevice{
		{ID: "default-output", OutputChannels: 2, Default: true},
		{ID: "wired", OutputChannels: 4},
	}}
}

func (b duplexOutput) Prepare(_ context.Context, _ *audio.PlaybackSource, device transport.OutputDevice, channels []int) (transport.Stimulus, error) {
	b.t.Helper()
	if device.ID != "wired" || !reflect.DeepEqual(channels, []int{2}) {
		b.t.Fatalf("unexpected output %+v, channels %v", device, channels)
	}
	b.events = append(b.events, "prepare wired output")
	return &duplexPlayer{duplexFixture: b.duplexFixture}, nil
}

func (p *duplexPlayer) StartAt(at time.Time) error {
	p.t.Helper()
	if p.consume == nil || !at.After(time.Now()) {
		p.t.Fatal("input was not armed ahead of scheduled playback")
	}
	p.events = append(p.events, "schedule playback")
	p.played++
	p.fault = p.onPlayback(p.played, at)
	return nil
}
func (p *duplexPlayer) Check() error { return p.fault }
func (p *duplexPlayer) Close()       { p.events = append(p.events, "close output") }

func stimulusWAV(t *testing.T, engine *audio.Engine, path string, frames int) string {
	t.Helper()
	output, err := engine.PrepareRecordingOutput(path)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	if err := output.Publish(t.Context(), 8000, 1, make([]byte, 2*frames)); err != nil {
		t.Fatal(err)
	}
	return path
}

func duplexRequest(path string, steps ...DuplexStep) DuplexRequest {
	for index := range steps {
		steps[index].Stimulus = path
	}
	return DuplexRequest{
		OutputSettings: transport.OutputSettings{OutputDeviceID: "wired", OutputChannels: []int{2}},
		InputDeviceID:  "mic", InputChannels: []int{1}, Steps: steps,
	}
}

func TestDuplexTrimsSettlingAndPublishesEachStep(t *testing.T) {
	engine := audio.NewEngine()
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.wav"), filepath.Join(dir, "second.wav")
	path := stimulusWAV(t, engine, filepath.Join(dir, "stimulus.wav"), 8000)
	fixture := &duplexFixture{t: t}
	fixture.onPlayback = func(step int, at time.Time) error {
		settling := []time.Duration{10 * time.Millisecond, 30 * time.Millisecond}[step-1]
		// First frame in this packet is still settling. Capture the next two
		// frames, excluding the fourth, from the selected second input channel.
		fixture.consume(pcm(0, -1, 1, int16(step), 2, int16(step+10), 3, -2), at.Add(settling-125*time.Microsecond), step == 2)
		return nil
	}
	runner := NewDuplexRunner(engine, duplexInput{fixture}, duplexOutput{fixture})
	request := duplexRequest(path, DuplexStep{SettlingSeconds: .01, CaptureSeconds: .00025, Output: first},
		DuplexStep{SettlingSeconds: .03, CaptureSeconds: .00025, Output: second})
	result, err := runner.Run(t.Context(), request)
	if err != nil || result.Status != jobs.Succeeded || len(result.Steps) != 2 || result.StoppedAt != nil {
		t.Fatalf("duplex result %+v, %v", result, err)
	}
	for index, step := range result.Steps {
		if step.Index != index || !step.Published || step.CapturedFrames != 2 || *step.StartFrame != 3 || *step.EndFrame != 5 {
			t.Fatalf("step %+v", step)
		}
		settling := step.Timing.CaptureTargetSeconds - step.Timing.PlaybackStartTargetSeconds
		if settling-request.Steps[index].SettlingSeconds > 1e-9 || settling-request.Steps[index].SettlingSeconds < -1e-9 ||
			step.Timing.InputArmedSeconds >= step.Timing.PlaybackStartTargetSeconds ||
			*step.Timing.FirstCapturedSeconds != step.Timing.CaptureTargetSeconds || step.Timing.InputTimestampEstimated != (index == 1) {
			t.Fatalf("timing %+v", step.Timing)
		}
		wav, err := os.ReadFile(step.Output)
		if err != nil || len(wav) != 48 || !bytes.Equal(wav[44:], pcm(int16(index+1), int16(index+11))) {
			t.Fatalf("response WAV %v: %v", wav, err)
		}
	}
	want := []string{"prepare wired output", "input armed", "schedule playback", "close output", "close input"}
	if !reflect.DeepEqual(fixture.events, append(append([]string{}, want...), want...)) {
		t.Fatal(fixture.events)
	}
}

func TestDuplexStimulusDurationBoundary(t *testing.T) {
	engine := audio.NewEngine()
	dir := t.TempDir()
	fixture := &duplexFixture{t: t}
	fixture.onPlayback = func(_ int, at time.Time) error {
		fixture.consume(make([]byte, 4*1600), at.Add(100*time.Millisecond), false)
		return nil
	}
	runner := NewDuplexRunner(engine, duplexInput{fixture}, duplexOutput{fixture})
	step := DuplexStep{SettlingSeconds: .1, CaptureSeconds: .2}

	short := stimulusWAV(t, engine, filepath.Join(dir, "short.wav"), 2399)
	if result, err := runner.Run(t.Context(), duplexRequest(short, step)); err == nil || result.ErrorCode != jobs.InvalidJob || len(fixture.events) != 0 {
		t.Fatalf("one frame short: %+v, %v", result, err)
	}
	exact := stimulusWAV(t, engine, filepath.Join(dir, "exact.wav"), 2400)
	result, err := runner.Run(t.Context(), duplexRequest(exact, step))
	if err != nil || result.Status != jobs.Succeeded || len(result.Steps) != 1 || result.Steps[0].CapturedFrames != 1600 {
		t.Fatalf("exact duration: %+v, %v", result, err)
	}
}

func TestDuplexStopsOnDeviceLossOrCancellation(t *testing.T) {
	for _, scenario := range []struct {
		name string
		code jobs.Code
	}{
		{"output lost", "playback_failed"},
		{"input lost", "input_unavailable"},
		{"canceled", jobs.RequestCanceled},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			engine := audio.NewEngine()
			dir := t.TempDir()
			first := filepath.Join(dir, "first.wav")
			second := filepath.Join(dir, "second.wav")
			fixture := &duplexFixture{t: t}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			fixture.onPlayback = func(step int, at time.Time) error {
				if step == 1 {
					fixture.consume(pcm(1, 2, 3, 4), at, false)
					return nil
				}
				fixture.consume(pcm(5, 6), at, false)
				switch scenario.code {
				case jobs.RequestCanceled:
					cancel()
					return nil
				case "input_unavailable":
					fixture.inputFault = jobs.WithCode(scenario.code, errors.New("selected input disconnected"))
					return nil
				default:
					return jobs.WithCode(scenario.code, errors.New("wired output disconnected"))
				}
			}
			runner := NewDuplexRunner(engine, duplexInput{fixture}, duplexOutput{fixture})
			request := duplexRequest(stimulusWAV(t, engine, filepath.Join(dir, "stimulus.wav"), 8000),
				DuplexStep{CaptureSeconds: .00025, Output: first}, DuplexStep{CaptureSeconds: .00025, Output: second}, DuplexStep{CaptureSeconds: .00025})
			result, err := runner.Run(ctx, request)
			if err == nil || result.Status != jobs.Partial || result.StoppedAt == nil || *result.StoppedAt != 1 || len(result.Steps) != 2 ||
				result.Steps[1].CapturedFrames != 1 || result.Steps[1].Published || fixture.played != 2 || fixture.opened != 2 {
				t.Fatalf("partial %+v: %v", result, err)
			}
			if result.Steps[1].ErrorCode != scenario.code {
				t.Fatal(result.Steps[1])
			}
			if !reflect.DeepEqual(fixture.events[len(fixture.events)-2:], []string{"close output", "close input"}) {
				t.Fatal(fixture.events)
			}
			if _, err := os.Stat(first); err != nil {
				t.Fatal("completed response was lost", err)
			}
			if _, err := os.Stat(second); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("partial response was published", err)
			}
		})
	}
}

func TestDuplexRejectsUnavailableDeviceAndUnscopedOutputBeforeCapture(t *testing.T) {
	read, output := t.TempDir(), t.TempDir()
	policy, err := filescope.New([]string{read}, []string{output})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	path := stimulusWAV(t, audio.NewEngine(), filepath.Join(read, "stimulus.wav"), 8000)
	fixture := &duplexFixture{t: t}
	runner := NewDuplexRunner(audio.NewEngineWithScope(policy), duplexInput{fixture}, duplexOutput{fixture})
	request := duplexRequest(path, DuplexStep{CaptureSeconds: .01, Output: filepath.Join(read, "denied.wav")})
	request.OutputDeviceID = "unavailable"
	if result, err := runner.Run(t.Context(), request); err == nil || result.ErrorCode != "output_unavailable" || len(fixture.events) > 0 {
		t.Fatalf("missing output %+v: %v", result, err)
	}
	request.OutputDeviceID = "wired"
	if result, err := runner.Run(t.Context(), request); err == nil || result.StoppedAt == nil || *result.StoppedAt != 0 || len(fixture.events) > 0 {
		t.Fatalf("unscoped output %+v: %v", result, err)
	}
}
