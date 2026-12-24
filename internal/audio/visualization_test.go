package audio

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

func visualInt(value int) *int { return &value }

func TestWaveformRangeAndChannels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wave.wav")
	makeWave(t, path, 8, 2, []float32{
		-1, 1, // Excluded.
		.25, -.25, .5, -.5, 0, 0,
		-1.5, 1.5, 0, 0, .25, .5,
		2, -2, // Excluded.
	})
	start, end := .13, .87 // Nearest frames 1 and 7.
	req := WaveformRequest{VisualizationRangeRequest: VisualizationRangeRequest{Path: path, StartSeconds: &start, EndSeconds: &end}, Bins: visualInt(3)}
	result, err := NewEngine().WaveformWAV(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if result.StartFrame != 1 || result.EndFrame != 7 || result.TotalFrames != 8 || len(result.Bins) != 3 || result.Channels != 2 || result.SampleRate != 8 {
		t.Fatalf("unexpected waveform metadata: %+v", result)
	}
	want := [][]WaveformPeak{
		{{.25, .5}, {-.5, -.25}},
		{{-1.5, 0}, {0, 1.5}},
		{{0, .25}, {0, .5}},
	}
	for i, bin := range result.Bins {
		if bin.StartFrame != int64(1+2*i) || bin.EndFrame != int64(3+2*i) || len(bin.PerChannel) != 2 {
			t.Fatalf("unexpected bin: %+v", bin)
		}
		for c, peak := range bin.PerChannel {
			if peak != want[i][c] {
				t.Errorf("bin %d channel %d = %+v, want %+v", i, c, peak, want[i][c])
			}
		}
	}
	req.Bins = visualInt(DefaultWaveformBins)
	result, err = NewEngine().WaveformWAV(t.Context(), req)
	if err != nil || len(result.Bins) != 6 {
		t.Fatal("short range must have no empty bins", result, err)
	}
}

func TestWaveformBoundedReductionAcrossScanBlocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "transient.wav")
	samples := make([]float32, 10001)
	samples[scanBlockFrames] = .75
	samples[scanBlockFrames+1] = -.5
	makeWave(t, path, 1000, 1, samples)
	result, err := NewEngine().WaveformWAV(t.Context(), WaveformRequest{VisualizationRangeRequest: VisualizationRangeRequest{Path: path}, Bins: visualInt(3)})
	if err != nil || len(result.Bins) != 3 || result.Bins[0].EndFrame != 3333 || result.Bins[1].EndFrame != 6667 || result.Bins[2].EndFrame != 10001 || result.Bins[1].PerChannel[0] != (WaveformPeak{-.5, .75}) {
		t.Fatal(result, err)
	}
	result, err = NewEngine().WaveformWAV(t.Context(), WaveformRequest{VisualizationRangeRequest: VisualizationRangeRequest{Path: path}, Bins: visualInt(MaxWaveformBins)})
	if err != nil || len(result.Bins) != MaxWaveformBins {
		t.Fatal("waveform bin limit", len(result.Bins), err)
	}
}

func TestSpectrogramKnownTonesAndWindows(t *testing.T) {
	const rate, size, hz = 8192, 1024, 512
	path := filepath.Join(t.TempDir(), "tone.wav")
	makeWave(t, path, rate, 2, analysisSine(rate, size*2, hz, .5, .125))
	for _, window := range []string{"hann", "rectangular"} {
		t.Run(window, func(t *testing.T) {
			req := SpectrogramRequest{VisualizationRangeRequest: VisualizationRangeRequest{Path: path}, FFTSize: visualInt(size), HopFrames: visualInt(size), Window: window}
			result, err := NewEngine().SpectrogramWAV(t.Context(), req)
			if err != nil || len(result.Windows) != 2 || result.TotalWindows != 2 || result.NextWindowOffset != nil || result.BinWidthHz != 8 || result.FFTSize != size || result.HopFrames != size {
				t.Fatal("unexpected spectrogram metadata", err, result.TotalWindows, len(result.Windows), result.BinWidthHz)
			}
			for _, scan := range result.Windows {
				for c, spectrum := range scan.PerChannel {
					want := []float64{.5, .125}[c]
					if len(spectrum) != size/2+1 {
						t.Fatalf("got %d bins", len(spectrum))
					}
					for k, amplitude := range spectrum {
						if amplitude > spectrum[hz/8]+1e-10 {
							t.Fatalf("incorrect peak at %d Hz", k*8)
						}
					}
					checkLevel(t, &spectrum[hz/8], want, 1e-6)
				}
			}
		})
	}
}

