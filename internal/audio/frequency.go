package audio

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"

	"github.com/asari194617/audacity-tools/internal/batchrun"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

const (
	MaxFrequencyTargets           = 64
	MaxFrequencyWindowFrames      = 65536
	MaxFrequencyWindows           = 64
	MaxFrequencyWindowResults     = 4096
	MaxFrequencySampleEvaluations = 1 << 24
)

type FrequencyRequest struct {
	Path                string               `json:"path" jsonschema:"Absolute path to the signal WAV."`
	FrequenciesHz       []float64            `json:"frequencies_hz" jsonschema:"1–64 distinct frequencies in Hz, from DC through Nyquist."`
	Channels            []int                `json:"channels,omitempty" jsonschema:"Distinct zero-based WAV channel indices. Omit or supply an empty array to measure all channels."`
	StartFrame          int64                `json:"start_frame,omitempty" jsonschema:"First signal frame, inclusive. Defaults to 0."`
	FrameCount          int                  `json:"frame_count" jsonschema:"Exact length of each window in source frames, 2–65536."`
	Window              string               `json:"window,omitempty" jsonschema:"Periodic hann (default) or rectangular."`
	RemoveMean          bool                 `json:"remove_mean,omitempty" jsonschema:"Subtract each channel's sample mean in each window before windowing."`
	WindowCount         *int                 `json:"window_count,omitempty" jsonschema:"Number of full windows to measure, 1–64 (default 1)."`
	HopFrames           *int64               `json:"hop_frames,omitempty" jsonschema:"Positive spacing between successive window starts. Defaults to frame_count."`
	ReferencePath       string               `json:"reference_path,omitempty" jsonschema:"Absolute path to an output-off WAV at the signal WAV's sample rate. Uses the same channels, window length and hop."`
	ReferenceStartFrame int64                `json:"reference_start_frame,omitempty" jsonschema:"First reference frame, inclusive. Defaults to 0."`
	Thresholds          *FrequencyThresholds `json:"thresholds,omitempty" jsonschema:"Optional limits that add quality reasons to the result."`
}

type FrequencyThresholds struct {
	MinSignalToBackgroundDB   *float64 `json:"min_signal_to_background_db,omitempty" jsonschema:"Flag signal windows below this ratio in dB when the reference amplitude is positive."`
	MaxClippedSamples         *int64   `json:"max_clipped_samples,omitempty" jsonschema:"Flag signal windows with more than this many samples at or above full scale."`
	MaxRelativeAmplitudeRange *float64 `json:"max_relative_amplitude_range,omitempty" jsonschema:"Flag measurements whose (maximum minus minimum) divided by mean amplitude exceeds this fraction."`
}

type FrequencyWindowLevel struct {
	StartFrame     int64   `json:"start_frame" jsonschema:"First source frame, inclusive."`
	EndFrame       int64   `json:"end_frame" jsonschema:"End source frame, exclusive."`
	Amplitude      float64 `json:"amplitude" jsonschema:"Window-corrected peak amplitude in linear full-scale units."`
	ClippedSamples int64   `json:"clipped_samples" jsonschema:"Count of raw samples with absolute value at least 1 in this channel and window."`
}

type FrequencyWindow struct {
	FrequencyWindowLevel
	Reference            *FrequencyWindowLevel `json:"reference" jsonschema:"Matched reference window or null when no reference was supplied."`
	ReferenceStatus      string                `json:"reference_status" jsonschema:"missing when no reference was supplied, silent when its measured amplitude is zero, or measured when its amplitude is positive."`
	SignalToBackgroundDB *float64              `json:"signal_to_background_db" jsonschema:"20 log10 of the amplitude ratio, or null when either amplitude is zero or the reference is missing."`
	QualityReasons       []string              `json:"quality_reasons" jsonschema:"Threshold failures for this signal window."`
}

type FrequencyMeasurement struct {
	SampleRate             int               `json:"sample_rate" jsonschema:"Signal and reference sample rate in Hz."`
	Channel                int               `json:"channel" jsonschema:"Zero-based WAV channel index."`
	FrequencyHz            float64           `json:"frequency_hz"`
	MeanAmplitude          float64           `json:"mean_amplitude"`
	MinAmplitude           float64           `json:"min_amplitude"`
	MaxAmplitude           float64           `json:"max_amplitude"`
	RelativeAmplitudeRange float64           `json:"relative_amplitude_range" jsonschema:"(Maximum minus minimum) divided by mean amplitude, or 0 when all windows are silent at this frequency."`
	QualityReasons         []string          `json:"quality_reasons" jsonschema:"Distinct threshold failures across the windows, including any range failure for this measurement."`
	Windows                []FrequencyWindow `json:"windows"`
}

