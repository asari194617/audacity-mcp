//go:build darwin && cgo

package transport

/*
#cgo LDFLAGS: -framework AVFoundation -framework Foundation
#include "native.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

const NativeAvailable = true

type nativePlayer struct{ handle C.uintptr_t }

func openNative(data []byte) (player, error) {
	handle := C.transport_open(unsafe.Pointer(&data[0]), C.size_t(len(data)))
	if handle == 0 {
		return nil, errors.New("macOS could not initialize the WAV playback player")
	}
	return nativePlayer{handle}, nil
}

func (p nativePlayer) close()               { C.transport_close(p.handle) }
func (p nativePlayer) play() bool           { return C.transport_play(p.handle) != 0 }
func (p nativePlayer) pause()               { C.transport_pause(p.handle) }
func (p nativePlayer) seek(seconds float64) { C.transport_seek(p.handle, C.double(seconds)) }
func (p nativePlayer) loop(enabled bool) {
	value := C.int(0)
	if enabled {
		value = 1
	}
	C.transport_loop(p.handle, value)
}
func (p nativePlayer) position() float64 { return float64(C.transport_position(p.handle)) }
func (p nativePlayer) playing() bool     { return C.transport_playing(p.handle) != 0 }
