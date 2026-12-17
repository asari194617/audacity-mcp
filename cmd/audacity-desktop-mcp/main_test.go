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
