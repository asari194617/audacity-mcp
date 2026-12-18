package main

import (
	"os"
	"testing"
)

func TestBinaryEntryPoint(t *testing.T) {
	before := os.Args
	t.Cleanup(func() { os.Args = before })
	os.Args = []string{"audacity-desktop-mcp", "effects"}
	if code := run(); code != 0 {
		t.Fatal(code)
	}
}

func TestDetectSilenceJobTimeout(t *testing.T) {
	before := os.Args
	t.Cleanup(func() { os.Args = before })
	os.Args = []string{"audacity-desktop-mcp", "detect-silence", "../../testdata/wavs/stereo-pcm16.wav"}
	t.Setenv("AUDACITY_HEADLESS_JOB_TIMEOUT", "1ns")
	if code := run(); code != 1 {
		t.Fatalf("detect-silence exited %d with a 1ns deadline", code)
	}
}
