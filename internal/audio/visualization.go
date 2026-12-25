package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/cmplx"
	"os"

	"github.com/asari194617/audacity-tools/internal/batchrun"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

const (
	DefaultWaveformBins       = 256
	MaxWaveformBins           = 1024
	DefaultSpectrogramFFTSize = 1024
	MinSpectrogramFFTSize     = 64
	MaxSpectrogramFFTSize     = 4096
	MaxSpectrogramHopFrames   = 65536
	DefaultSpectrogramWindows = 8
	MaxSpectrogramWindows     = 128
	// Always allow at least one maximum-size FFT window for every channel.
	MaxSpectrogramValues = (MaxSpectrogramFFTSize/2 + 1) * maxWaveChannels
)

// VisualizationRangeRequest selects a half-open interval on the decoded audio timeline.
type VisualizationRangeRequest struct {
	Path         string   `json:"path" jsonschema:"Absolute path to an existing WAV or supported compressed audio file."`
	StartSeconds *float64 `json:"start_seconds,omitempty" jsonschema:"Start on the source timeline in seconds, rounded to the nearest sample frame. Defaults to the start of the file."`
	EndSeconds   *float64 `json:"end_seconds,omitempty" jsonschema:"Exclusive end on the source timeline in seconds, rounded to the nearest sample frame. Defaults to the end of the file."`
}

type VisualizationRange struct {
	StartFrame  int64 `json:"start_frame" jsonschema:"First selected frame (inclusive)."`
	EndFrame    int64 `json:"end_frame" jsonschema:"Last selected frame boundary (exclusive)."`
	TotalFrames int64 `json:"total_frames" jsonschema:"Number of decoded sample frames in the source."`
	SampleRate  int   `json:"sample_rate" jsonschema:"Sample rate in Hz."`
	Channels    int   `json:"channels"`
}

type WaveformRequest struct {
	VisualizationRangeRequest
	Bins *int `json:"bins,omitempty" jsonschema:"Desired number of time bins (1–1024, default 256). Short ranges use at most one bin per sample frame."`
}

type WaveformPeak struct {
	Min float64 `json:"min" jsonschema:"Lowest sample value, in signed linear full-scale units."`
	Max float64 `json:"max" jsonschema:"Highest sample value, in signed linear full-scale units."`
}

type WaveformBin struct {
	StartFrame int64          `json:"start_frame"`
	EndFrame   int64          `json:"end_frame"`
	PerChannel []WaveformPeak `json:"per_channel" jsonschema:"Minimum and maximum samples, in interleaved decoded channel order."`
}

type WaveformResult struct {
	VisualizationRange
	Bins []WaveformBin `json:"bins" jsonschema:"Adjacent, nonempty time bins in chronological order."`
}

type SpectrogramRequest struct {
	VisualizationRangeRequest
	FFTSize      *int   `json:"fft_size,omitempty" jsonschema:"FFT size in sample frames, a power of two between 64 and 4096 (default 1024)."`
	HopFrames    *int   `json:"hop_frames,omitempty" jsonschema:"Spacing between successive FFT window starts in sample frames, 1–65536 (default half the FFT size)."`
	Window       string `json:"window,omitempty" jsonschema:"Window function: hann (periodic Hann, default) or rectangular."`
	WindowOffset int64  `json:"window_offset,omitempty" jsonschema:"Zero-based index of the first requested window in the selected range, for pagination."`
	MaxWindows   *int   `json:"max_windows,omitempty" jsonschema:"Maximum number of time windows in this page (1–128, default 8). The returned page may be smaller to respect the spectral value limit."`
}

type SpectrogramWindow struct {
	StartFrame int64       `json:"start_frame"`
	EndFrame   int64       `json:"end_frame" jsonschema:"Exclusive end of actual source data in this window; the remaining FFT input is zero-padded."`
	PerChannel [][]float64 `json:"per_channel" jsonschema:"One-sided linear amplitude spectra, in decoded channel order; each spectrum is ordered from DC to Nyquist."`
}

type SpectrogramResult struct {
	VisualizationRange
	FFTSize          int                 `json:"fft_size"`
	HopFrames        int                 `json:"hop_frames"`
	Window           string              `json:"window"`
	BinWidthHz       float64             `json:"bin_width_hz" jsonschema:"Frequency of bin k is k times this value, in Hz."`
	WindowOffset     int64               `json:"window_offset"`
	TotalWindows     int64               `json:"total_windows"`
	NextWindowOffset *int64              `json:"next_window_offset" jsonschema:"Offset for the next page, or null at the end of the range."`
	Windows          []SpectrogramWindow `json:"windows"`
}