type FrequencyResult struct {
	FrameCount   int                    `json:"frame_count"`
	HopFrames    int64                  `json:"hop_frames"`
	Window       string                 `json:"window"`
	RemoveMean   bool                   `json:"remove_mean"`
	Measurements []FrequencyMeasurement `json:"measurements"`
}

// MeasureFrequencyWAV reads exact frame windows in a signal and optional reference WAV.
func (e *Engine) MeasureFrequencyWAV(ctx context.Context, req FrequencyRequest) (FrequencyResult, error) {
	plan, err := planFrequencyWindows(req)
	if err != nil {
		return FrequencyResult{}, jobs.WithCode(jobs.InvalidJob, err)
	}
	return batchrun.WithSlot(ctx, e.slots, func(ctx context.Context) (FrequencyResult, error) {
		ctx, cancel := context.WithTimeout(ctx, e.jobTimeout)
		defer cancel()
		signal, signalWave, err := e.openWAV(ctx, req.Path)
		if err != nil {
			return FrequencyResult{}, err
		}
		defer signal.Close()
		channels := req.Channels
		if len(channels) == 0 {
			channels = make([]int, signalWave.channels)
			for i := range channels {
				channels[i] = i
			}
		}
		if err := plan.validateSource("signal", signalWave, req.StartFrame, channels, req.FrequenciesHz); err != nil {
			return FrequencyResult{}, jobs.WithCode(jobs.InvalidJob, err)
		}
		files := 1
		if req.ReferencePath != "" {
			files++
		}
		results := plan.count * len(channels) * len(req.FrequenciesHz)
		if results > MaxFrequencyWindowResults {
			return FrequencyResult{}, jobs.WithCode(jobs.InvalidJob, fmt.Errorf("at most %d channel-frequency window results are supported", MaxFrequencyWindowResults))
		}
		if results*plan.frames*files > MaxFrequencySampleEvaluations {
			return FrequencyResult{}, jobs.WithCode(jobs.InvalidJob, fmt.Errorf("request exceeds %d frequency sample evaluations", MaxFrequencySampleEvaluations))
		}
		var reference *os.File
		var referenceWave wave
		if req.ReferencePath != "" {
			reference, referenceWave, err = e.openWAV(ctx, req.ReferencePath)
			if err != nil {
				return FrequencyResult{}, fmt.Errorf("reference WAV: %w", err)
			}
			defer reference.Close()
			if referenceWave.rate != signalWave.rate {
				return FrequencyResult{}, jobs.WithCode(jobs.InvalidJob, errors.New("reference WAV must have the signal WAV's sample rate"))
			}
			if err := plan.validateSource("reference", referenceWave, req.ReferenceStartFrame, channels, req.FrequenciesHz); err != nil {
				return FrequencyResult{}, jobs.WithCode(jobs.InvalidJob, err)
			}
		}
		return measureFrequencyWindows(ctx, req, plan, channels, signal, signalWave, reference, referenceWave)
	})
}

type frequencyWindowPlan struct {
	frames int
	count  int
	hop    int64
	window string
}

func planFrequencyWindows(req FrequencyRequest) (frequencyWindowPlan, error) {
	plan := frequencyWindowPlan{frames: req.FrameCount, count: 1, hop: int64(req.FrameCount), window: req.Window}
	if req.Path == "" {
		return plan, errors.New("path is required")
	}
	if len(req.FrequenciesHz) == 0 || len(req.FrequenciesHz) > MaxFrequencyTargets {
		return plan, fmt.Errorf("frequencies_hz requires between 1 and %d values", MaxFrequencyTargets)
	}
	for i, hz := range req.FrequenciesHz {
		if !finite(hz) || hz < 0 || slices.Contains(req.FrequenciesHz[:i], hz) {
			return plan, errors.New("frequencies_hz must contain distinct, finite, nonnegative values")
		}
	}
	if len(req.Channels) > maxWaveChannels {
		return plan, fmt.Errorf("channels accepts at most %d indices", maxWaveChannels)
	}
	for i, c := range req.Channels {
		if c < 0 || c >= maxWaveChannels || slices.Contains(req.Channels[:i], c) {
			return plan, errors.New("channels must contain distinct, valid zero-based indices")
		}
	}
	if plan.frames < 2 || plan.frames > MaxFrequencyWindowFrames {
		return plan, fmt.Errorf("frame_count must be between 2 and %d", MaxFrequencyWindowFrames)
	}
	if req.WindowCount != nil {
		plan.count = *req.WindowCount
	}
	if plan.count < 1 || plan.count > MaxFrequencyWindows {
		return plan, fmt.Errorf("window_count must be between 1 and %d", MaxFrequencyWindows)
	}
	if req.HopFrames != nil {
		plan.hop = *req.HopFrames
	}
	if plan.hop < 1 {
		return plan, errors.New("hop_frames must be positive")
	}
	if req.StartFrame < 0 || req.ReferenceStartFrame < 0 {
		return plan, errors.New("start_frame and reference_start_frame must be nonnegative")
	}
	if req.ReferencePath == "" && req.ReferenceStartFrame != 0 {
		return plan, errors.New("reference_start_frame requires reference_path")
	}
	if plan.window == "" {
		plan.window = "hann"
	}
	if plan.window != "hann" && plan.window != "rectangular" {
		return plan, errors.New("window must be hann or rectangular")
	}
	return plan, validateFrequencyThresholds(req.Thresholds)
}

