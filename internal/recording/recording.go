// Package recording controls bounded headless input capture without opening Audacity.
package recording

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/asari194617/audacity-tools/internal/audio"
)

const (
	MaxDurationSeconds = 600
	MaxPCMBytes        = 128 << 20
	MaxInputChannels   = 32
	MinSampleRate      = 8000
	MaxSampleRate      = 192000
	noInputTimeout     = 5 * time.Second
)

type Device struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	InputChannels     int    `json:"input_channels"`
	NominalSampleRate int    `json:"nominal_sample_rate_hz"`
	Default           bool   `json:"default"`
}

type Inventory struct {
	Available            bool     `json:"available"`
	Reason               string   `json:"reason,omitempty"`
	MicrophonePermission string   `json:"microphone_permission"`
	Devices              []Device `json:"devices"`
}

type Settings struct {
	DeviceID             string  `json:"device_id,omitempty" jsonschema:"UID returned by audio-input discovery. Omit for the current default input device."`
	Channels             []int   `json:"channels,omitempty" jsonschema:"One or two distinct zero-based input channel indices, in output order. Defaults to [0]."`
	SampleRate           int     `json:"sample_rate_hz,omitempty" jsonschema:"Requested PCM sample rate. Defaults to the selected device nominal rate."`
	DurationSeconds      float64 `json:"duration_seconds" jsonschema:"Maximum captured duration in seconds. Paused time is excluded."`
	TimelineStartSeconds float64 `json:"timeline_start_seconds,omitempty" jsonschema:"Requested placement for a later project import. Does not pad the recorded WAV."`
	Output               string  `json:"output,omitempty" jsonschema:"New WAV path for start or capture. Omit for input monitoring."`
}

type Request struct {
	Action      string    `json:"action" jsonschema:"One of start, capture, monitor, pause, resume, stop, cancel or retry."`
	RecordingID string    `json:"recording_id,omitempty" jsonschema:"ID of the current recording, required for pause, resume, stop, cancel and retry."`
	Settings    *Settings `json:"settings,omitempty"`
	RetryOutput string    `json:"retry_output,omitempty" jsonschema:"New WAV path to use when retrying unsuccessful publication."`
}

type State struct {
	Status               string    `json:"status"`
	RecordingID          string    `json:"recording_id,omitempty"`
	DeviceID             string    `json:"device_id,omitempty"`
	SampleRate           int       `json:"sample_rate_hz,omitempty"`
	Channels             []int     `json:"channels,omitempty"`
	Frames               int64     `json:"frames"`
	CapturedSeconds      float64   `json:"captured_seconds"`
	TimelineStartSeconds float64   `json:"timeline_start_seconds"`
	Peak                 []float64 `json:"peak,omitempty" jsonschema:"Linear full-scale peak in the last input buffer per selected channel."`
	RMS                  []float64 `json:"rms,omitempty" jsonschema:"Linear full-scale RMS in the last input buffer per selected channel."`
	Monitoring           bool      `json:"monitoring,omitempty"`
	Output               string    `json:"output,omitempty"`
	Published            bool      `json:"published,omitempty"`
	Message              string    `json:"message,omitempty"`
}

// Source delivers interleaved PCM16 from an explicitly selected input device.
// Close must stop callbacks before returning; Pause and Resume retain the same
// stream and native device.
type Source interface {
	Pause() error
	Resume() error
	Close() error
}

type Backend interface {
	Discover() Inventory
	Open(context.Context, Device, int, func([]byte), func(error)) (Source, error)
}

type captureBuffer struct {
	mu            sync.Mutex
	inputChannels int
	channels      []int
	frames        int64
	maxFrames     int64
	lastInput     time.Time
	peak, rms     []float64
	data          []byte
	monitor       bool
	paused        bool
	failure       error
}

