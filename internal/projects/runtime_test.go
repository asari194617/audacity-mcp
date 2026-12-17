package projects

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testRuntimeArchive(t *testing.T, entries ...tar.Header) string {
	t.Helper()
	var data bytes.Buffer
	gzipWriter := gzip.NewWriter(&data)
	tarWriter := tar.NewWriter(gzipWriter)
	for _, entry := range entries {
		if entry.Typeflag == tar.TypeReg {
			entry.Size = 4
		}
		if err := tarWriter.WriteHeader(&entry); err != nil {
			t.Fatal(err)
		}
		if entry.Typeflag == tar.TypeReg {
			if _, err := tarWriter.Write([]byte("test")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return data.String()
}

func TestUnpackRuntimeCreatesPrivateFiles(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TMPDIR", root)
	archive := testRuntimeArchive(t,
		tar.Header{Name: workerName, Typeflag: tar.TypeReg},
		tar.Header{Name: "lib/example.dylib", Typeflag: tar.TypeReg},
		tar.Header{Name: "lib/QtCore.framework/QtCore", Typeflag: tar.TypeReg},
		tar.Header{Name: "lib/QtCore.framework/Resources/Info.plist", Typeflag: tar.TypeReg},
	)
	runtimeDir, err := unpackRuntime(archive)
	if err != nil {
		t.Fatal(err)
	}
	engine := Engine{runtimeDir: runtimeDir}
	defer engine.Close()
	for name, mode := range map[string]os.FileMode{
		".": 0700, workerName: 0700, "lib/example.dylib": 0600,
		"lib/QtCore.framework/QtCore": 0600, "lib/QtCore.framework/Resources/Info.plist": 0600,
	} {
		info, err := os.Stat(filepath.Join(runtimeDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Errorf("%s mode = %o, want %o", name, info.Mode().Perm(), mode)
		}
	}
	engine.Close()
	if _, err := os.Stat(runtimeDir); !os.IsNotExist(err) {
		t.Fatalf("runtime remains after close: %v", err)
	}
}

func TestUnpackRuntimeRejectsInvalidMembersAndCleansUp(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TMPDIR", root)
	for _, entry := range []tar.Header{
		{Name: "../escape.dylib", Typeflag: tar.TypeReg},
		{Name: "lib/link.dylib", Typeflag: tar.TypeSymlink, Linkname: "../escape"},
		{Name: workerName, Typeflag: tar.TypeReg},
	} {
		archive := testRuntimeArchive(t, tar.Header{Name: workerName, Typeflag: tar.TypeReg}, entry)
		if _, err := unpackRuntime(archive); err == nil {
			t.Fatalf("accepted invalid runtime member %q", entry.Name)
		}
	}
	archive := testRuntimeArchive(t, tar.Header{Name: "lib/only.dylib", Typeflag: tar.TypeReg})
	if _, err := unpackRuntime(archive); err == nil || !strings.Contains(err.Error(), "no project worker") {
		t.Fatalf("missing entry point returned %v", err)
	}
	leftovers, err := os.ReadDir(root)
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("failed unpack left files: %v %v", leftovers, err)
	}
}
