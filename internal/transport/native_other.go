//go:build !darwin || !cgo

package transport

import (
	"context"
	"errors"

	"github.com/asari194617/audacity-tools/internal/audio"
)

const NativeAvailable = false

func openNative([]byte) (player, error) {
	return nil, errors.New("headless audio playback requires a native macOS build")
}

func discoverNativeOutputs() OutputInventory {
	return OutputInventory{Reason: "headless audio playback requires a native macOS build", Devices: []OutputDevice{}}
}

func openRouted(context.Context, *audio.PlaybackSource, int64, int64, OutputDevice, []int) (routedPlayer, error) {
	return nil, errors.New("headless audio playback requires a native macOS build")
}
