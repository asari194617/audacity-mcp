package audio

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/asari194617/audacity-tools/internal/filters"
	"github.com/asari194617/audacity-tools/internal/jobs"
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
	Type                string   `json:"type"`
	DB                  *float64 `json:"db,omitempty"`
	CutoffHz            *float64 `json:"cutoff_hz,omitempty"`
	Order               *int     `json:"order,omitempty"`
	Seconds             *float64 `json:"seconds,omitempty"`
	StartSeconds        *float64 `json:"start_seconds,omitempty"`
	EndSeconds          *float64 `json:"end_seconds,omitempty"`
	FrequencyHz         *float64 `json:"frequency_hz,omitempty"`
	Q                   *float64 `json:"q,omitempty"`
	ThresholdDB         *float64 `json:"threshold_db,omitempty"`
	Ratio               *float64 `json:"ratio,omitempty"`
	AttackMS            *float64 `json:"attack_ms,omitempty"`
	ReleaseMS           *float64 `json:"release_ms,omitempty"`
	MakeupDB            *float64 `json:"makeup_db,omitempty"`
	Mix                 *float64 `json:"mix,omitempty"`
	RoomSize            *float64 `json:"room_size,omitempty"`
	DecaySeconds        *float64 `json:"decay_seconds,omitempty"`
	Damping             *float64 `json:"damping,omitempty"`
	ProfileStartSeconds *float64 `json:"profile_start_seconds,omitempty"`
	ProfileEndSeconds   *float64 `json:"profile_end_seconds,omitempty"`
	ReductionDB         *float64 `json:"reduction_db,omitempty"`
	Sensitivity         *float64 `json:"sensitivity,omitempty"`
}

type stage struct {
	prepare func(context.Context, wavClip) error
	apply   func([]float32, int64)
	close   func()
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
		step, err := rangedStage(effect, w, frames)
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

func rangedStage(e Effect, w wave, frames int64) (stage, error) {
	if err := validateEffectArguments(e); err != nil {
		return stage{}, err
	}
	start, end, err := effectRange(e.StartSeconds, e.EndSeconds, w.rate, frames)
	if err != nil {
		return stage{}, err
	}
	step, err := makeStage(e, w, end-start, frames)
	if err != nil || (start == 0 && end == frames) {
		return step, err
	}
	apply := step.apply
	step.apply = func(samples []float32, offset int64) {
		first := max(start, offset)
		last := min(end, offset+int64(len(samples)/w.channels))
		if first < last {
			apply(samples[(first-offset)*int64(w.channels):(last-offset)*int64(w.channels)], first-start)
		}
	}
	return step, nil
}

func effectRange(startSeconds, endSeconds *float64, rate int, frames int64) (int64, int64, error) {
	start, end := int64(0), frames
	for _, bound := range []struct {
		seconds *float64
		frame   *int64
	}{{startSeconds, &start}, {endSeconds, &end}} {
		if bound.seconds == nil {
			continue
		}
		s := *bound.seconds
		if !finite(s) || s < 0 || s > float64(frames)/float64(rate) {
			return 0, 0, errors.New("effect bounds must be finite and within the trimmed clip")
		}
		*bound.frame = int64(math.Round(s * float64(rate)))
	}
	if start >= end {
		return 0, 0, errors.New("effect start must precede end by at least one frame")
	}
	return start, end, nil
}

func validateEffectArguments(e Effect) error {
	for _, info := range Effects() {
		if e.Type != info.Type {
			continue
		}
		arguments := e.arguments()
		for field, value := range arguments {
			if value == nil {
				continue
			}
			if !slices.Contains(info.Required, field) && !slices.Contains(info.Optional, field) {
				if e.Type == invert {
					return errors.New("invert takes no parameters except the optional effect bounds")
				}
				return fmt.Errorf("%s does not accept %s", e.Type, field)
			}
		}
		for _, parameter := range info.Parameters {
			value := arguments[parameter.Name]
			if value == nil {
				if parameter.Required {
					return fmt.Errorf("%s requires %s", e.Type, parameter.Name)
				}
				continue
			}
			if !finite(*value) ||
				(parameter.Minimum != nil && *value < *parameter.Minimum) ||
				(parameter.ExclusiveMinimum != nil && *value <= *parameter.ExclusiveMinimum) ||
				(parameter.Maximum != nil && *value > *parameter.Maximum) {
				return fmt.Errorf("invalid %s: %s", parameter.Name, parameter.Description)
			}
		}
		return nil
	}
	return errors.New("unknown effect type")
}

func (e Effect) arguments() map[string]*float64 {
	var order *float64
	if e.Order != nil {
		order = effectValue(float64(*e.Order))
	}
	return map[string]*float64{
		"db": e.DB, "cutoff_hz": e.CutoffHz, "order": order, "seconds": e.Seconds,
		"start_seconds": e.StartSeconds, "end_seconds": e.EndSeconds,
		"frequency_hz": e.FrequencyHz, "q": e.Q,
		"threshold_db": e.ThresholdDB, "ratio": e.Ratio,
		"attack_ms": e.AttackMS, "release_ms": e.ReleaseMS, "makeup_db": e.MakeupDB,
		"mix": e.Mix, "room_size": e.RoomSize, "decay_seconds": e.DecaySeconds, "damping": e.Damping,
		"profile_start_seconds": e.ProfileStartSeconds, "profile_end_seconds": e.ProfileEndSeconds,
		"reduction_db": e.ReductionDB, "sensitivity": e.Sensitivity,
	}
}

func makeStage(e Effect, w wave, frames, trimFrames int64) (stage, error) {
	switch e.Type {
	case lowPass, highPass:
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
		return gainStage(float32(math.Pow(10, *e.DB/20))), nil
	case invert:
		return gainStage(-1), nil
	case fadeIn, fadeOut:
		duration := frames
		if e.Seconds != nil {
			wanted := math.Round(*e.Seconds * float64(w.rate))
			duration = int64(max(1, min(wanted, float64(frames))))
		}
		return fadeStage(e.Type == fadeIn, duration, frames, w.channels), nil
	default:
		return advancedStage(e, w, trimFrames)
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
