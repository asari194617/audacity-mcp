//go:build cgo

package batchpaths

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestCheckMatchesAPFSNameEquivalence(t *testing.T) {
	dir := t.TempDir()
	var volume syscall.Statfs_t
	if err := syscall.Statfs(dir, &volume); err != nil {
		t.Fatal(err)
	}
	if volume.Fstypename != [16]int8{'a', 'p', 'f', 's'} {
		t.Skip("test directory is on a different filesystem")
	}
	for _, pair := range [][2]string{
		{"café.wav", "cafe\u0301.wav"},
		{"Straße.wav", "STRASSE.wav"},
		{"I.wav", "ı.wav"},
	} {
		first, second := filepath.Join(dir, pair[0]), filepath.Join(dir, pair[1])
		if err := os.WriteFile(first, nil, 0600); err != nil {
			t.Fatal(err)
		}
		_, err := os.Stat(second)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		alias := err == nil
		if err := os.Remove(first); err != nil {
			t.Fatal(err)
		}
		err = Check([]Job{{Input: first}, {Outputs: []string{second}}}, false)
		if (err != nil) != alias {
			t.Errorf("APFS aliases %q and %q = %t, preflight error = %v", pair[0], pair[1], alias, err)
		}
	}
}

func TestAPFSNameNormalizesWithoutFoldingCaseWhenSensitive(t *testing.T) {
	composed, ok := apfsName("Café.wav", false)
	if !ok {
		t.Fatal("could not normalize name")
	}
	decomposed, ok := apfsName("Cafe\u0301.wav", false)
	if !ok || composed != decomposed {
		t.Fatalf("canonical equivalents differ: %q and %q", composed, decomposed)
	}
	lowercase, ok := apfsName("café.wav", false)
	if !ok || composed == lowercase {
		t.Fatalf("different case matched: %q and %q", composed, lowercase)
	}
}
