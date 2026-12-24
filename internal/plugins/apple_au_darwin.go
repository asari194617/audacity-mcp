//go:build darwin && cgo

package plugins

/*
#cgo LDFLAGS: -framework AudioToolbox -framework CoreFoundation
#include "apple_au.h"
*/
import "C"

import (
	"fmt"
	"math"
	"unsafe"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

const nativeAudioUnitSupported = true

type nativeAudioUnit struct {
	host     *C.MCPAU
	channels int
}

func newNativeAudioUnit(manufacturer, subtype uint32, rate, channels int) (AudioUnit, error) {
	host := &nativeAudioUnit{channels: channels}
	if status := C.mcp_au_open(C.uint32_t(manufacturer), C.uint32_t(subtype), C.double(rate), C.uint32_t(channels), &host.host); status != 0 {
		return nil, jobs.WithCode(AudioUnitUnavailable, nativeError("initialize Audio Unit", status))
	}
	return host, nil
}

func (host *nativeAudioUnit) Close() {
	if host.host != nil {
		C.mcp_au_close(host.host)
		host.host = nil
	}
}

func (host *nativeAudioUnit) parameters() ([]AudioUnitParameter, error) {
	var count C.uint32_t
	if status := C.mcp_au_parameter_count(host.host, &count); status != 0 {
		return nil, jobs.WithCode(AudioUnitUnavailable, nativeError("discover Audio Unit parameter IDs", status))
	}
	result := make([]AudioUnitParameter, 0, int(count))
	if count == 0 {
		return result, nil
	}
	values := make([]C.MCPAUParameter, int(count))
	if status := C.mcp_au_parameters(host.host, &values[0], count); status != 0 {
		return nil, jobs.WithCode(AudioUnitUnavailable, nativeError("discover Audio Unit parameters", status))
	}
	for _, value := range values {
		for _, boundary := range []float32{float32(value.minimum), float32(value.maximum), float32(value.defaultValue)} {
			if math.IsNaN(float64(boundary)) || math.IsInf(float64(boundary), 0) {
				return nil, jobs.WithCode(AudioUnitUnavailable, fmt.Errorf("Audio Unit parameter %d has non-finite metadata", value.id))
			}
		}
		result = append(result, AudioUnitParameter{
			ID: uint32(value.id), Name: C.GoString(&value.name[0]), UnitCode: uint32(value.unit),
			Minimum: float32(value.minimum), Maximum: float32(value.maximum), Default: float32(value.defaultValue),
			Writable: value.writable != 0,
		})
	}
	return result, nil
}

func (host *nativeAudioUnit) presets() ([]AudioUnitPreset, error) {
	var count C.uint32_t
	values := make([]C.MCPAUPreset, maxAUPresets)
	if status := C.mcp_au_presets(host.host, &values[0], C.uint32_t(len(values)), &count); status != 0 {
		return nil, jobs.WithCode(AudioUnitUnavailable, nativeError("discover Audio Unit presets", status))
	}
	result := make([]AudioUnitPreset, 0, int(count))
	for _, value := range values[:count] {
		result = append(result, AudioUnitPreset{Number: int32(value.number), Name: C.GoString(&value.name[0])})
	}
	return result, nil
}

func (host *nativeAudioUnit) setParameter(id uint32, value float32) error {
	if status := C.mcp_au_set_parameter(host.host, C.uint32_t(id), C.float(value)); status != 0 {
		return jobs.WithCode(InvalidAudioUnit, nativeError("set Audio Unit parameter", status))
	}
	return nil
}

func (host *nativeAudioUnit) setPreset(number int32) error {
	if status := C.mcp_au_set_preset(host.host, C.int32_t(number)); status != 0 {
		return jobs.WithCode(InvalidAudioUnit, nativeError("set Audio Unit preset", status))
	}
	return nil
}

func (host *nativeAudioUnit) Process(samples []float32) error {
	if len(samples) == 0 || len(samples)%host.channels != 0 || len(samples)/host.channels > 4096 {
		return fmt.Errorf("invalid Audio Unit render block")
	}
	status := C.mcp_au_render(host.host, (*C.float)(unsafe.Pointer(&samples[0])), C.uint32_t(len(samples)/host.channels))
	if status != 0 {
		return jobs.WithCode(jobs.ProcessingFailed, nativeError("render Audio Unit", status))
	}
	return nil
}

func nativeError(action string, status C.int32_t) error {
	return fmt.Errorf("%s failed (OSStatus %d)", action, status)
}
