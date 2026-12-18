package audio

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/asari194617/audacity-mcp/internal/filters"
	"github.com/asari194617/audacity-mcp/internal/jobs"
)

const (
	MinAmplifyDB = -60
	MaxAmplifyDB = 60

	lowPass  = "low_pass"
	highPass = "high_pass"
	amplify  = "amplify"
	invert   = "invert"
	fadeIn   = "fade_in"
	fadeOut  = "fade_out"
)

type Effect struct {
	Type     string   `json:"type"`
	DB       *float64 `json:"db,omitempty"`
	CutoffHz *float64 `json:"cutoff_hz,omitempty"`
	Order    *int     `json:"order,omitempty"`
	Seconds  *float64 `json:"seconds,omitempty"`
}

type EffectInfo struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Required    []string `json:"-"`
	Optional    []string `json:"-"`
}

func Effects() []EffectInfo {
	filterParameters := fmt.Sprintf(" Supply cutoff_hz in Hz, strictly between zero and half the source sample rate. Order is optional (%d–%d, default %d).", filters.MinOrder, filters.MaxOrder, filters.DefaultOrder)
	fadeParameters := " Supply optional positive seconds. Omit for the full trimmed clip. A longer duration is capped at the clip length."
	return []EffectInfo{
		{lowPass, "Audacity Butterworth low-pass." + filterParameters, []string{"cutoff_hz"}, []string{"order"}},
		{highPass, "Audacity Butterworth high-pass." + filterParameters, []string{"cutoff_hz"}, []string{"order"}},
		{amplify, fmt.Sprintf("Apply gain in decibels. Supply db between %d and %d.", MinAmplifyDB, MaxAmplifyDB), []string{"db"}, nil},
		{invert, "Invert sample polarity. Supply only the type.", nil, nil},
		{fadeIn, "Linear fade from the beginning." + fadeParameters, nil, []string{"seconds"}},
		{fadeOut, "Linear fade toward the end." + fadeParameters, nil, []string{"seconds"}},
	}
}

type stage struct {
	apply func([]float32, int64)
	close func()
}

// buildEffectChain transfers ownership of a fully initialized chain to its
// caller. If one effect fails, it releases the stages already initialized.
func buildEffectChain(ctx context.Context, effects []Effect, w wave, frames int64) ([]stage, error) {
	chain := make([]stage, 0, len(effects))
	for index, effect := range effects {
		if err := ctx.Err(); err != nil {
			closeEffectChain(chain)
			return nil, err
		}
		step, err := makeStage(effect, w, frames)
		if err != nil {
			closeEffectChain(chain)
			return nil, jobs.WithCode(jobs.InvalidJob, fmt.Errorf("effect %d: %w", index+1, err))
		}
		chain = append(chain, step)
	}
	return chain, nil
}

func closeEffectChain(chain []stage) {
	for _, step := range chain {
		if step.close != nil {
			step.close()
		}
	}
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func makeStage(e Effect, w wave, frames int64) (stage, error) {
	switch e.Type {
	case lowPass, highPass:
		if e.CutoffHz == nil || e.DB != nil || e.Seconds != nil {
			return stage{}, errors.New("filter requires cutoff_hz and accepts optional order")
		}
		order := filters.DefaultOrder
		if e.Order != nil {
			order = *e.Order
		}
		bank, err := filters.New(w.channels, order, w.rate, *e.CutoffHz, e.Type == highPass)
		if err != nil {
			return stage{}, err
		}
		return stage{apply: func(samples []float32, _ int64) { bank.Process(samples) }, close: bank.Close}, nil
	case amplify:
		if e.DB == nil || !finite(*e.DB) || *e.DB < MinAmplifyDB || *e.DB > MaxAmplifyDB || e.CutoffHz != nil || e.Order != nil || e.Seconds != nil {
			return stage{}, fmt.Errorf("amplify requires only db between %d and %d", MinAmplifyDB, MaxAmplifyDB)
		}
		return gainStage(float32(math.Pow(10, *e.DB/20))), nil
	case invert:
		if e.DB != nil || e.CutoffHz != nil || e.Order != nil || e.Seconds != nil {
			return stage{}, errors.New("invert takes no parameters")
		}
		return gainStage(-1), nil
	case fadeIn, fadeOut:
		if e.DB != nil || e.CutoffHz != nil || e.Order != nil {
			return stage{}, errors.New("fade only accepts optional seconds")
		}
		duration := frames
		if e.Seconds != nil {
			if !finite(*e.Seconds) || *e.Seconds <= 0 {
				return stage{}, errors.New("fade seconds must be positive and finite")
			}
			wanted := math.Round(*e.Seconds * float64(w.rate))
			duration = int64(max(1, min(wanted, float64(frames))))
		}
		return fadeStage(e.Type == fadeIn, duration, frames, w.channels), nil
	default:
		return stage{}, errors.New("unknown effect type")
	}
}

func gainStage(gain float32) stage {
	return stage{apply: func(samples []float32, _ int64) {
		for index := range samples {
			samples[index] *= gain
		}
	}}
}

func fadeStage(in bool, duration, frames int64, channels int) stage {
	return stage{apply: func(samples []float32, position int64) {
		for frame := range len(samples) / channels {
			offset := position + int64(frame)
			if !in {
				offset = frames - 1 - offset
			}
			if offset >= duration {
				continue
			}
			gain := float32(offset) / float32(max(1, duration-1))
			for channel := range channels {
				samples[frame*channels+channel] *= gain
			}
		}
	}}
}