func visualizationScan[T any](ctx context.Context, e *Engine, req VisualizationRangeRequest, scan func(context.Context, *os.File, wave, VisualizationRange) (T, error)) (T, error) {
	return batchrun.WithSlot(ctx, e.slots, func(ctx context.Context) (T, error) {
		var empty T
		ctx, cancel := context.WithTimeout(ctx, e.jobTimeout)
		defer cancel()
		file, w, closeInput, err := e.openAudio(ctx, req.Path)
		if err != nil {
			return empty, err
		}
		defer closeInput()
		start, end, err := frameRange(w, Job{StartSeconds: req.StartSeconds, EndSeconds: req.EndSeconds})
		if err != nil {
			return empty, jobs.WithCode(jobs.InvalidJob, err)
		}
		selected := VisualizationRange{StartFrame: start, EndFrame: end, TotalFrames: w.frames(), SampleRate: w.rate, Channels: w.channels}
		return scan(ctx, file, w, selected)
	})
}

func boundedVisualInt(value *int, field string, fallback, lower, upper int) (int, error) {
	if value == nil {
		return fallback, nil
	}
	if *value < lower || *value > upper {
		return 0, jobs.WithCode(jobs.InvalidJob, fmt.Errorf("%s must be between %d and %d", field, lower, upper))
	}
	return *value, nil
}

// WaveformWAV is the original name for Waveform.
func (e *Engine) WaveformWAV(ctx context.Context, req WaveformRequest) (WaveformResult, error) {
	return e.Waveform(ctx, req)
}

// Waveform reduces the selected data to signed peak envelopes without retaining audio samples.
func (e *Engine) Waveform(ctx context.Context, req WaveformRequest) (WaveformResult, error) {
	bins, err := boundedVisualInt(req.Bins, "bins", DefaultWaveformBins, 1, MaxWaveformBins)
	if err != nil {
		return WaveformResult{}, err
	}
	return visualizationScan(ctx, e, req.VisualizationRangeRequest, func(ctx context.Context, file *os.File, w wave, selected VisualizationRange) (WaveformResult, error) {
		frames := selected.EndFrame - selected.StartFrame
		bins := min(int64(bins), frames)
		result := WaveformResult{VisualizationRange: selected, Bins: make([]WaveformBin, bins)}
		for i := range bins {
			result.Bins[i] = WaveformBin{
				StartFrame: selected.StartFrame + i*frames/bins,
				EndFrame:   selected.StartFrame + (i+1)*frames/bins,
				PerChannel: make([]WaveformPeak, w.channels),
			}
		}
		var index int
		var section wave = w
		section.dataSize = frames * int64(w.frameBytes())
		data := io.NewSectionReader(file, w.dataOffset+selected.StartFrame*int64(w.frameBytes()), section.dataSize)
		err := scanSamples(ctx, data, section, func(_ wave, offset int64, samples []float64) error {
			offset += selected.StartFrame
			for len(samples) > 0 {
				if offset == result.Bins[index].EndFrame {
					index++
				}
				bin := &result.Bins[index]
				for channel, sample := range samples[:w.channels] {
					if offset == bin.StartFrame {
						bin.PerChannel[channel] = WaveformPeak{Min: sample, Max: sample}
					} else {
						peak := &bin.PerChannel[channel]
						peak.Min, peak.Max = min(peak.Min, sample), max(peak.Max, sample)
					}
				}
				samples = samples[w.channels:]
				offset++
			}
			return nil
		})
		if err != nil {
			return WaveformResult{}, err
		}
		return result, nil
	})
}

// SpectrogramWAV is the original name for Spectrogram.
func (e *Engine) SpectrogramWAV(ctx context.Context, req SpectrogramRequest) (SpectrogramResult, error) {
	return e.Spectrogram(ctx, req)
}

