// Package transport controls an independent, headless audio playback session.
package transport

import (
	"context"
	"crypto/rand"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
)

type player interface {
	close()
	play() bool
	pause()
	seek(float64)
	loop(bool)
	position() float64
	playing() bool
}

type Controller struct {
	mu           sync.Mutex
	audio        *audio.Engine
	projects     *projects.Engine
	open         func([]byte) (player, error)
	discover     func() OutputInventory
	openOutput   func(context.Context, *audio.PlaybackSource, int64, int64, OutputDevice, []int) (routedPlayer, error)
	output       OutputSettings
	player       player
	source       *audio.PlaybackSource
	path, kind   string
	selection    interval
	loop         *interval
	position     int64
	mode         string
	observation  string
	startedAt    time.Time
	startedFrame int64
}

type interval struct{ first, last int64 }

type Request struct {
	OutputSettings
	Action          string   `json:"action" jsonschema:"One of load, play, pause, stop, seek, set_range, set_loop, clear_loop, unload, status."`
	ObservationID   string   `json:"observation_id,omitempty" jsonschema:"Required for mutations. Use the observation_id returned by the most recent transport result."`
	Input           string   `json:"input,omitempty" jsonschema:"WAV or saved AUP3/AUP4 path, for load only."`
	PositionSeconds *float64 `json:"position_seconds,omitempty" jsonschema:"Absolute source timeline position for seek."`
	StartSeconds    *float64 `json:"start_seconds,omitempty" jsonschema:"Inclusive timeline bound for set_range or set_loop."`
	EndSeconds      *float64 `json:"end_seconds,omitempty" jsonschema:"Exclusive timeline bound for set_range or set_loop."`
}

type Range struct {
	StartSeconds float64 `json:"start_seconds"`
	EndSeconds   float64 `json:"end_seconds"`
	StartFrame   int64   `json:"start_frame"`
	EndFrame     int64   `json:"end_frame"`
}

type State struct {
	OutputSettings
	ObservationID   string  `json:"observation_id"`
	Mode            string  `json:"mode" jsonschema:"empty, stopped, playing, paused, completed, or interrupted."`
	Input           string  `json:"input,omitempty" jsonschema:"Untrusted source path; omitted in reduced detail mode."`
	SourceKind      string  `json:"source_kind,omitempty"`
	SampleRate      int     `json:"sample_rate,omitempty"`
	Channels        int     `json:"channels,omitempty"`
	DurationSeconds float64 `json:"duration_seconds,omitempty"`
	PositionSeconds float64 `json:"position_seconds"`
	PlaybackRange   *Range  `json:"playback_range,omitempty"`
	LoopRange       *Range  `json:"loop_range,omitempty"`
}

type Result struct {
	jobs.Outcome
	State State `json:"state"`
}

func New(wav *audio.Engine, project *projects.Engine) *Controller {
	return &Controller{audio: wav, projects: project, open: openNative, discover: discoverNativeOutputs, openOutput: openRouted, mode: "empty", observation: rand.Text()}
}

func (c *Controller) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unload()
}

func (c *Controller) unload() {
	if c.player != nil {
		c.player.close()
	}
	c.player, c.source, c.loop = nil, nil, nil
	c.path, c.kind, c.mode = "", "", "empty"
	c.position, c.selection = 0, interval{}
	c.output = OutputSettings{}
	c.changed()
}

func (c *Controller) changed() { c.observation = rand.Text() }

func (c *Controller) active() interval {
	if c.loop != nil {
		return *c.loop
	}
	return c.selection
}

func (c *Controller) described(i interval) *Range {
	rate := float64(c.source.Rate())
	return &Range{StartSeconds: float64(i.first) / rate, EndSeconds: float64(i.last) / rate, StartFrame: i.first, EndFrame: i.last}
}

func (c *Controller) state() State {
	s := State{OutputSettings: OutputSettings{OutputDeviceID: c.output.OutputDeviceID, OutputChannels: slices.Clone(c.output.OutputChannels)}, ObservationID: c.observation, Mode: c.mode, Input: c.path, SourceKind: c.kind}
	if c.source != nil {
		s.SampleRate, s.Channels = c.source.Rate(), c.source.Channels()
		s.DurationSeconds = float64(c.source.Frames()) / float64(s.SampleRate)
		s.PositionSeconds = float64(c.position) / float64(s.SampleRate)
		s.PlaybackRange = c.described(c.selection)
		if c.loop != nil {
			s.LoopRange = c.described(*c.loop)
		}
	}
	return s
}

