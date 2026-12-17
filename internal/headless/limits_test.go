package headless

import (
	"testing"
	"time"
)

func TestParseJobTimeout(t *testing.T) {
	for value, want := range map[string]time.Duration{"": DefaultJobTimeout, "45m": 45 * time.Minute, "24h": 24 * time.Hour} {
		got, err := ParseJobTimeout(value)
		if err != nil || got != want {
			t.Errorf("ParseJobTimeout(%q) = %v, %v; want %v", value, got, err, want)
		}
	}
	for _, value := range []string{"1", "0s", "-1h", "25h"} {
		if _, err := ParseJobTimeout(value); err == nil {
			t.Errorf("accepted invalid job timeout %q", value)
		}
	}
}
