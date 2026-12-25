package buildsource

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAudacityPinsIncludeRecursiveTree(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("source"), 0o644); err != nil {
		t.Fatal(err)
	}
	module, moduleDeps, nested, head := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("e", 40)
	submodules := map[string]string{"muse": module, "muse_deps": moduleDeps, "muse/nested": nested}
	pins, err := audacityPins(root, "4.0.3", func(dir string, args ...string) ([]byte, error) {
		if dir != root {
			t.Fatalf("Git directory = %s, want %s", dir, root)
		}
		switch strings.Join(args, " ") {
		case "submodule status --recursive":
			return []byte(fmt.Sprintf(" %s muse (v1)\n %s muse_deps\n %s muse/nested (v2)\n", module, moduleDeps, nested)), nil
		case "ls-files --cached --recurse-submodules -z":
			return []byte("file\x00"), nil
		case "rev-parse HEAD^{commit}":
			return []byte(head + "\n"), nil
		default:
			return nil, fmt.Errorf("unexpected git command: %v", args)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	content := sha256.Sum256([]byte("source"))
	digest := sha256.Sum256(append([]byte("file\x00-"), content[:]...))
	if pins.Version != "4.0.3" || pins.Revision != head || pins.TreeSHA256 != hex.EncodeToString(digest[:]) || !maps.Equal(pins.Submodules, submodules) {
		t.Fatalf("unexpected Audacity pin: %+v", pins)
	}
}

func TestDigestSortsByPathComponentsAndPreservesExecutableBit(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a", "b"), []byte("exec"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("text"), 0o644); err != nil {
		t.Fatal(err)
	}
	executable, text := sha256.Sum256([]byte("exec")), sha256.Sum256([]byte("text"))
	want := sha256.New()
	want.Write([]byte("a/b\x00x"))
	want.Write(executable[:])
	want.Write([]byte("a.txt\x00-"))
	want.Write(text[:])
	if got, err := treeDigest(root, []string{"a.txt", "a/b"}); err != nil || got != hex.EncodeToString(want.Sum(nil)) {
		t.Fatalf("tree digest = %q, %v, want %x", got, err, want.Sum(nil))
	}
}