func TestSpectrogramPagingPaddingSilenceAndDC(t *testing.T) {
	const rate, size = 64, 64
	path := filepath.Join(t.TempDir(), "signal.wav")
	// Constant left, silent right. The last selected sample is zero-padded.
	samples := make([]float32, 130*2)
	for i := 0; i < 130; i++ {
		samples[2*i] = .5
	}
	makeWave(t, path, rate, 2, samples)
	start, end := float64(64)/rate, float64(129)/rate
	req := SpectrogramRequest{VisualizationRangeRequest: VisualizationRangeRequest{Path: path, StartSeconds: &start, EndSeconds: &end}, FFTSize: visualInt(size), HopFrames: visualInt(size), Window: "rectangular", MaxWindows: visualInt(1)}
	e := NewEngine()
	first, err := e.SpectrogramWAV(t.Context(), req)
	if err != nil || first.NextWindowOffset == nil || *first.NextWindowOffset != 1 || first.TotalWindows != 2 || len(first.Windows) != 1 || first.Windows[0].StartFrame != 64 || first.Windows[0].EndFrame != 128 {
		t.Fatal("first page", first, err)
	}
	checkLevel(t, &first.Windows[0].PerChannel[0][0], .5, 1e-12)
	for _, bin := range first.Windows[0].PerChannel[1] {
		if bin != 0 {
			t.Fatal("silent channel has nonzero spectrum", bin)
		}
	}
	req.WindowOffset = *first.NextWindowOffset
	last, err := e.SpectrogramWAV(t.Context(), req)
	if err != nil || last.NextWindowOffset != nil || len(last.Windows) != 1 || last.Windows[0].StartFrame != 128 || last.Windows[0].EndFrame != 129 {
		t.Fatal("last page", last, err)
	}
	checkLevel(t, &last.Windows[0].PerChannel[0][0], .5/size, 1e-12)
	req.WindowOffset = 2
	empty, err := e.SpectrogramWAV(t.Context(), req)
	if err != nil || empty.Windows == nil || len(empty.Windows) != 0 || empty.NextWindowOffset != nil {
		t.Fatal("empty page", empty, err)
	}
}

func TestSpectrogramValueLimitAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "many.wav")
	makeWave(t, path, 8000, maxWaveChannels, make([]float32, 10000*maxWaveChannels))
	req := SpectrogramRequest{VisualizationRangeRequest: VisualizationRangeRequest{Path: path}, FFTSize: visualInt(MaxSpectrogramFFTSize), HopFrames: visualInt(1), MaxWindows: visualInt(MaxSpectrogramWindows)}
	e := NewEngine()
	result, err := e.SpectrogramWAV(t.Context(), req)
	if err != nil || len(result.Windows) != 1 || result.NextWindowOffset == nil || *result.NextWindowOffset != 1 {
		t.Fatal("spectral value limit", err, len(result.Windows), result.NextWindowOffset)
	}
	if len(result.Windows[0].PerChannel)*(MaxSpectrogramFFTSize/2+1) != MaxSpectrogramValues {
		t.Fatal("value count")
	}
	for _, bad := range []SpectrogramRequest{
		{FFTSize: visualInt(65)}, {FFTSize: visualInt(0)}, {FFTSize: visualInt(MaxSpectrogramFFTSize + 1)},
		{HopFrames: visualInt(0)}, {HopFrames: visualInt(MaxSpectrogramHopFrames + 1)}, {Window: "bad"},
		{WindowOffset: -1}, {WindowOffset: 10001}, {MaxWindows: visualInt(MaxSpectrogramWindows + 1)},
	} {
		bad.Path = path
		if _, err := e.SpectrogramWAV(t.Context(), bad); jobs.NewOutcome(err).ErrorCode != jobs.InvalidJob {
			t.Fatalf("invalid spectrogram input %+v: %v", bad, err)
		}
	}
	inf := math.Inf(1)
	for _, bad := range []WaveformRequest{
		{Bins: visualInt(0)}, {Bins: visualInt(MaxWaveformBins + 1)},
		{VisualizationRangeRequest: VisualizationRangeRequest{StartSeconds: &inf}},
	} {
		bad.Path = path
		if _, err := e.WaveformWAV(t.Context(), bad); jobs.NewOutcome(err).ErrorCode != jobs.InvalidJob {
			t.Fatalf("invalid waveform input %+v: %v", bad, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.WaveformWAV(ctx, WaveformRequest{VisualizationRangeRequest: VisualizationRangeRequest{Path: path}}); !errors.Is(err, context.Canceled) {
		t.Fatal("waveform cancellation", err)
	}
	if _, err := e.SpectrogramWAV(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatal("spectrogram cancellation", err)
	}
}
