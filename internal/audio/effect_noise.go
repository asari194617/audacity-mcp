package audio

import (
	"context"
	"errors"
	"io"
	"math"
)

// Complementary octave-spaced first-order bands. The differences of adjacent
// low-pass outputs, plus the high-frequency remainder, sum to the input.
type noiseBands struct {
	coefficients []float64
	states       []float64
}

func newNoiseBands(rate int) noiseBands {
	var result noiseBands
	for hz := 80.0; hz < float64(rate)/2; hz *= 2 {
		result.coefficients = append(result.coefficients, math.Exp(-2*math.Pi*hz/float64(rate)))
	}
	result.states = make([]float64, len(result.coefficients))
	return result
}

func (b *noiseBands) split(sample float64, bands []float64) {
	previous := 0.0
	for i, coefficient := range b.coefficients {
		b.states[i] = sample + (b.states[i]-sample)*coefficient
		bands[i] = b.states[i] - previous
		previous = b.states[i]
	}
	bands[len(bands)-1] = sample - previous
}

type noiseBandState struct {
	profile, power, gain float64
}

type noiseChannel struct {
	bands noiseBands
	split []float64
	state []noiseBandState
}

func newNoiseChannels(w wave) []noiseChannel {
	channels := make([]noiseChannel, w.channels)
	for i := range channels {
		channel := &channels[i]
		channel.bands = newNoiseBands(w.rate)
		bands := len(channel.bands.coefficients) + 1
		channel.split = make([]float64, bands)
		channel.state = make([]noiseBandState, bands)
	}
	return channels
}

// Measure a noise-only interval from the same, already scoped source reader
// used to render the clip. It is intentionally independent of preceding effects
// so callers can reuse identical profile bounds between jobs and previews.
func prepareNoiseProfile(ctx context.Context, c wavClip, start, end int64, channels []noiseChannel) error {
	w := c.format
	w.dataOffset += (c.start + start) * int64(w.frameBytes())
	w.dataSize = (end - start) * int64(w.frameBytes())
	input := io.NewSectionReader(c.source, w.dataOffset, w.dataSize)
	err := scanSamples(ctx, input, w, func(_ wave, _ int64, samples []float32) error {
		for i, sample := range samples {
			channel := &channels[i%w.channels]
			channel.bands.split(float64(sample), channel.split)
			for band, value := range channel.split {
				channel.state[band].profile += value * value
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i := range channels {
		channel := &channels[i]
		clear(channel.bands.states)
		for band := range channel.state {
			state := &channel.state[band]
			state.profile /= float64(end - start)
			state.power = state.profile
			state.gain = 1
		}
	}
	return nil
}

func noiseStage(e Effect, w wave, trimFrames int64) (stage, error) {
	start, end, err := effectRange(e.ProfileStartSeconds, e.ProfileEndSeconds, w.rate, trimFrames)
	if err != nil {
		return stage{}, errors.New("noise profile bounds must delimit a nonempty interval within the trimmed clip")
	}
	if end-start < max(32, int64(math.Ceil(float64(w.rate)*.05))) {
		return stage{}, errors.New("noise profile must span at least 50 ms and 32 frames")
	}
	reduction := valueOr(e.ReductionDB, defaultReduction)
	if reduction == 0 {
		return gainStage(1), nil
	}
	floor := gainFromDB(-reduction)
	floorPower := floor * floor
	sensitivity := valueOr(e.Sensitivity, defaultSensitivity)
	powerSmoothing := smoothing(20, w.rate)
	gainSmoothing := smoothing(10, w.rate)
	channels := newNoiseChannels(w)
	return stage{
		prepare: func(ctx context.Context, c wavClip) error {
			return prepareNoiseProfile(ctx, c, start, end, channels)
		},
		apply: func(samples []float32, _ int64) {
			for i, input := range samples {
				channel := &channels[i%w.channels]
				channel.bands.split(float64(input), channel.split)
				var output float64
				for band, value := range channel.split {
					state := &channel.state[band]
					power := value * value
					state.power = power + (state.power-power)*powerSmoothing
					target := 1.0
					if state.profile > 0 {
						if state.power > 0 {
							target = math.Sqrt(max(floorPower, 1-sensitivity*state.profile/state.power))
						} else {
							target = floor
						}
					}
					state.gain = target + (state.gain-target)*gainSmoothing
					output += value * state.gain
				}
				samples[i] = float32(output)
			}
		},
	}, nil
}
