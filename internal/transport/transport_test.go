package transport

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
)

type fakePlayer struct {
	cursor                             float64
	running, looping, closed, failPlay bool
}

func (p *fakePlayer) close()               { p.closed, p.running = true, false }
func (p *fakePlayer) play() bool           { p.running = !p.failPlay; return p.running }
func (p *fakePlayer) pause()               { p.running = false }
func (p *fakePlayer) seek(seconds float64) { p.cursor = seconds }
func (p *fakePlayer) loop(enabled bool)    { p.looping = enabled }
func (p *fakePlayer) position() float64    { return p.cursor }
func (p *fakePlayer) playing() bool        { return p.running }

func fixture(t *testing.T, dir string) string {
	t.Helper()
	const frames, rate = 8000, 8000
	data := make([]byte, 44+frames*2)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], rate)
	binary.LittleEndian.PutUint32(data[28:], rate*2)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], frames*2)
	path := filepath.Join(dir, "source.wav")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func number(value float64) *float64 { return &value }

func testController(t *testing.T) (*Controller, *bool) {
	t.Helper()
	c := New(audio.NewEngine(), projects.NewEngine(""))
	t.Cleanup(c.Close)
	fail := false
	c.open = func(_ []byte) (player, error) {
		if fail {
			return nil, errors.New("failed to open replacement player")
		}
		return &fakePlayer{}, nil
	}
	return c, &fail
}

func do(t *testing.T, c *Controller, req Request) State {
	t.Helper()
	req.ObservationID = c.Status().ObservationID
	result := c.Execute(t.Context(), req)
	if result.Status != jobs.Succeeded {
		t.Fatalf("%+v", result)
	}
	return result.State
}

func TestTransportTransitionsAndRanges(t *testing.T) {
	c, fail := testController(t)
	path := fixture(t, t.TempDir())
	empty := c.Status()
	s := do(t, c, Request{Action: "load", Input: path})
	if s.Mode != "stopped" || s.DurationSeconds != 1 || s.SourceKind != "wav" || s.PlaybackRange.EndFrame != 8000 {
		t.Fatal(s)
	}
	stale := c.Execute(t.Context(), Request{Action: "play", ObservationID: empty.ObservationID})
	if stale.ErrorCode != "stale_observation" || stale.State.Mode != "stopped" {
		t.Fatal(stale)
	}

	s = do(t, c, Request{Action: "set_range", StartSeconds: number(0.10003), EndSeconds: number(0.9)})
	if s.PlaybackRange.StartFrame != 800 || s.PositionSeconds != 0.1 {
		t.Fatal(s)
	}
	s = do(t, c, Request{Action: "seek", PositionSeconds: number(0.4)})
	if s.Mode != "stopped" || s.PositionSeconds != 0.4 {
		t.Fatal(s)
	}

	s = do(t, c, Request{Action: "play"})
	p := c.player.(*fakePlayer)
	if s.Mode != "playing" || math.Abs(p.cursor-0.3) > 1e-9 {
		t.Fatal(s, p)
	}
	p.cursor = 0.45
	current := c.Status()
	if current.ObservationID != s.ObservationID || current.PositionSeconds != 0.55 {
		t.Fatal(current)
	}

	s = do(t, c, Request{Action: "set_loop", StartSeconds: number(0.3), EndSeconds: number(0.5)})
	loop := c.player.(*fakePlayer)
	if !p.closed || loop == p || !loop.looping || !loop.running || s.PositionSeconds != 0.3 ||
		s.LoopRange.StartFrame != 2400 || s.LoopRange.EndFrame != 4000 {
		t.Fatal(s, p, loop)
	}

	rejected := c.Execute(t.Context(), Request{Action: "seek", PositionSeconds: number(0.5), ObservationID: s.ObservationID})
	if rejected.ErrorCode != jobs.InvalidJob || c.player != loop || rejected.State.ObservationID != s.ObservationID {
		t.Fatal(rejected)
	}
	s = do(t, c, Request{Action: "seek", PositionSeconds: number(0.4)})
	if math.Abs(loop.cursor-0.1) > 1e-9 || s.Mode != "playing" {
		t.Fatal(s, loop)
	}

	*fail = true
	rejected = c.Execute(t.Context(), Request{Action: "clear_loop", ObservationID: s.ObservationID})
	if rejected.Status != jobs.Failed || rejected.State.LoopRange == nil || !loop.running {
		t.Fatal(rejected, loop)
	}
	*fail = false

	s = do(t, c, Request{Action: "pause"})
	if s.Mode != "paused" || loop.running || s.PositionSeconds != 0.4 {
		t.Fatal(s, loop)
	}
	s = do(t, c, Request{Action: "stop"})
	if s.Mode != "stopped" || s.PositionSeconds != 0.3 {
		t.Fatal(s)
	}
	s = do(t, c, Request{Action: "clear_loop"})
	if s.LoopRange != nil || s.PositionSeconds != 0.3 || !loop.closed {
		t.Fatal(s)
	}
	s = do(t, c, Request{Action: "unload"})
	if s.Mode != "empty" || s.PlaybackRange != nil || s.Input != "" {
		t.Fatal(s)
	}
}

