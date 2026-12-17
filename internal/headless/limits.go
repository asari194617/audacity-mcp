// Package headless defines the common limits for headless command entry points.
package headless

import (
	"errors"
	"time"
)

const (
	RequestBytes      = 1 << 20
	DefaultJobTimeout = 30 * time.Minute
	JobTimeoutEnv     = "AUDACITY_HEADLESS_JOB_TIMEOUT"
	maxJobTimeout     = 24 * time.Hour
)

func ParseJobTimeout(value string) (time.Duration, error) {
	if value == "" {
		return DefaultJobTimeout, nil
	}
	timeout, err := time.ParseDuration(value)
	if err != nil || timeout <= 0 || timeout > maxJobTimeout {
		return 0, errors.New(JobTimeoutEnv + " must be a positive duration up to 24h (for example, 2h)")
	}
	return timeout, nil
}
