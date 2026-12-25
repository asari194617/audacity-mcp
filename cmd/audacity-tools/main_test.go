package main

import (
	"os"
	"testing"
)

func TestBinaryEntryPoint(t *testing.T) {
	before := os.Args
	t.Cleanup(func() { os.Args = before })
	os.Args = []string{"audacity-cli", "effects"}
	if code := run(); code != 0 {
		t.Fatal(code)
	}
}

func TestDetectSilenceJobTimeout(t *testing.T) {
	before := os.Args
	t.Cleanup(func() { os.Args = before })
	os.Args = []string{"audacity-cli", "detect-silence", "../../testdata/wavs/stereo-pcm16.wav"}
	t.Setenv("AUDACITY_HEADLESS_JOB_TIMEOUT", "1ns")
	if code := run(); code != 1 {
		t.Fatalf("detect-silence exited %d with a 1ns deadline", code)
	}
}

func TestMeasureFrequencyJobTimeout(t *testing.T) {
	before := os.Args
	t.Cleanup(func() { os.Args = before })
	os.Args = []string{"audacity-cli", "measure-frequency", "--frequency-hz", "1004", "--frame-count", "2", "../../testdata/wavs/stereo-pcm16.wav"}
	t.Setenv("AUDACITY_HEADLESS_JOB_TIMEOUT", "1ns")
	if code := run(); code != 1 {
		t.Fatalf("measure-frequency exited %d with a 1ns deadline", code)
	}
}