// Spectrogram returns one bounded page of one-sided, coherent-gain corrected FFT magnitude spectra.
func (e *Engine) Spectrogram(ctx context.Context, req SpectrogramRequest) (SpectrogramResult, error) {
	size, err := boundedVisualInt(req.FFTSize, "fft_size", DefaultSpectrogramFFTSize, MinSpectrogramFFTSize, MaxSpectrogramFFTSize)
	if err != nil {
		return SpectrogramResult{}, err
	}
	if size&(size-1) != 0 {
		return SpectrogramResult{}, jobs.WithCode(jobs.InvalidJob, errors.New("fft_size must be a power of two"))
	}
	hop, err := boundedVisualInt(req.HopFrames, "hop_frames", size/2, 1, MaxSpectrogramHopFrames)
	if err != nil {
		return SpectrogramResult{}, err
	}
	limit, err := boundedVisualInt(req.MaxWindows, "max_windows", DefaultSpectrogramWindows, 1, MaxSpectrogramWindows)
	if err != nil {
		return SpectrogramResult{}, err
	}
	window := req.Window
	if window == "" {
		window = "hann"
	}
	if window != "hann" && window != "rectangular" {
		return SpectrogramResult{}, jobs.WithCode(jobs.InvalidJob, errors.New("window must be hann or rectangular"))
	}
	if req.WindowOffset < 0 {
		return SpectrogramResult{}, jobs.WithCode(jobs.InvalidJob, errors.New("window_offset must be nonnegative"))
	}
	return visualizationScan(ctx, e, req.VisualizationRangeRequest, func(ctx context.Context, file *os.File, w wave, selected VisualizationRange) (SpectrogramResult, error) {
		total := 1 + (selected.EndFrame-selected.StartFrame-1)/int64(hop)
		if req.WindowOffset > total {
			return SpectrogramResult{}, jobs.WithCode(jobs.InvalidJob, errors.New("window_offset exceeds total_windows"))
		}
		count := min(int64(limit), total-req.WindowOffset, int64(MaxSpectrogramValues/(w.channels*(size/2+1))))
		result := SpectrogramResult{
			VisualizationRange: selected, FFTSize: size, HopFrames: hop, Window: window,
			BinWidthHz: float64(w.rate) / float64(size), WindowOffset: req.WindowOffset, TotalWindows: total,
			Windows: make([]SpectrogramWindow, 0, count),
		}
		if next := req.WindowOffset + count; next < total {
			result.NextWindowOffset = &next
		}
		weights, gain := spectrumWeights(window, size)
		raw := make([]byte, size*w.frameBytes())
		samples := make([]float64, size*w.channels)
		transform := make([]complex128, size)
		for i := int64(0); i < count; i++ {
			if err := ctx.Err(); err != nil {
				return SpectrogramResult{}, err
			}
			start := selected.StartFrame + (req.WindowOffset+i)*int64(hop)
			end := min(start+int64(size), selected.EndFrame)
			frames := int(end - start)
			block := raw[:frames*w.frameBytes()]
			if _, err := file.ReadAt(block, w.dataOffset+start*int64(w.frameBytes())); err != nil {
				return SpectrogramResult{}, jobs.WithCode(jobs.InputUnreadable, wavReadWriteError(err))
			}
			clear(samples)
			if err := decodeSamples(block, samples[:frames*w.channels], w); err != nil {
				return SpectrogramResult{}, jobs.WithCode(jobs.InvalidWAV, err)
			}
			item := SpectrogramWindow{StartFrame: start, EndFrame: end, PerChannel: make([][]float64, w.channels)}
			for c := range w.channels {
				for j, weight := range weights {
					transform[j] = complex(samples[j*w.channels+c]*weight, 0)
				}
				fft(transform)
				amplitudes := make([]float64, size/2+1)
				for k := range amplitudes {
					amplitude := cmplx.Abs(transform[k]) / gain
					if k != 0 && k != size/2 {
						amplitude *= 2
					}
					amplitudes[k] = amplitude
				}
				item.PerChannel[c] = amplitudes
			}
			result.Windows = append(result.Windows, item)
		}
		if err := ctx.Err(); err != nil {
			return SpectrogramResult{}, err
		}
		return result, nil
	})
}

func spectrumWeights(window string, size int) ([]float64, float64) {
	weights := make([]float64, size)
	var gain float64
	for i := range weights {
		weights[i] = 1
		if window == "hann" {
			weights[i] = .5 - .5*math.Cos(2*math.Pi*float64(i)/float64(size))
		}
		gain += weights[i]
	}
	return weights, gain
}

// fft computes an in-place radix-2 discrete Fourier transform.
func fft(values []complex128) {
	n := len(values)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for j&bit != 0 {
			j ^= bit
			bit >>= 1
		}
		j ^= bit
		if i < j {
			values[i], values[j] = values[j], values[i]
		}
	}
	for width := 2; width <= n; width <<= 1 {
		step := cmplx.Exp(complex(0, -2*math.Pi/float64(width)))
		for start := 0; start < n; start += width {
			phase := complex(1, 0)
			for offset := 0; offset < width/2; offset++ {
				left := start + offset
				right := left + width/2
				a, b := values[left], phase*values[right]
				values[left], values[right] = a+b, a-b
				phase *= step
			}
		}
	}
}
