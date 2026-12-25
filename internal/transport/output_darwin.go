//go:build darwin && cgo

package transport

/*
#cgo LDFLAGS: -framework AudioToolbox -framework CoreAudio
#include <stdlib.h>
#include "output_darwin.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"unsafe"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func discoverNativeOutputs() OutputInventory {
	inventory := OutputInventory{Devices: []OutputDevice{}}
	data := C.transport_output_devices()
	if data == nil {
		inventory.Reason = "cannot enumerate CoreAudio output devices"
		return inventory
	}
	defer C.free(unsafe.Pointer(data))
	if err := json.Unmarshal([]byte(C.GoString(data)), &inventory.Devices); err != nil {
		inventory.Reason = "cannot decode CoreAudio output inventory"
		return inventory
	}
	if len(inventory.Devices) == 0 {
		inventory.Reason = "no audio output devices found"
		return inventory
	}
	inventory.Available = true
	return inventory
}

type nativeRouted struct{ output *C.RoutedPlayback }

func openRouted(ctx context.Context, source *audio.PlaybackSource, first, last int64, device OutputDevice, channels []int) (routedPlayer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if first < 0 || last <= first || last > source.Frames() {
		return nil, invalid("invalid playback frame interval")
	}
	if err := ValidateOutputChannels(device, channels, source.Channels()); err != nil {
		return nil, err
	}
	uid := C.CString(device.ID)
	defer C.free(unsafe.Pointer(uid))
	var route [2]C.int32_t
	var indices *C.int32_t
	if len(channels) != 0 {
		for index, channel := range channels {
			route[index] = C.int32_t(channel)
		}
		indices = &route[0]
	}
	var status C.int32_t
	output := C.transport_output_open(uid, C.int(source.Rate()), C.int(source.Channels()), indices, C.int64_t(last-first), &status)
	if output == nil {
		return nil, outputError("prepare the selected output device or channel routing", status)
	}
	player := nativeRouted{output}
	pcm := unsafe.Slice((*float32)(unsafe.Pointer(C.transport_output_pcm(output))), int(last-first)*source.Channels())
	source.CopyPlaybackFrames(pcm, first, last)
	if err := ctx.Err(); err != nil {
		player.Close()
		return nil, err
	}
	return player, nil
}

func (p nativeRouted) StartAt(at time.Time) error {
	lead := time.Until(at)
	if lead <= 0 {
		return jobs.WithCode("playback_failed", fmt.Errorf("missed the requested playback start time"))
	}
	return outputError("schedule playback on the selected output device", C.transport_output_start(p.output, C.int64_t(lead.Nanoseconds())))
}

func (p nativeRouted) Check() error {
	return outputError("continue playback on the selected output device", C.transport_output_check(p.output))
}

func (p nativeRouted) Close() { C.transport_output_close(p.output) }
func (p nativeRouted) close() { p.Close() }
func (p nativeRouted) play() bool {
	return C.transport_output_start(p.output, 0) == 0
}
func (p nativeRouted) pause() { C.transport_output_pause(p.output) }
func (p nativeRouted) seek(seconds float64) {
	C.transport_output_seek(p.output, C.double(seconds))
}
func (p nativeRouted) loop(enabled bool) {
	value := C.int(0)
	if enabled {
		value = 1
	}
	C.transport_output_loop(p.output, value)
}
func (p nativeRouted) position() float64 { return float64(C.transport_output_position(p.output)) }
func (p nativeRouted) playing() bool     { return C.transport_output_playing(p.output) != 0 }

func outputError(action string, status C.int32_t) error {
	if status == 0 {
		return nil
	}
	return jobs.WithCode("playback_failed", fmt.Errorf("CoreAudio could not %s (OSStatus %d)", action, int32(status)))
}
