package filescope

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPolicyReadsOnlyWithinConfiguredRoots(t *testing.T) {
	dir := t.TempDir()
	read, other := filepath.Join(dir, "workspace"), filepath.Join(dir, "workspace-other")
	for _, path := range []string{read, other} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "tone.wav"), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rootAlias := filepath.Join(dir, "workspace-alias")
	for path, target := range map[string]string{
		rootAlias:                           read,
		filepath.Join(read, "relative.wav"): "tone.wav",
		filepath.Join(read, "outside.wav"):  "../workspace-other/tone.wav",
		filepath.Join(read, "absolute.wav"): filepath.Join(read, "tone.wav"),
	} {
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	policy, err := New([]string{rootAlias}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()

	resolved, err := filepath.EvalSymlinks(rootAlias)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(rootAlias, "tone.wav"), filepath.Join(resolved, "relative.wav")} {
		file, info, err := policy.OpenInput(path)
		if err != nil || info.Size() != 7 {
			t.Fatal(path, info, err)
		}
		file.Close()
	}
	for _, path := range []string{
		"tone.wav", filepath.Join(other, "tone.wav"), read + "/../workspace/tone.wav",
		filepath.Join(rootAlias, "outside.wav"), filepath.Join(rootAlias, "absolute.wav"),
	} {
		if _, _, err := policy.OpenInput(path); err == nil || !strings.Contains(err.Error(), "filesystem scope") {
			t.Fatal(path, err)
		}
	}
	if _, err := policy.OpenOutput(filepath.Join(read, "new.wav")); err == nil || !strings.Contains(err.Error(), "outside configured roots") {
		t.Fatal(err)
	}
}

func TestPolicyRejectsUnavailableRoots(t *testing.T) {
	read := t.TempDir()
	path := filepath.Join(read, "file")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"relative", filepath.Join(read, "missing"), path} {
		policy, err := New([]string{read}, []string{invalid})
		if policy != nil || err == nil || !strings.Contains(err.Error(), "--output-root") {
			t.Fatal(policy, err)
		}
	}
	policy, err := New(nil, []string{read})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	if _, _, err := policy.OpenInput(path); err == nil || !strings.Contains(err.Error(), "outside configured roots") {
		t.Fatal(err)
	}
	if _, err := policy.OpenOutput(filepath.Join(read, "missing", "out.wav")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