func (b *captureBuffer) consume(pcm []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.paused || b.frames >= b.maxFrames || b.failure != nil {
		return
	}
	frameBytes := b.inputChannels * 2
	if len(pcm)%frameBytes != 0 {
		b.failure = errors.New("input device returned an incomplete PCM frame")
		return
	}
	count := int(min(int64(len(pcm)/frameBytes), b.maxFrames-b.frames))
	if count == 0 {
		return
	}
	b.lastInput = time.Now()
	clear(b.peak)
	clear(b.rms)
	for frame := 0; frame < count; frame++ {
		for index, channel := range b.channels {
			start := frame*frameBytes + channel*2
			sample := float64(int16(binary.LittleEndian.Uint16(pcm[start:]))) / 32768
			b.peak[index] = math.Max(b.peak[index], math.Abs(sample))
			b.rms[index] += sample * sample
			if !b.monitor {
				b.data = append(b.data, pcm[start:start+2]...)
			}
		}
	}
	for index := range b.rms {
		b.rms[index] = math.Sqrt(b.rms[index] / float64(count))
	}
	b.frames += int64(count)
}

func (b *captureBuffer) fail(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failure = err
}

func (b *captureBuffer) pause(paused bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.paused = paused
	b.lastInput = time.Now()
	clear(b.peak)
	clear(b.rms)
}

type Manager struct {
	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	engine  *audio.Engine
	backend Backend
	source  Source
	buffer  *captureBuffer
	output  *audio.RecordingOutput
	state   State
	started time.Time
}

func New(ctx context.Context, engine *audio.Engine, backend Backend) *Manager {
	lifetime, cancel := context.WithCancel(ctx)
	manager := &Manager{engine: engine, backend: backend, ctx: lifetime, cancel: cancel, state: State{Status: "idle"}}
	return manager
}

func (m *Manager) Close() {
	m.cancel()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.buffer != nil {
		m.discardLocked()
		m.state.Status = "canceled"
	}
}

func (m *Manager) Status() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

func (m *Manager) statusLocked() State {
	state := m.state
	state.Channels = slices.Clone(state.Channels)
	state.Peak, state.RMS = slices.Clone(state.Peak), slices.Clone(state.RMS)
	if b := m.buffer; b != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		state.Frames = b.frames
		state.CapturedSeconds = float64(b.frames) / float64(state.SampleRate)
		state.Peak, state.RMS = slices.Clone(b.peak), slices.Clone(b.rms)
	}
	return state
}

func (m *Manager) discardLocked() {
	if m.source != nil {
		_ = m.source.Close()
		m.source = nil
	}
	if m.output != nil {
		m.output.Close()
		m.output = nil
	}
	if m.buffer != nil {
		m.state = m.statusLocked()
		m.buffer = nil
	}
}

func (m *Manager) applyLocked(ctx context.Context, request Request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := m.ctx.Err(); err != nil {
		return err
	}
	if request.Action == "start" || request.Action == "capture" || request.Action == "monitor" {
		if request.Settings == nil || request.RecordingID != "" || request.RetryOutput != "" {
			return errors.New("start, capture and monitor require settings only")
		}
		return m.startLocked(ctx, *request.Settings, request.Action == "monitor", request.Action == "capture")
	}
	if request.RecordingID == "" || request.RecordingID != m.state.RecordingID {
		return errors.New("recording_id does not match current recording; refresh status")
	}
	if request.Settings != nil || (request.Action != "retry" && request.RetryOutput != "") {
		return errors.New("settings are only accepted by start, capture and monitor; retry_output is only accepted by retry")
	}
	switch request.Action {
	case "pause":
		if m.state.Status != "recording" && m.state.Status != "monitoring" {
			return errors.New("only active capture can be paused")
		}
		if err := m.source.Pause(); err != nil {
			return err
		}
		m.buffer.pause(true)
		m.state.Status = "paused"
	case "resume":
		if m.state.Status != "paused" {
			return errors.New("only paused capture can be resumed")
		}
		m.buffer.pause(false)
		if err := m.source.Resume(); err != nil {
			m.buffer.pause(true)
			return err
		}
		m.state.Status = m.activeStatus()
	case "stop":
		if m.state.Published || m.state.Status == "completed" {
			return nil
		}
		if m.source == nil && m.state.Status != "ready" {
			return errors.New("there is no active recording to stop")
		}
		return m.finishLocked(ctx)
	case "cancel":
		if m.state.Published || m.state.Status == "completed" {
			return errors.New("completed capture cannot be canceled")
		}
		m.discardLocked()
		m.state.Status, m.state.Message = "canceled", ""
	case "retry":
		if m.state.Status != "ready" {
			return errors.New("no captured recording is awaiting publication")
		}
		if request.RetryOutput != "" {
			output, err := m.engine.PrepareRecordingOutput(request.RetryOutput)
			if err != nil {
				return err
			}
			m.output.Close()
			m.output, m.state.Output = output, request.RetryOutput
		}
		return m.finishLocked(ctx)
	default:
		return errors.New("unknown recording action")
	}
	return nil
}

