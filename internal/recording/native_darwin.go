//go:build darwin && cgo

package recording

/*
#cgo LDFLAGS: -framework Foundation -framework AVFoundation -framework AudioToolbox -framework CoreAudio
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/cgo"
	"time"
	"unsafe"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

type Native struct{}

func permission() string {
	switch C.recording_permission() {
	case 0:
		return "not_determined"
	case 1:
		return "restricted"
	case 2:
		return "denied"
	case 3:
		return "authorized"
	default:
		return "unknown"
	}
}

func (Native) Discover() Inventory {
	result := Inventory{Devices: []Device{}, MicrophonePermission: permission()}
	data := C.recording_devices()
	if data == nil {
		result.Reason = "cannot enumerate CoreAudio input devices"
		return result
	}
	defer C.free(unsafe.Pointer(data))
	if err := json.Unmarshal([]byte(C.GoString(data)), &result.Devices); err != nil {
		result.Reason = "cannot decode CoreAudio input inventory"
		return result
	}
	if len(result.Devices) == 0 {
		result.Reason = "no audio input devices found"
		return result
	}
	if result.MicrophonePermission == "denied" || result.MicrophonePermission == "restricted" {
		result.Reason = "microphone access unavailable; review macOS Privacy & Security settings for the host process"
		return result
	}
	result.Available = true
	return result
}

type callbacks struct {
	consume func([]byte, time.Time, bool)
	fail    func(error)
}

//export recordingConsume
func recordingConsume(handle C.uintptr_t, raw unsafe.Pointer, size C.uint32_t, offset C.int64_t, estimated C.int) {
	cgo.Handle(handle).Value().(callbacks).consume(unsafe.Slice((*byte)(raw), int(size)), time.Now().Add(time.Duration(offset)), estimated != 0)
}

//export recordingFailure
func recordingFailure(handle C.uintptr_t, status C.int32_t) {
	cgo.Handle(handle).Value().(callbacks).fail(nativeError("enqueue input buffer", status))
}

func (native Native) Open(ctx context.Context, device Device, rate int, consume func([]byte), fail func(error)) (Source, error) {
	return native.OpenTimed(ctx, device, rate, func(pcm []byte, _ time.Time, _ bool) { consume(pcm) }, fail)
}

func (Native) OpenTimed(ctx context.Context, device Device, rate int, consume func([]byte, time.Time, bool), fail func(error)) (TimedSource, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if permission() == "not_determined" {
		// This is reached only for explicit start/monitor requests. Device
		// discovery never requests access or activates the microphone.
		if C.recording_request_permission() == 0 {
			return nil, errors.New("recording launcher lacks the microphone usage description; build with scripts/build-launcher.sh")
		}
		prompt, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		for permission() == "not_determined" {
			select {
			case <-prompt.Done():
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return nil, errors.New("microphone authorization was not granted before timeout; retry after approving macOS access")
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	if permission() != "authorized" {
		return nil, errors.New("microphone access denied or unavailable; check macOS Privacy & Security settings")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	uid := C.CString(device.ID)
	defer C.free(unsafe.Pointer(uid))
	handle := cgo.NewHandle(callbacks{consume, fail})
	var status C.int32_t
	capture := C.recording_open(uid, C.int(rate), C.int(device.InputChannels), C.uintptr_t(handle), &status)
	if capture == nil {
		handle.Delete()
		return nil, nativeError("start input", status)
	}
	return &nativeSource{capture: capture, handle: handle}, nil
}

type nativeSource struct {
	capture *C.Capture
	handle  cgo.Handle
}

func (s *nativeSource) Pause() error { return nativeError("pause input", C.recording_pause(s.capture)) }
func (s *nativeSource) Resume() error {
	return nativeError("resume input", C.recording_resume(s.capture))
}
func (s *nativeSource) CheckRoute() error {
	status := C.recording_check_route(s.capture)
	if status == 0 {
		return nil
	}
	return jobs.WithCode("input_unavailable", fmt.Errorf("selected CoreAudio input disconnected or changed (OSStatus %d)", int32(status)))
}
func (s *nativeSource) Close() error {
	var disposed C.int
	status := C.recording_close(s.capture, &disposed)
	if disposed != 0 {
		s.handle.Delete()
	}
	return nativeError("stop input", status)
}

func nativeError(action string, status C.int32_t) error {
	if status == 0 {
		return nil
	}
	return fmt.Errorf("CoreAudio could not %s (OSStatus %d); check input device, rate and microphone access", action, int32(status))
}
