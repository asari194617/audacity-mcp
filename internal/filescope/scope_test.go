package filescope

import (
	"context"
	"errors"
	"io"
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

func TestOutputPreservesClassifiableConflictsAndCancellation(t *testing.T) {
	dir := t.TempDir()
	policy, err := New(nil, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	path := filepath.Join(dir, "existing.wav")
	if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := policy.OpenOutput(path)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	build := func(w io.Writer) error {
		_, err := io.WriteString(w, "new")
		return err
	}
	for _, err := range []error{output.CheckNew(), output.Publish(t.Context(), build)} {
		if !errors.Is(err, os.ErrExist) || strings.Contains(err.Error(), dir) {
			t.Fatal(err)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "existing" {
		t.Fatal(string(data), err)
	}

	pending := filepath.Join(dir, "pending.aup4")
	output, err = policy.OpenOutput(pending)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	if err := os.WriteFile(pending+"-wal", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := output.CheckNew("-wal"); !errors.Is(err, os.ErrExist) || strings.Contains(err.Error(), dir) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := output.PublishWithHook(ctx, build, cancel); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(pending); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
	if _, _, err := policy.OpenInput(path); !errors.Is(err, ErrOutsideRoots) || strings.Contains(err.Error(), dir) {
		t.Fatal(err)
	}
}
