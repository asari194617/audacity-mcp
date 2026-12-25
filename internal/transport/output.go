package transport

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

type OutputDevice struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	OutputChannels    int    `json:"output_channels"`
	NominalSampleRate int    `json:"nominal_sample_rate_hz"`
	Default           bool   `json:"default"`
}

type OutputInventory struct {
	Available bool           `json:"available"`
	Reason    string         `json:"reason,omitempty"`
	Devices   []OutputDevice `json:"devices"`
}

type OutputSettings struct {
	OutputDeviceID string `json:"output_device_id,omitempty" jsonschema:"CoreAudio output UID. Omit to use the default output."`
	OutputChannels []int  `json:"output_channels,omitempty" jsonschema:"Zero-based device channel for each source channel, in source order. Omit for device routing."`
}

// Stimulus owns a prepared output pinned to one CoreAudio device. StartAt
// requests a host-clock start and Check reports route loss or playback failure.
type Stimulus interface {
	StartAt(time.Time) error
	Check() error
	Close()
}

type OutputBackend interface {
	Discover() OutputInventory
	Prepare(context.Context, *audio.PlaybackSource, OutputDevice, []int) (Stimulus, error)
}

type NativeOutput struct{}

func (NativeOutput) Discover() OutputInventory { return discoverNativeOutputs() }

func (NativeOutput) Prepare(ctx context.Context, source *audio.PlaybackSource, device OutputDevice, channels []int) (Stimulus, error) {
	return openRouted(ctx, source, 0, source.Frames(), device, channels)
}

func ResolveOutput(inventory OutputInventory, uid string) (OutputDevice, error) {
	if !inventory.Available {
		return OutputDevice{}, jobs.WithCode("output_unavailable", errors.New(inventory.Reason))
	}
	match := slices.IndexFunc(inventory.Devices, func(device OutputDevice) bool {
		if uid == "" {
			return device.Default
		}
		return device.ID == uid
	})
	if match < 0 {
		return OutputDevice{}, jobs.WithCode("output_unavailable", errors.New("requested output device is unavailable; list audio output devices"))
	}
	return inventory.Devices[match], nil
}

func ValidateOutputChannels(device OutputDevice, channels []int, sourceChannels int) error {
	if len(channels) == 0 {
		return nil
	}
	if len(channels) != sourceChannels || (len(channels) == 2 && channels[0] == channels[1]) {
		return invalid("select one distinct output channel per source channel")
	}
	for _, channel := range channels {
		if channel < 0 || channel >= device.OutputChannels {
			return invalid("selected output channel is unavailable")
		}
	}
	return nil
}

type routedPlayer interface {
	player
	Stimulus
}