// A playing cursor moves without invalidating its observation. Native playback
// completing or stopping unexpectedly changes the transport mode and guard.
func (c *Controller) refresh() {
	if c.mode != "playing" {
		return
	}
	active := c.active()
	if routed, ok := c.player.(routedPlayer); ok && routed.Check() != nil {
		c.player.pause()
		c.mode = "interrupted"
		c.changed()
		return
	}
	if c.player.playing() {
		frame := int64(math.Round(c.player.position()*float64(c.source.Rate()))) + active.first
		c.position = min(active.last, max(active.first, frame))
		return
	}
	// AVAudioPlayer may reset currentTime to zero after reaching its end.
	// A stopped player well before its expected end (or in an infinite loop)
	// is an interruption, rather than a successful natural completion.
	remaining := time.Duration(float64(active.last-c.startedFrame) / float64(c.source.Rate()) * float64(time.Second))
	if c.loop == nil && time.Since(c.startedAt)+100*time.Millisecond >= remaining {
		c.mode, c.position = "completed", active.last
	} else {
		c.mode = "interrupted"
	}
	c.changed()
}

func (c *Controller) Status() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refresh()
	return c.state()
}

func invalid(message string) error { return jobs.WithCode(jobs.InvalidJob, errors.New(message)) }

func (c *Controller) Execute(ctx context.Context, req Request) Result {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refresh()
	err := c.execute(ctx, req)
	return Result{Outcome: jobs.NewOutcome(err), State: c.state()}
}

func (c *Controller) execute(ctx context.Context, req Request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := req.validate(); err != nil {
		return err
	}
	if req.Action == "status" {
		return nil
	}
	if req.ObservationID == "" || req.ObservationID != c.observation {
		return jobs.WithCode("stale_observation", errors.New("the transport observation is stale; use the current transport state"))
	}
	if req.Action == "load" {
		return c.load(ctx, req.Input, req.OutputSettings)
	}
	if req.Action == "unload" {
		c.unload()
		return nil
	}
	if c.source == nil {
		return invalid("load an audio file or saved project first")
	}

	switch req.Action {
	case "play":
		if c.mode == "playing" {
			return nil
		}
		previous := c.position
		if c.position == c.active().last {
			c.seek(c.active().first)
		}
		if err := c.play(); err != nil {
			c.seek(previous)
			return err
		}
	case "pause":
		if c.mode == "playing" {
			c.player.pause()
			active := c.active()
			frame := int64(math.Round(c.player.position()*float64(c.source.Rate()))) + active.first
			c.position = min(active.last, max(active.first, frame))
			c.mode = "paused"
		}
	case "stop":
		c.player.pause()
		c.seek(c.active().first)
		c.mode = "stopped"
	case "seek":
		pos, err := c.frame(*req.PositionSeconds)
		if err != nil {
			return err
		}
		active := c.active()
		if pos < active.first || pos >= active.last {
			return invalid("seek position must fall inside the active playback range")
		}
		c.seek(pos)
		if c.mode == "completed" || c.mode == "interrupted" {
			c.mode = "paused"
		}
	case "set_range", "set_loop":
		first, err := c.frame(*req.StartSeconds)
		if err != nil {
			return err
		}
		last, err := c.frame(*req.EndSeconds)
		if err != nil {
			return err
		}
		if first >= last {
			return invalid("range start must precede end by at least one frame")
		}
		selected := interval{first, last}
		if req.Action == "set_range" {
			return c.replaceRange(ctx, selected, nil)
		}
		if first < c.selection.first || last > c.selection.last {
			return invalid("loop must fit within the playback range")
		}
		return c.replaceRange(ctx, c.selection, &selected)
	case "clear_loop":
		if c.loop == nil {
			return nil
		}
		return c.replaceRange(ctx, c.selection, nil)
	}
	c.changed()
	return nil
}

func (r Request) validate() error {
	switch r.Action {
	case "load":
		if r.Input == "" {
			return invalid("load requires an input path")
		}
	case "seek":
		if r.PositionSeconds == nil {
			return invalid("seek requires position_seconds")
		}
	case "set_range", "set_loop":
		if r.StartSeconds == nil || r.EndSeconds == nil {
			return invalid("range requires start_seconds and end_seconds")
		}
	case "play", "pause", "stop", "clear_loop", "unload", "status":
	default:
		return invalid("unknown transport action")
	}
	if (r.Action != "load" && (r.Input != "" || r.OutputDeviceID != "" || len(r.OutputChannels) != 0)) ||
		(r.Action != "seek" && r.PositionSeconds != nil) ||
		(r.Action != "set_range" && r.Action != "set_loop" && (r.StartSeconds != nil || r.EndSeconds != nil)) {
		return invalid("unexpected arguments for transport action")
	}
	return nil
}

