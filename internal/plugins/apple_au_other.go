//go:build !darwin || !cgo

package plugins

import (
	"errors"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

const nativeAudioUnitSupported = false

func newNativeAudioUnit(_, _ uint32, _, _ int) (AudioUnit, error) {
	return nil, jobs.WithCode(AudioUnitUnavailable, errors.New("the standalone Audio Unit host requires macOS and cgo"))
}
