//go:build !darwin

package plugins

import (
	"context"
	"errors"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

func newIsolatedAudioUnit(_ context.Context, _, _ string, _, _ int) (AudioUnit, error) {
	return nil, jobs.WithCode(AudioUnitUnavailable, errors.New("isolated Audio Unit hosting requires macOS"))
}