func (c *Controller) frame(seconds float64) (int64, error) {
	rate := float64(c.source.Rate())
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 || seconds > float64(c.source.Frames())/rate {
		return 0, invalid("position must be finite and within the source duration")
	}
	return int64(math.Round(seconds * rate)), nil
}

func (c *Controller) load(ctx context.Context, path string, output OutputSettings) error {
	var source *audio.PlaybackSource
	var err error
	kind := "wav"
	switch strings.ToLower(filepath.Ext(path)) {
	case ".aup3", ".aup4":
		kind = "project"
		source, err = c.projects.LoadPlayback(ctx, path)
	case ".wav":
		source, err = c.audio.LoadPlaybackWAV(ctx, path)
	default:
		return invalid("playback input must be WAV, AUP3, or AUP4")
	}
	if err != nil {
		return err
	}
	if output.OutputDeviceID == "" && len(output.OutputChannels) > 0 {
		device, err := ResolveOutput(c.discover(), "")
		if err != nil {
			return err
		}
		output.OutputDeviceID = device.ID
	}
	selected := interval{0, source.Frames()}
	next, err := c.makePlayer(ctx, source, selected, false, output)
	if err != nil {
		return err
	}
	if c.player != nil {
		c.player.close()
	}
	c.player, c.source, c.output = next, source, OutputSettings{OutputDeviceID: output.OutputDeviceID, OutputChannels: slices.Clone(output.OutputChannels)}
	c.path, c.kind, c.mode = path, kind, "stopped"
	c.selection, c.loop, c.position = selected, nil, 0
	c.changed()
	return nil
}

func (c *Controller) makePlayer(ctx context.Context, source *audio.PlaybackSource, active interval, loop bool, output OutputSettings) (player, error) {
	var next player
	var err error
	if output.OutputDeviceID != "" {
		device, resolveErr := ResolveOutput(c.discover(), output.OutputDeviceID)
		if resolveErr != nil {
			return nil, resolveErr
		}
		if err := ValidateOutputChannels(device, output.OutputChannels, source.Channels()); err != nil {
			return nil, err
		}
		next, err = c.openOutput(ctx, source, active.first, active.last, device, output.OutputChannels)
	} else {
		var data []byte
		data, err = source.WAV(ctx, active.first, active.last)
		if err == nil {
			next, err = c.open(data)
		}
	}
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		next.close()
		return nil, err
	}
	next.loop(loop)
	return next, nil
}

func (c *Controller) replaceRange(ctx context.Context, selection interval, loop *interval) error {
	active := selection
	if loop != nil {
		active = *loop
	}
	next, err := c.makePlayer(ctx, c.source, active, loop != nil, c.output)
	if err != nil {
		return err
	}
	c.refresh()
	position := c.position
	if position < active.first || position >= active.last {
		position = active.first
	}
	next.seek(float64(position-active.first) / float64(c.source.Rate()))
	if c.mode == "playing" {
		c.player.pause()
		if !next.play() {
			next.close()
			if err := c.play(); err != nil {
				c.mode = "interrupted"
				c.changed()
			}
			return jobs.WithCode("playback_failed", errors.New("macOS could not play the requested range"))
		}
	}
	c.player.close()
	c.player, c.position, c.selection, c.loop = next, position, selection, loop
	if c.mode == "playing" {
		c.startedAt, c.startedFrame = time.Now(), position
	} else if c.mode == "completed" || c.mode == "interrupted" {
		c.mode = "paused"
	}
	c.changed()
	return nil
}

func (c *Controller) seek(frame int64) {
	active := c.active()
	c.player.seek(float64(frame-active.first) / float64(c.source.Rate()))
	c.position = frame
	if c.mode == "playing" {
		c.startedAt, c.startedFrame = time.Now(), frame
	}
}

func (c *Controller) play() error {
	if output, ok := c.player.(routedPlayer); ok {
		if err := output.Check(); err != nil {
			return err
		}
	}
	if !c.player.play() {
		return jobs.WithCode("playback_failed", errors.New("macOS could not start playback; check the available audio output device"))
	}
	c.mode = "playing"
	c.startedAt, c.startedFrame = time.Now(), c.position
	return nil
}
