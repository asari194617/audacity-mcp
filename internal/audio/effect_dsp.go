package audio

import (
	"context"
	"errors"
	"math"
)

func advancedStage(e Effect, w wave, trimFrames int64) (stage, error) {
	switch e.Type {
	case notch, equalizer:
		if *e.FrequencyHz >= float64(w.rate)/2 {
			return stage{}, errors.New("frequency_hz must be strictly below Nyquist")
		}
		return biquadStage(e, w), nil
	case compressor, limiter:
		return dynamicsStage(e, w), nil
	case reverb:
		return reverbStage(e, w), nil
	case noiseReduction:
		return noiseStage(e, w, trimFrames)
	default:
		return stage{}, errors.New("unknown effect type")
	}
}

// Standard digital audio biquad coefficients (notch and peaking EQ), using a
// transposed direct form II with independent state for each channel.
func biquadStage(e Effect, w wave) stage {
	omega := 2 * math.Pi * *e.FrequencyHz / float64(w.rate)
	alpha := math.Sin(omega) / (2 * valueOr(e.Q, defaultQ))
	cosine := math.Cos(omega)
	b0, b1, b2 := 1.0, -2*cosine, 1.0
	a0, a1, a2 := 1+alpha, b1, 1-alpha
	if e.Type == equalizer {
		gain := math.Pow(10, *e.DB/40)
		b0, b2 = 1+alpha*gain, 1-alpha*gain
		a0, a2 = 1+alpha/gain, 1-alpha/gain
	}
	b0, b1, b2, a1, a2 = b0/a0, b1/a0, b2/a0, a1/a0, a2/a0
	type filterState struct{ z1, z2 float64 }
	states := make([]filterState, w.channels)
	return stage{apply: func(samples []float32, _ int64) {
		for index, sample := range samples {
			state := &states[index%w.channels]
			x := float64(sample)
			y := b0*x + state.z1
			state.z1 = b1*x - a1*y + state.z2
			state.z2 = b2*x - a2*y
			samples[index] = float32(y)
		}
	}}
}

func gainFromDB(db float64) float64 { return math.Pow(10, db/20) }

// A time constant for a sample-rate dependent exponential follower.
func smoothing(milliseconds float64, rate int) float64 {
	if milliseconds == 0 {
		return 0
	}
	return math.Exp(-1000 / (milliseconds * float64(rate)))
}

func dynamicsStage(e Effect, w wave) stage {
	isLimiter := e.Type == limiter
	thresholdDB := valueOr(e.ThresholdDB, defaultThreshold)
	attack := smoothing(valueOr(e.AttackMS, defaultAttack), w.rate)
	release := smoothing(valueOr(e.ReleaseMS, defaultRelease), w.rate)
	ratio := valueOr(e.Ratio, defaultRatio)
	makeup := gainFromDB(valueOr(e.MakeupDB, defaultMakeup))
	if isLimiter {
		thresholdDB = valueOr(e.ThresholdDB, defaultLimiterThreshold)
		attack = 0
	}
	threshold := gainFromDB(thresholdDB)
	gain := 1.0
	return stage{apply: func(samples []float32, _ int64) {
		for offset := 0; offset < len(samples); offset += w.channels {
			frame := samples[offset : offset+w.channels]
			peak := 0.0
			for _, sample := range frame {
				peak = max(peak, math.Abs(float64(sample)))
			}
			target := 1.0
			if peak > threshold {
				target = threshold / peak
				if !isLimiter {
					target = math.Pow(target, 1-1/ratio)
				}
			}
			coefficient := release
			if target < gain {
				coefficient = attack
			}
			gain = target + (gain-target)*coefficient
			for channel := range frame {
				frame[channel] = float32(float64(frame[channel]) * gain * makeup)
			}
		}
	}}
}

type reverbDelay struct {
	samples  []float32
	next     int
	feedback float64
	store    float64
}

func (delay *reverbDelay) exchange(sample float64) {
	delay.samples[delay.next] = float32(sample)
	delay.next++
	if delay.next == len(delay.samples) {
		delay.next = 0
	}
}

func (delay *reverbDelay) comb(sample, damping float64) float64 {
	output := float64(delay.samples[delay.next])
	delay.store = output*(1-damping) + delay.store*damping
	delay.exchange(sample + delay.feedback*delay.store)
	return output
}

func (delay *reverbDelay) allPass(sample float64) float64 {
	delayed := float64(delay.samples[delay.next])
	output := delayed - delay.feedback*sample
	delay.exchange(sample + delay.feedback*output)
	return output
}

type reverbChannel struct {
	combs    [4]reverbDelay
	diffuser [2]reverbDelay
}

func reverbStage(e Effect, w wave) stage {
	mix := valueOr(e.Mix, defaultMix)
	if mix == 0 {
		return gainStage(1)
	}
	room := valueOr(e.RoomSize, defaultRoomSize)
	decay := valueOr(e.DecaySeconds, defaultDecay)
	damping := valueOr(e.Damping, defaultDamping)
	channels := make([]reverbChannel, w.channels)
	// The delay buffers are not allocated until rendering; dry runs only
	// validate parameters. The specified delay times bound memory by rate.
	prepare := func(_ context.Context, _ wavClip) error {
		for i := range channels {
			spread := float64(i) * .00037
			for j, seconds := range []float64{.0297, .0371, .0411, .0437} {
				frames := max(1, int(math.Round((seconds*room+spread)*float64(w.rate))))
				feedback := math.Pow(10, -3*float64(frames)/(float64(w.rate)*decay))
				channels[i].combs[j] = reverbDelay{samples: make([]float32, frames), feedback: feedback}
			}
			for j, seconds := range []float64{.005, .0017} {
				frames := max(1, int(math.Round((seconds*room+spread)*float64(w.rate))))
				channels[i].diffuser[j] = reverbDelay{samples: make([]float32, frames), feedback: .5}
			}
		}
		return nil
	}
	return stage{prepare: prepare, apply: func(samples []float32, _ int64) {
		for index, input := range samples {
			channel := &channels[index%w.channels]
			var wet float64
			for i := range channel.combs {
				wet += channel.combs[i].comb(float64(input), damping)
			}
			wet /= float64(len(channel.combs))
			for i := range channel.diffuser {
				wet = channel.diffuser[i].allPass(wet)
			}
			samples[index] = float32(float64(input)*(1-mix) + wet*mix)
		}
	}}
}