func validateFrequencyThresholds(t *FrequencyThresholds) error {
	if t == nil {
		return nil
	}
	if dB := t.MinSignalToBackgroundDB; dB != nil && !finite(*dB) {
		return errors.New("min_signal_to_background_db must be finite")
	}
	if clipped := t.MaxClippedSamples; clipped != nil && *clipped < 0 {
		return errors.New("max_clipped_samples must be nonnegative")
	}
	if spread := t.MaxRelativeAmplitudeRange; spread != nil && (!finite(*spread) || *spread < 0) {
		return errors.New("max_relative_amplitude_range must be finite and nonnegative")
	}
	return nil
}

func (plan frequencyWindowPlan) validateSource(label string, w wave, start int64, channels []int, frequencies []float64) error {
	// Check available space before multiplying by the hop, which can be any positive int64.
	remaining := w.frames() - start
	if remaining < int64(plan.frames) || int64(plan.count-1) > (remaining-int64(plan.frames))/plan.hop {
		return fmt.Errorf("%s windows exceed the WAV frame count", label)
	}
	for _, channel := range channels {
		if channel >= w.channels {
			return fmt.Errorf("channel %d is outside the %s WAV's %d channels", channel, label, w.channels)
		}
	}
	for _, hz := range frequencies {
		if hz > float64(w.rate)/2 {
			return fmt.Errorf("frequency %g Hz exceeds the %s WAV's Nyquist frequency", hz, label)
		}
	}
	return nil
}

func measureFrequencyWindows(ctx context.Context, req FrequencyRequest, plan frequencyWindowPlan, channels []int, signal *os.File, signalWave wave, reference *os.File, referenceWave wave) (FrequencyResult, error) {
	result := FrequencyResult{
		FrameCount: plan.frames, HopFrames: plan.hop, Window: plan.window, RemoveMean: req.RemoveMean,
		Measurements: make([]FrequencyMeasurement, 0, len(channels)*len(req.FrequenciesHz)),
	}
	for _, channel := range channels {
		for _, hz := range req.FrequenciesHz {
			result.Measurements = append(result.Measurements, FrequencyMeasurement{
				SampleRate: signalWave.rate, Channel: channel, FrequencyHz: hz,
				QualityReasons: []string{}, Windows: make([]FrequencyWindow, 0, plan.count),
			})
		}
	}
	weights, gain := spectrumWeights(plan.window, plan.frames)
	maxChannels := max(signalWave.channels, referenceWave.channels)
	maxFrameBytes := max(signalWave.frameBytes(), referenceWave.frameBytes())
	scan := frequencyScan{
		raw: make([]byte, plan.frames*maxFrameBytes), samples: make([]float64, plan.frames*maxChannels),
		weighted: make([]float64, plan.frames*len(channels)), weights: weights, gain: gain,
		channels: channels, frequencies: req.FrequenciesHz, removeMean: req.RemoveMean,
	}
	signalLevels := make([]FrequencyWindowLevel, len(result.Measurements))
	referenceLevels := make([]FrequencyWindowLevel, len(result.Measurements))
	for i := range plan.count {
		offset := int64(i) * plan.hop
		if err := scan.read(ctx, signal, signalWave, req.StartFrame+offset, signalLevels); err != nil {
			return FrequencyResult{}, err
		}
		if reference != nil {
			if err := scan.read(ctx, reference, referenceWave, req.ReferenceStartFrame+offset, referenceLevels); err != nil {
				return FrequencyResult{}, fmt.Errorf("reference WAV: %w", err)
			}
		}
		for j := range result.Measurements {
			item := FrequencyWindow{FrequencyWindowLevel: signalLevels[j], ReferenceStatus: "missing", QualityReasons: []string{}}
			if reference != nil {
				background := referenceLevels[j]
				item.compareReference(background)
			}
			item.checkThresholds(req.Thresholds)
			m := &result.Measurements[j]
			m.Windows = append(m.Windows, item)
		}
	}
	for i := range result.Measurements {
		result.Measurements[i].summarize(req.Thresholds)
	}
	if err := ctx.Err(); err != nil {
		return FrequencyResult{}, err
	}
	return result, nil
}

