package audio

import (
	"errors"
	"fmt"
	"math"

	"github.com/asari194617/audacity-mcp/internal/filters"
)

type Effect struct {
	Type     string   `json:"type"`
	DB       *float64 `json:"db,omitempty"`
	CutoffHz *float64 `json:"cutoff_hz,omitempty"`
	Order    *int     `json:"order,omitempty"`
	Seconds  *float64 `json:"seconds,omitempty"`
}

type EffectInfo struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

func Effects() []EffectInfo {
	return []EffectInfo{
		{"low_pass", "Audacity Butterworth low-pass. Supply cutoff_hz and optional order (1–10, default 2)."},
		{"high_pass", "Audacity Butterworth high-pass. Supply cutoff_hz and optional order (1–10, default 2)."},
		{"amplify", "Apply gain in decibels. Supply db between -60 and 60."},
		{"invert", "Invert sample polarity."},
		{"fade_in", "Linear fade from the beginning. Supply optional seconds, defaulting to the full clip."},
		{"fade_out", "Linear fade toward the end. Supply optional seconds, defaulting to the full clip."},
	}
}

type stage struct {
	apply func([]float32, int64)
	close func()
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func makeStage(e Effect, w wave, frames int64) (stage, error) {
	switch e.Type {
	case "low_pass", "high_pass":
		if e.CutoffHz == nil || e.DB != nil || e.Seconds != nil {
			return stage{}, errors.New("filter requires cutoff_hz and accepts optional order")
		}
		order := 2
		if e.Order != nil {
			order = *e.Order
		}
		bank, err := filters.New(w.channels, order, w.rate, *e.CutoffHz, e.Type == "high_pass")
		if err != nil {
			return stage{}, err
		}
		return stage{apply: func(samples []float32, _ int64) { bank.Process(samples) }, close: bank.Close}, nil
	case "amplify":
		if e.DB == nil || !finite(*e.DB) || *e.DB < -60 || *e.DB > 60 || e.CutoffHz != nil || e.Order != nil || e.Seconds != nil {
			return stage{}, errors.New("amplify requires only db between -60 and 60")
		}
		return gainStage(float32(math.Pow(10, *e.DB/20))), nil
	case "invert":
		if e.DB != nil || e.CutoffHz != nil || e.Order != nil || e.Seconds != nil {
			return stage{}, errors.New("invert takes no parameters")
		}
		return gainStage(-1), nil
	case "fade_in", "fade_out":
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
		return fadeStage(e.Type == "fade_in", duration, frames, w.channels), nil
	default:
		return stage{}, fmt.Errorf("unknown effect %q", e.Type)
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
