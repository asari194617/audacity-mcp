package projects

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalInspectionInputRespectsExistingSidecars(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "project.aup4")
	alias := filepath.Join(t.TempDir(), "alias.aup4")
	files(t, source)
	if err := os.Symlink(source, alias); err != nil {
		t.Fatal(err)
	}

	for _, suffix := range sqliteSidecars {
		t.Run(suffix, func(t *testing.T) {
			sidecar := source + suffix
			files(t, sidecar)
			defer os.Remove(sidecar)
			scratch := t.TempDir()
			input, err := localInspectionInput(t.Context(), alias, scratch)
			if err != nil || input != alias {
				t.Fatalf("expected SQLite to read the original project with its existing sidecar, got %q, %v", input, err)
			}
			if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
				t.Fatal(entries, err)
			}
			for _, path := range []string{source, sidecar} {
				if data, err := os.ReadFile(path); err != nil || string(data) != "untouched input" {
					t.Fatal(path, string(data), err)
				}
			}
		})
	}

	// The same alias can safely use a private copy once its target is clean.
	scratch := t.TempDir()
	input, err := localInspectionInput(t.Context(), alias, scratch)
	if err != nil || input != filepath.Join(scratch, "inspection-input", "alias.aup4") {
		t.Fatal(input, err)
	}
	if data, err := os.ReadFile(input); err != nil || string(data) != "untouched input" {
		t.Fatal(string(data), err)
	}
}

func TestReadClosedProjectRejectsSidecarCreatedDuringRead(t *testing.T) {
	dir := t.TempDir()
	name := "source.aup4"
	files(t, filepath.Join(dir, name))
	parent, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	sidecar := name + "-wal"
	err = readClosedProject(parent, name, func(_ *os.File) error {
		return parent.WriteFile(sidecar, []byte("new WAL"), 0600)
	})
	if !errors.Is(err, errProjectSidecar) {
		t.Fatal(err)
	}
	if data, err := parent.ReadFile(sidecar); err != nil || string(data) != "new WAL" {
		t.Fatal(string(data), err)
	}
}
