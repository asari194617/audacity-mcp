//go:build !darwin || !cgo

package recording

import (
	"context"
	"errors"
)

type Native struct{}

const unsupported = "headless input capture requires macOS with CoreAudio support"

func (Native) Discover() Inventory {
	return Inventory{Reason: unsupported, MicrophonePermission: "unsupported", Devices: []Device{}}
}
func (Native) Open(context.Context, Device, int, func([]byte), func(error)) (Source, error) {
	return nil, errors.New(unsupported)
}