type frequencyScan struct {
	raw         []byte
	samples     []float64
	weighted    []float64
	weights     []float64
	gain        float64
	channels    []int
	frequencies []float64
	removeMean  bool
}

func (s frequencyScan) read(ctx context.Context, file *os.File, w wave, start int64, levels []FrequencyWindowLevel) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	frames := len(s.weights)
	block := s.raw[:frames*w.frameBytes()]
	samples := s.samples[:frames*w.channels]
	if _, err := file.ReadAt(block, w.dataOffset+start*int64(w.frameBytes())); err != nil {
		return jobs.WithCode(jobs.InputUnreadable, wavReadWriteError(err))
	}
	if err := decodeSamples(block, samples, w); err != nil {
		return jobs.WithCode(jobs.InvalidWAV, err)
	}
	var clipped [maxWaveChannels]int64
	for i, channel := range s.channels {
		var mean float64
		for frame := range frames {
			x := samples[frame*w.channels+channel]
			if math.Abs(x) >= 1 {
				clipped[i]++
			}
			mean += x
		}
		mean /= float64(frames)
		if !s.removeMean {
			mean = 0
		}
		for frame, weight := range s.weights {
			s.weighted[frame*len(s.channels)+i] = (samples[frame*w.channels+channel] - mean) * weight
		}
	}
	for j, hz := range s.frequencies {
		angular := 2 * math.Pi * hz / float64(w.rate)
		scale := 1 / s.gain
		if hz > 0 && hz < float64(w.rate)/2 {
			scale *= 2
		}
		var real, imag [maxWaveChannels]float64
		for frame := range frames {
			if frame%scanBlockFrames == 0 && ctx.Err() != nil {
				return ctx.Err()
			}
			sin, cos := math.Sincos(angular * float64(frame))
			for i := range s.channels {
				x := s.weighted[frame*len(s.channels)+i]
				real[i] += x * cos
				imag[i] += x * sin
			}
		}
		for i := range s.channels {
			levels[i*len(s.frequencies)+j] = FrequencyWindowLevel{
				StartFrame: start, EndFrame: start + int64(frames),
				Amplitude: math.Hypot(real[i], imag[i]) * scale, ClippedSamples: clipped[i],
			}
		}
	}
	return nil
}

func (w *FrequencyWindow) compareReference(background FrequencyWindowLevel) {
	w.Reference = &background
	w.ReferenceStatus = "silent"
	if background.Amplitude > 0 {
		w.ReferenceStatus = "measured"
		if w.Amplitude > 0 {
			dB := 20 * (math.Log10(w.Amplitude) - math.Log10(background.Amplitude))
			w.SignalToBackgroundDB = &dB
		}
	}
}

func (w *FrequencyWindow) checkThresholds(t *FrequencyThresholds) {
	if t == nil {
		return
	}
	if minimum := t.MinSignalToBackgroundDB; minimum != nil && w.ReferenceStatus == "measured" {
		if w.SignalToBackgroundDB == nil || *w.SignalToBackgroundDB < *minimum {
			w.QualityReasons = append(w.QualityReasons, "signal_to_background_below_minimum")
		}
	}
	if maximum := t.MaxClippedSamples; maximum != nil && w.ClippedSamples > *maximum {
		w.QualityReasons = append(w.QualityReasons, "clipped_samples_above_maximum")
	}
}

func (m *FrequencyMeasurement) summarize(t *FrequencyThresholds) {
	m.MinAmplitude = m.Windows[0].Amplitude
	for _, w := range m.Windows {
		m.MinAmplitude = min(m.MinAmplitude, w.Amplitude)
		m.MaxAmplitude = max(m.MaxAmplitude, w.Amplitude)
		m.MeanAmplitude += w.Amplitude
		for _, reason := range w.QualityReasons {
			if !slices.Contains(m.QualityReasons, reason) {
				m.QualityReasons = append(m.QualityReasons, reason)
			}
		}
	}
	m.MeanAmplitude /= float64(len(m.Windows))
	if m.MeanAmplitude > 0 {
		m.RelativeAmplitudeRange = (m.MaxAmplitude - m.MinAmplitude) / m.MeanAmplitude
	}
	if t != nil && t.MaxRelativeAmplitudeRange != nil && m.RelativeAmplitudeRange > *t.MaxRelativeAmplitudeRange {
		m.QualityReasons = append(m.QualityReasons, "relative_amplitude_range_above_maximum")
	}
}