func TestTransportCompletionAndCancellation(t *testing.T) {
	c, _ := testController(t)
	do(t, c, Request{Action: "load", Input: fixture(t, t.TempDir())})
	playing := do(t, c, Request{Action: "play"})
	c.startedAt = time.Now().Add(-2 * time.Second)
	c.player.(*fakePlayer).running = false
	completed := c.Status()
	if completed.Mode != "completed" || completed.PositionSeconds != 1 || completed.ObservationID == playing.ObservationID {
		t.Fatal(completed)
	}
	stale := c.Execute(t.Context(), Request{Action: "seek", PositionSeconds: number(0.2), ObservationID: playing.ObservationID})
	if stale.ErrorCode != "stale_observation" {
		t.Fatal(stale)
	}
	s := do(t, c, Request{Action: "play"})
	if s.Mode != "playing" || s.PositionSeconds != 0 {
		t.Fatal(s)
	}
	do(t, c, Request{Action: "set_loop", StartSeconds: number(0.1), EndSeconds: number(0.5)})
	c.player.(*fakePlayer).running = false
	interrupted := c.Status()
	if interrupted.Mode != "interrupted" {
		t.Fatal(interrupted)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result := c.Execute(ctx, Request{Action: "unload", ObservationID: interrupted.ObservationID})
	if result.ErrorCode != jobs.RequestCanceled || result.State.Mode != "interrupted" {
		t.Fatal(result)
	}
}

func TestScopedWAVAndProjectPlayback(t *testing.T) {
	readRoot := t.TempDir()
	wav := fixture(t, readRoot)
	project := filepath.Join(readRoot, "source.aup4")
	if err := os.WriteFile(project, []byte("project"), 0600); err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(readRoot, "worker")
	script := `#!/bin/sh
if [ "$1" = --protocol-version ]; then
  echo 1
  exit 0
fi
grep -q '"save_project":false' "$1" || exit 3
grep -q '"staged_wave":' "$1" || exit 4
cp "$(dirname "$0")/source.wav" mix.wav || exit 5
printf '{"sample_rate":8000,"tracks":[],"label_count":0}' > "$2"
`
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{readRoot}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	c := New(audio.NewEngineWithScope(policy), projects.NewEngineWithScope(worker, policy))
	defer c.Close()
	c.open = func([]byte) (player, error) { return &fakePlayer{}, nil }
	s := do(t, c, Request{Action: "load", Input: wav})
	outside := fixture(t, t.TempDir())
	rejected := c.Execute(t.Context(), Request{Action: "load", Input: outside, ObservationID: s.ObservationID})
	if rejected.Status != jobs.Failed || rejected.State.Input != wav {
		t.Fatal(rejected)
	}
	s = do(t, c, Request{Action: "load", Input: project})
	if s.SourceKind != "project" || s.DurationSeconds != 1 {
		t.Fatal(s)
	}
	contents, err := os.ReadDir(readRoot)
	if err != nil || len(contents) != 3 {
		t.Fatal(contents, err)
	}
}

func TestNativeSilentWAVPrepare(t *testing.T) {
	if !NativeAvailable {
		t.Skip("native player is unavailable")
	}
	c := New(audio.NewEngine(), projects.NewEngine(""))
	defer c.Close()
	s := do(t, c, Request{Action: "load", Input: fixture(t, t.TempDir())})
	if s.Mode != "stopped" {
		t.Fatal(s)
	}
	do(t, c, Request{Action: "set_loop", StartSeconds: number(0.1), EndSeconds: number(0.3)})
	// An explicit local smoke test uses silence and the host audio device.
	if os.Getenv("AUDACITY_MCP_TEST_PLAYBACK") != "1" {
		return
	}
	do(t, c, Request{Action: "play"})
	time.Sleep(250 * time.Millisecond)
	if s := c.Status(); s.Mode != "playing" || s.PositionSeconds < 0.1 || s.PositionSeconds > 0.3 {
		t.Fatal(s)
	}
	do(t, c, Request{Action: "stop"})
}

type fakeRoutedPlayer struct {
	fakePlayer
	err error
}

func (p *fakeRoutedPlayer) Check() error { return p.err }
func (p *fakeRoutedPlayer) Close()       { p.close() }
func (p *fakeRoutedPlayer) StartAt(time.Time) error {
	p.play()
	return nil
}

func TestTransportPinsExplicitOutputAcrossRangeChanges(t *testing.T) {
	controller, _ := testController(t)
	path := fixture(t, t.TempDir())
	controller.discover = func() OutputInventory {
		return OutputInventory{Available: true, Devices: []OutputDevice{
			{ID: "default", OutputChannels: 2, Default: true},
			{ID: "wired", OutputChannels: 4},
		}}
	}
	controller.open = func([]byte) (player, error) {
		t.Fatal("explicit output fell back to the default player")
		return nil, nil
	}
	var pinned *fakeRoutedPlayer
	controller.openOutput = func(_ context.Context, _ *audio.PlaybackSource, _, _ int64, device OutputDevice, channels []int) (routedPlayer, error) {
		if device.ID != "wired" || len(channels) != 1 || channels[0] != 3 {
			t.Fatalf("device %+v, channels %v", device, channels)
		}
		pinned = &fakeRoutedPlayer{}
		return pinned, nil
	}
	state := do(t, controller, Request{Action: "load", Input: path, OutputSettings: OutputSettings{OutputDeviceID: "wired", OutputChannels: []int{3}}})
	if state.OutputDeviceID != "wired" || len(state.OutputChannels) != 1 || state.OutputChannels[0] != 3 {
		t.Fatal(state)
	}
	first := pinned
	do(t, controller, Request{Action: "play"})
	state = do(t, controller, Request{Action: "set_range", StartSeconds: number(.1), EndSeconds: number(.9)})
	if !first.closed || pinned == first || !pinned.running {
		t.Fatal(first, pinned)
	}
	pinned.err = errors.New("wired device disappeared")
	state = controller.Status()
	if state.Mode != "interrupted" || pinned.running {
		t.Fatal(state, pinned)
	}
	result := controller.Execute(t.Context(), Request{Action: "load", ObservationID: state.ObservationID, Input: path, OutputSettings: OutputSettings{OutputDeviceID: "unknown"}})
	if result.ErrorCode != "output_unavailable" || result.State.OutputDeviceID != "wired" {
		t.Fatal(result)
	}
}
