package plugins

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

const (
	maxAUParameters             = 256
	maxAUPresets                = 256
	audioUnitOperationTimeoutMS = 10000
)

const (
	AudioUnitUnavailable jobs.Code = "audio_unit_unavailable"
	InvalidAudioUnit     jobs.Code = "invalid_audio_unit"
)

// Start with Apple's standard, device-independent effects. Their AudioComponent
// identity is type aufx and manufacturer appl. Explicitly selected non-Apple
// Audio Units use an isolated worker process.
var appleSubtypes = []string{"lpas", "hpas", "bpas", "hshf", "lshf", "pmeq", "dely"}

func AudioUnitSubtypes() []string {
	if !nativeAudioUnitSupported {
		return []string{}
	}
	return slices.Clone(appleSubtypes)
}

type AudioUnitQuery struct {
	Subtype      string `json:"subtype" jsonschema:"Four-character Audio Unit effect subtype, such as lpas."`
	Manufacturer string `json:"manufacturer,omitempty" jsonschema:"Four-character Audio Unit manufacturer. Defaults to appl for Apple. Specify a discovered non-Apple manufacturer to initialize that installed effect in an isolated process."`
	SampleRate   int    `json:"sample_rate,omitempty" jsonschema:"Source sample rate for parameter discovery, defaults to 44100."`
	Channels     int    `json:"channels,omitempty" jsonschema:"Source channel count (1 or 2), defaults to 2."`
}

type AudioUnitParameter struct {
	ID       uint32  `json:"id"`
	Name     string  `json:"name"`
	UnitCode uint32  `json:"unit_code" jsonschema:"Native AudioUnitParameterUnit code."`
	Minimum  float32 `json:"minimum"`
	Maximum  float32 `json:"maximum"`
	Default  float32 `json:"default"`
	Writable bool    `json:"writable"`
}

type AudioUnitPreset struct {
	Number int32  `json:"number"`
	Name   string `json:"name"`
}

type AudioUnitInfo struct {
	jobs.Outcome
	Subtype      string               `json:"subtype"`
	Manufacturer string               `json:"manufacturer"`
	SampleRate   int                  `json:"sample_rate"`
	Channels     int                  `json:"channels"`
	Parameters   []AudioUnitParameter `json:"parameters"`
	Presets      []AudioUnitPreset    `json:"presets"`
}

type AudioUnitValue struct {
	ID    uint32  `json:"id"`
	Value float64 `json:"value"`
}

type AudioUnitSettings struct {
	Subtype      string           `json:"subtype" jsonschema:"Four-character Audio Unit effect subtype."`
	Manufacturer string           `json:"manufacturer,omitempty" jsonschema:"Four-character Audio Unit manufacturer. Defaults to appl. Non-Apple effects use an isolated process."`
	Preset       *int32           `json:"preset,omitempty" jsonschema:"Optional factory preset number returned by discovery, applied before parameter overrides."`
	Parameters   []AudioUnitValue `json:"parameters,omitempty" jsonschema:"Writable parameter IDs and values returned by discovery."`
}

// AudioUnit is an initialized offline, device-independent system effect. It is
// owned by the caller and must be closed after the render pass.
type AudioUnit interface {
	Process([]float32) error
	Close()
	parameters() ([]AudioUnitParameter, error)
	presets() ([]AudioUnitPreset, error)
	setParameter(uint32, float32) error
	setPreset(int32) error
}

func DiscoverAudioUnit(ctx context.Context, query AudioUnitQuery) (AudioUnitInfo, error) {
	if query.SampleRate == 0 {
		query.SampleRate = 44100
	}
	if query.Channels == 0 {
		query.Channels = 2
	}
	if query.Manufacturer == "" {
		query.Manufacturer = "appl"
	}
	result := AudioUnitInfo{
		Subtype: query.Subtype, Manufacturer: query.Manufacturer, SampleRate: query.SampleRate, Channels: query.Channels,
		Parameters: []AudioUnitParameter{}, Presets: []AudioUnitPreset{},
	}
	err := func() error {
		host, err := openAudioUnit(ctx, query.Manufacturer, query.Subtype, query.SampleRate, query.Channels)
		if err != nil {
			return err
		}
		defer host.Close()
		params, err := host.parameters()
		if err != nil {
			return err
		}
		presets, err := host.presets()
		if err != nil {
			return err
		}
		result.Parameters, result.Presets = params, presets
		return ctx.Err()
	}()
	result.Outcome = jobs.NewOutcome(err)
	return result, err
}

