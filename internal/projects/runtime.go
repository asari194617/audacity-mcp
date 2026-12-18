package projects

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const workerName = "audacity-project-worker"

// WorkerRuntime owns one private copy of the bundled native runtime.
type WorkerRuntime struct {
	worker string
	mu     sync.Mutex
	dir    string
}

func DefaultWorker() string {
	if worker := os.Getenv("AUDACITY_PROJECT_WORKER"); worker != "" {
		return worker
	}
	if executable, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(executable), workerName)
	}
	return workerName
}

// RuntimeBundled reports what was embedded at build time, independent of
// worker overrides and without extracting or launching the worker.
func RuntimeBundled() bool {
	return runtimeArchive != ""
}

func NewWorkerRuntime() *WorkerRuntime {
	override := os.Getenv("AUDACITY_PROJECT_WORKER")
	if override == "" && !RuntimeBundled() {
		override = DefaultWorker()
	}
	return &WorkerRuntime{worker: override}
}

// Close removes the private runtime after the launcher has finished using it.
func (r *WorkerRuntime) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dir != "" {
		_ = os.RemoveAll(r.dir)
		r.dir = ""
	}
}

func (e *Engine) workerPath() (string, error) {
	if e.runtime == nil {
		return e.worker, nil
	}
	return e.runtime.path()
}

func (r *WorkerRuntime) path() (string, error) {
	if r.worker != "" {
		return r.worker, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dir == "" {
		dir, err := unpackRuntime(runtimeArchive)
		if err != nil {
			return "", fmt.Errorf("prepare embedded Audacity runtime: %w", err)
		}
		r.dir = dir
	}
	return filepath.Join(r.dir, workerName), nil
}

func WriteRuntimeNotices(out io.Writer) error {
	if runtimeNotices == "" {
		return errors.New("this build has no embedded Audacity project runtime")
	}
	_, err := io.WriteString(out, runtimeNotices)
	return err
}

func unpackRuntime(archive string) (dir string, err error) {
	compressed, err := gzip.NewReader(strings.NewReader(archive))
	if err != nil {
		return "", err
	}
	defer compressed.Close()

	root, err := os.MkdirTemp("", "audacity-runtime-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(root)
		}
	}()
	foundWorker := false
	reader := tar.NewReader(compressed)
	for {
		entry, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		mode, err := runtimeFileMode(entry)
		if err != nil {
			return "", err
		}
		foundWorker = foundWorker || entry.Name == workerName
		path := filepath.Join(root, entry.Name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return "", err
		}
		if err := unpackMember(path, mode, reader); err != nil {
			return "", err
		}
	}
	if !foundWorker {
		return "", errors.New("embedded runtime has no project worker")
	}
	return root, nil
}

func runtimeFileMode(entry *tar.Header) (os.FileMode, error) {
	name := entry.Name
	if entry.Typeflag != tar.TypeReg || !filepath.IsLocal(name) || filepath.Clean(name) != name {
		return 0, fmt.Errorf("invalid runtime member %q", name)
	}
	if name == workerName {
		return 0700, nil
	}
	parts := strings.Split(name, "/")
	if parts[0] == "lib" && len(parts) == 2 && strings.HasSuffix(parts[1], ".dylib") {
		return 0600, nil
	}
	if parts[0] == "lib" && len(parts) >= 3 && strings.HasSuffix(parts[1], ".framework") {
		if len(parts) == 3 && parts[2]+".framework" == parts[1] {
			return 0600, nil
		}
		if len(parts) == 4 && parts[2] == "Resources" && parts[3] == "Info.plist" {
			return 0600, nil
		}
	}
	return 0, fmt.Errorf("unexpected runtime member %q", name)
}

func unpackMember(path string, mode os.FileMode, data io.Reader) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, data)
	return errors.Join(err, file.Close())
}