func (m *Manager) Apply(ctx context.Context, request Request) (State, error) {
	m.mu.Lock()
	err := m.applyLocked(ctx, request)
	state := m.statusLocked()
	m.mu.Unlock()
	if err != nil || request.Action != "capture" {
		return state, err
	}
	return m.wait(ctx, state.RecordingID)
}

func (m *Manager) wait(ctx context.Context, id string) (State, error) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		state := m.Status()
		if state.RecordingID != id {
			return state, errors.New("recording was replaced")
		}
		switch state.Status {
		case "completed":
			return state, nil
		case "canceled":
			if err := ctx.Err(); err != nil {
				return state, err
			}
			return state, errors.New("capture canceled")
		case "failed", "ready":
			return state, errors.New("capture did not publish: " + state.Message)
		}
		select {
		case <-ctx.Done():
			m.mu.Lock()
			if m.state.RecordingID == id && !m.state.Published {
				m.discardLocked()
				m.state.Status = "canceled"
			}
			state = m.statusLocked()
			m.mu.Unlock()
			if state.Published {
				return state, nil
			}
			return state, ctx.Err()
		case <-m.ctx.Done():
			return m.Status(), m.ctx.Err()
		case <-ticker.C:
		}
	}
}

func (m *Manager) activeStatus() string {
	if m.state.Monitoring {
		return "monitoring"
	}
	return "recording"
}

func (m *Manager) startLocked(ctx context.Context, settings Settings, monitor, synchronous bool) error {
	if m.source != nil || m.buffer != nil {
		return errors.New("finish or cancel the current recording first")
	}
	if !finite(settings.DurationSeconds) || settings.DurationSeconds <= 0 || settings.DurationSeconds > MaxDurationSeconds ||
		!finite(settings.TimelineStartSeconds) || settings.TimelineStartSeconds < 0 {
		return fmt.Errorf("duration_seconds must be in (0, %d] and timeline_start_seconds must be finite and nonnegative", MaxDurationSeconds)
	}
	if monitor != (settings.Output == "") {
		return errors.New("recording requires output; monitoring must not specify output")
	}
	device, rate, channels, err := resolveInput(m.backend.Discover(), settings)
	if err != nil {
		return err
	}
	frames := int64(math.Round(settings.DurationSeconds * float64(rate)))
	if frames < 1 || (!monitor && frames*int64(2*len(channels)) > MaxPCMBytes) {
		return errors.New("duration must contain at least one sample and recording must not exceed 128 MiB of PCM")
	}
	var output *audio.RecordingOutput
	if !monitor {
		var err error
		output, err = m.engine.PrepareRecordingOutput(settings.Output)
		if err != nil {
			return err
		}
	}
	buffer := &captureBuffer{inputChannels: device.InputChannels, channels: channels, maxFrames: frames, lastInput: time.Now(), peak: make([]float64, len(channels)), rms: make([]float64, len(channels)), monitor: monitor}
	if !monitor {
		buffer.data = make([]byte, 0, int(frames)*len(channels)*2)
	}
	// Tie device initialization to both the explicit call and the session.
	openCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.ctx, cancel)
	source, err := m.backend.Open(openCtx, device, rate, buffer.consume, buffer.fail)
	stop()
	cancel()
	if err != nil {
		if output != nil {
			output.Close()
		}
		return err
	}
	if ctx.Err() != nil || m.ctx.Err() != nil {
		_ = source.Close()
		if output != nil {
			output.Close()
		}
		return errors.New("recording start canceled")
	}
	m.source, m.buffer, m.output = source, buffer, output
	m.started = time.Now()
	m.state = State{RecordingID: rand.Text(), DeviceID: device.ID, SampleRate: rate, Channels: channels, TimelineStartSeconds: settings.TimelineStartSeconds, Monitoring: monitor, Output: settings.Output}
	m.state.Status = m.activeStatus()
	captureCtx := m.ctx
	if synchronous {
		captureCtx = ctx
	}
	go m.watch(captureCtx, m.state.RecordingID)
	return nil
}