func validFourCC(value string) bool {
	if len(value) != 4 {
		return false
	}
	for _, b := range []byte(value) {
		if b < 0x20 || b > 0x7e {
			return false
		}
	}
	return value != "    "
}

func validateAudioUnit(manufacturer, subtype string, rate, channels int) error {
	if !validFourCC(manufacturer) || !validFourCC(subtype) {
		return jobs.WithCode(InvalidAudioUnit, errors.New("Audio Unit manufacturer and subtype must be printable four-character codes"))
	}
	if !nativeAudioUnitSupported || manufacturer == "appl" && !slices.Contains(appleSubtypes, subtype) {
		return jobs.WithCode(AudioUnitUnavailable, errors.New("the requested Audio Unit is not supported by the standalone offline host"))
	}
	if channels < 1 || channels > 2 || rate < 8000 || rate > 192000 {
		return jobs.WithCode(InvalidAudioUnit, errors.New("Audio Unit processing requires mono or stereo audio at 8000–192000 Hz"))
	}
	return nil
}

func openAudioUnit(ctx context.Context, manufacturer, subtype string, rate, channels int) (AudioUnit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if manufacturer == "" {
		manufacturer = "appl"
	}
	if err := validateAudioUnit(manufacturer, subtype, rate, channels); err != nil {
		return nil, err
	}
	if manufacturer != "appl" {
		return newIsolatedAudioUnit(ctx, manufacturer, subtype, rate, channels)
	}
	return openNativeAudioUnit(manufacturer, subtype, rate, channels)
}

func openNativeAudioUnit(manufacturer, subtype string, rate, channels int) (AudioUnit, error) {
	if err := validateAudioUnit(manufacturer, subtype, rate, channels); err != nil {
		return nil, err
	}
	return newNativeAudioUnit(binary.BigEndian.Uint32([]byte(manufacturer)), binary.BigEndian.Uint32([]byte(subtype)), rate, channels)
}

// OpenAudioUnit validates the discovered preset and parameter metadata before
// rendering. A failed setup closes the partially configured instance.
func OpenAudioUnit(ctx context.Context, settings AudioUnitSettings, rate, channels int) (AudioUnit, error) {
	if len(settings.Parameters) > maxAUParameters {
		return nil, jobs.WithCode(InvalidAudioUnit, errors.New("too many Audio Unit parameter overrides"))
	}
	host, err := openAudioUnit(ctx, settings.Manufacturer, settings.Subtype, rate, channels)
	if err != nil {
		return nil, err
	}
	if err := configureAudioUnit(ctx, host, settings); err != nil {
		host.Close()
		return nil, err
	}
	return host, nil
}

func configureAudioUnit(ctx context.Context, host AudioUnit, settings AudioUnitSettings) error {
	if settings.Preset != nil {
		presets, err := host.presets()
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(presets, func(p AudioUnitPreset) bool { return p.Number == *settings.Preset }) {
			return jobs.WithCode(InvalidAudioUnit, errors.New("unknown Audio Unit factory preset number"))
		}
		if err := host.setPreset(*settings.Preset); err != nil {
			return err
		}
	}
	params, err := host.parameters()
	if err != nil {
		return err
	}
	seen := map[uint32]bool{}
	for _, override := range settings.Parameters {
		if err := ctx.Err(); err != nil {
			return err
		}
		index := slices.IndexFunc(params, func(param AudioUnitParameter) bool { return param.ID == override.ID })
		if index < 0 || seen[override.ID] {
			return jobs.WithCode(InvalidAudioUnit, fmt.Errorf("unknown or repeated Audio Unit parameter ID %d", override.ID))
		}
		seen[override.ID] = true
		param := params[index]
		if !param.Writable || math.IsNaN(override.Value) || math.IsInf(override.Value, 0) || override.Value < float64(param.Minimum) || override.Value > float64(param.Maximum) {
			return jobs.WithCode(InvalidAudioUnit, fmt.Errorf("Audio Unit parameter %d is read-only or outside its permitted range", override.ID))
		}
		if err := host.setParameter(override.ID, float32(override.Value)); err != nil {
			return err
		}
	}
	return ctx.Err()
}
