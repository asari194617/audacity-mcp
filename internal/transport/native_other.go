//go:build !darwin || !cgo

package transport

import "errors"

const NativeAvailable = false

func openNative([]byte) (player, error) {
	return nil, errors.New("headless audio playback requires a native macOS build")
}
