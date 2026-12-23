package audio

import (
	"fmt"

	"github.com/asari194617/audacity-tools/internal/filters"
)

type EffectParameter struct {
	Name             string   `json:"name"`
	Type             string   `json:"type"`
	Description      string   `json:"description"`
	Required         bool     `json:"required"`
	Minimum          *float64 `json:"minimum,omitempty"`
	ExclusiveMinimum *float64 `json:"exclusive_minimum,omitempty"`
	Maximum          *float64 `json:"maximum,omitempty"`
	Default          *float64 `json:"default,omitempty"`
}

type EffectInfo struct {
	Type           string            `json:"type"`
	Description    string            `json:"description"`
	Implementation string            `json:"implementation"`
	Parameters     []EffectParameter `json:"parameters"`
	Required       []string          `json:"-"`
	Optional       []string          `json:"-"`
}

const (
	notch          = "notch"
	equalizer      = "eq"
	compressor     = "compressor"
	limiter        = "limiter"
	reverb         = "reverb"
	noiseReduction = "noise_reduction"

	defaultQ                = 1.0
	defaultThreshold        = -18.0
	defaultRatio            = 4.0
	defaultAttack           = 10.0
	defaultRelease          = 100.0
	defaultMakeup           = 0.0
	defaultLimiterThreshold = -1.0
	defaultMix              = .3
	defaultRoomSize         = .7
	defaultDecay            = 1.5
	defaultDamping          = .4
	defaultReduction        = 12.0
	defaultSensitivity      = 1.5
)

func effectValue(value float64) *float64 { return &value }

func valueOr(value *float64, fallback float64) float64 {
	if value != nil {
		return *value
	}
	return fallback
}

func boundedParameter(name, description string, lower, upper float64, fallback *float64) EffectParameter {
	return EffectParameter{Name: name, Type: "number", Description: description, Required: fallback == nil,
		Minimum: effectValue(lower), Maximum: effectValue(upper), Default: fallback}
}

func effectInfo(name, description, implementation string, parameters ...EffectParameter) EffectInfo {
	parameters = append(parameters,
		EffectParameter{Name: "start_seconds", Type: "number", Description: "Inclusive effect start in seconds from the trim start. Omit for zero.", Minimum: effectValue(0), Default: effectValue(0)},
		EffectParameter{Name: "end_seconds", Type: "number", Description: "Exclusive effect end in seconds from the trim start. Omit for the trimmed duration.", ExclusiveMinimum: effectValue(0)},
	)
	info := EffectInfo{Type: name, Description: description, Implementation: implementation, Parameters: parameters}
	for _, parameter := range parameters {
		if parameter.Required {
			info.Required = append(info.Required, parameter.Name)
		} else {
			info.Optional = append(info.Optional, parameter.Name)
		}
	}
	return info
}

// Effects describes the same parameters used to validate the rendering stages
// and to advertise the CLI and MCP effect catalog.
func Effects() []EffectInfo {
	cutoff := EffectParameter{Name: "cutoff_hz", Type: "number", Description: "Cutoff frequency in Hz, strictly below Nyquist (half the source sample rate).", ExclusiveMinimum: effectValue(0), Required: true}
	order := boundedParameter("order", fmt.Sprintf("Butterworth filter order from %d to %d.", filters.MinOrder, filters.MaxOrder), filters.MinOrder, filters.MaxOrder, effectValue(filters.DefaultOrder))
	order.Type = "integer"
	fade := EffectParameter{Name: "seconds", Type: "number", Description: "Positive fade duration in seconds. Omit for the full effect range. Capped at the range length.", ExclusiveMinimum: effectValue(0)}
	frequency := EffectParameter{Name: "frequency_hz", Type: "number", Description: "Center frequency in Hz, strictly below Nyquist (half the source sample rate).", Required: true, ExclusiveMinimum: effectValue(0)}
	q := boundedParameter("q", "Filter quality factor (center frequency divided by bandwidth), 0.1–30.", .1, 30, effectValue(defaultQ))
	release := boundedParameter("release_ms", "Gain recovery in milliseconds, from 1 to 5000.", 1, 5000, effectValue(defaultRelease))
	return []EffectInfo{
		effectInfo(lowPass, "Audacity Butterworth low-pass.", "audacity", cutoff, order),
		effectInfo(highPass, "Audacity Butterworth high-pass.", "audacity", cutoff, order),
		effectInfo(amplify, "Apply gain in decibels.", "headless", boundedParameter("db", "Gain in decibels (−60 to 60).", MinAmplifyDB, MaxAmplifyDB, nil)),
		effectInfo(invert, "Invert sample polarity.", "headless"),
		effectInfo(fadeIn, "Linear fade from the beginning of the effect range.", "headless", fade),
		effectInfo(fadeOut, "Linear fade toward the end of the effect range.", "headless", fade),
		effectInfo(notch, "Attenuate a narrow frequency band with a second-order notch filter.", "headless", frequency, q),
		effectInfo(equalizer, "Boost or cut a frequency band with a second-order peaking equalizer.", "headless", frequency, q,
			boundedParameter("db", "Peak gain in decibels (−24 to 24).", -24, 24, nil)),
		effectInfo(compressor, "Linked-channel peak compressor with a hard knee and zero lookahead.", "headless",
			boundedParameter("threshold_db", "Compression threshold in dBFS (−60 to 0).", -60, 0, effectValue(defaultThreshold)),
			boundedParameter("ratio", "Compression ratio, from 1 to 100.", 1, 100, effectValue(defaultRatio)),
			boundedParameter("attack_ms", "Gain reduction in milliseconds, from 0 to 2000; zero is instant.", 0, 2000, effectValue(defaultAttack)),
			release, boundedParameter("makeup_db", "Post-compression gain in decibels (−24 to 24).", -24, 24, effectValue(defaultMakeup))),
		effectInfo(limiter, "Linked-channel sample-peak limiter with instant attack and exponential release.", "headless",
			boundedParameter("threshold_db", "Ceiling in dBFS (−60 to 0).", -60, 0, effectValue(defaultLimiterThreshold)), release),
		effectInfo(reverb, "Schroeder-style feedback reverb. The tail ends at the effect boundary.", "headless",
			boundedParameter("mix", "Wet mix fraction (0–1).", 0, 1, effectValue(defaultMix)),
			boundedParameter("room_size", "Relative room size, from 0.1 to 1.", .1, 1, effectValue(defaultRoomSize)),
			boundedParameter("decay_seconds", "Approximate decay time (seconds to −60 dB), 0.1–5.", .1, 5, effectValue(defaultDecay)),
			boundedParameter("damping", "High-frequency damping (0–0.95).", 0, .95, effectValue(defaultDamping))),
		effectInfo(noiseReduction, "Profile-based multiband noise reduction. Learns noise from an explicit interval of the unprocessed trimmed input.", "headless",
			EffectParameter{Name: "profile_start_seconds", Type: "number", Description: "Inclusive noise-only profile start in seconds from the trim start.", Required: true, Minimum: effectValue(0)},
			EffectParameter{Name: "profile_end_seconds", Type: "number", Description: "Exclusive profile end in seconds from the trim start. Profile must span at least 50 ms and 32 frames.", Required: true, ExclusiveMinimum: effectValue(0)},
			boundedParameter("reduction_db", "Maximum attenuation in decibels (0–40).", 0, 40, effectValue(defaultReduction)),
			boundedParameter("sensitivity", "Noise power multiplier (0.5–5).", .5, 5, effectValue(defaultSensitivity))),
	}
}