func (m *Manager) watch(ctx context.Context, id string) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			m.mu.Lock()
			if m.state.RecordingID == id && m.buffer != nil {
				m.discardLocked()
				m.state.Status = "canceled"
			}
			m.mu.Unlock()
			return
		case <-m.ctx.Done():
			m.mu.Lock()
			if m.state.RecordingID == id && m.buffer != nil {
				m.discardLocked()
				m.state.Status = "canceled"
			}
			m.mu.Unlock()
			return
		case <-ticker.C:
			m.mu.Lock()
			keepWatching := m.watchLocked(ctx, id)
			m.mu.Unlock()
			if !keepWatching {
				return
			}
		}
	}
}

func (m *Manager) watchLocked(ctx context.Context, id string) bool {
	if m.state.RecordingID != id || m.source == nil {
		return false
	}
	b := m.buffer
	b.mu.Lock()
	failure, frames, lastInput := b.failure, b.frames, b.lastInput
	b.mu.Unlock()
	if failure == nil && m.state.Status != "paused" && time.Since(lastInput) > noInputTimeout {
		failure = errors.New("input device stopped delivering samples; check microphone permission and device connection")
	}
	if failure != nil || time.Since(m.started) > 30*time.Minute {
		if failure == nil {
			failure = errors.New("capture exceeded the 30-minute session limit")
		}
		m.discardLocked()
		m.state.Status, m.state.Message = "failed", failure.Error()
		return false
	}
	if frames >= b.maxFrames {
		_ = m.finishLocked(ctx)
		return false
	}
	return true
}

func (m *Manager) finishLocked(ctx context.Context) error {
	if m.source != nil {
		err := m.source.Close()
		m.source = nil
		if err != nil {
			m.discardLocked()
			m.state.Status, m.state.Message = "failed", err.Error()
			return err
		}
	}
	b := m.buffer
	b.mu.Lock()
	failure, frames, data := b.failure, b.frames, b.data
	b.mu.Unlock()
	if failure != nil || frames == 0 {
		if failure == nil {
			failure = errors.New("input device provided no samples")
		}
		m.discardLocked()
		m.state.Status, m.state.Message = "failed", failure.Error()
		return failure
	}
	m.state = m.statusLocked()
	if m.state.Monitoring {
		m.discardLocked()
		m.state.Status = "completed"
		return nil
	}
	publishCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.ctx, cancel)
	defer cancel()
	defer stop()
	if err := m.output.Publish(publishCtx, m.state.SampleRate, len(m.state.Channels), data); err != nil {
		m.state.Status, m.state.Message = "ready", err.Error()
		return err
	}
	m.discardLocked()
	m.state.Status, m.state.Message, m.state.Published = "completed", "", true
	return nil
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func resolveInput(inventory Inventory, settings Settings) (Device, int, []int, error) {
	if !inventory.Available {
		return Device{}, 0, nil, errors.New(inventory.Reason)
	}
	index := slices.IndexFunc(inventory.Devices, func(device Device) bool {
		return (settings.DeviceID == "" && device.Default) || (settings.DeviceID != "" && device.ID == settings.DeviceID)
	})
	if index < 0 {
		return Device{}, 0, nil, errors.New("requested input device is unavailable; list input devices")
	}
	device := inventory.Devices[index]
	if device.InputChannels < 1 || device.InputChannels > MaxInputChannels {
		return Device{}, 0, nil, errors.New("unsupported input device channel count")
	}
	channels := slices.Clone(settings.Channels)
	if len(channels) == 0 {
		channels = []int{0}
	}
	if len(channels) > 2 || (len(channels) == 2 && channels[0] == channels[1]) {
		return Device{}, 0, nil, errors.New("select one or two distinct input channels")
	}
	for _, channel := range channels {
		if channel < 0 || channel >= device.InputChannels {
			return Device{}, 0, nil, errors.New("selected input channel is unavailable")
		}
	}
	rate := settings.SampleRate
	if rate == 0 {
		rate = device.NominalSampleRate
	}
	if rate < MinSampleRate || rate > MaxSampleRate {
		return Device{}, 0, nil, errors.New("sample_rate_hz must be between 8000 and 192000")
	}
	return device, rate, channels, nil
}
