package projects

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/filescope"
)

var sqliteSidecars = []string{"-wal", "-shm", "-journal"}

var errProjectSidecar = errors.New("project input has a SQLite sidecar; close the project in Audacity if open, or use a new checkpointed copy")

// For unrestricted inspection, keep clean source databases clean. Preserve the
// existing SQLite backup path for sources that already have sidecars, since
// committed WAL pages may contain data not yet in the main database.
func localInspectionInput(ctx context.Context, source, scratch string) (string, error) {
	resolved, err := filepath.EvalSymlinks(source)
	if err != nil {
		return "", diagnostic.FileError("resolve project input for inspection", err)
	}
	parent, err := os.OpenRoot(filepath.Dir(resolved))
	if err != nil {
		return "", diagnostic.FileError("open project inspection input directory", err)
	}
	defer parent.Close()
	name := filepath.Base(resolved)
	if err := checkSourceSidecars(parent, name); errors.Is(err, errProjectSidecar) {
		return source, nil
	} else if err != nil {
		return "", err
	}

	// Once a source has been found clean, copyClosedProject also checks for
	// sidecars and file changes before and after copying. A failed copy must
	// not fall back to opening the original database.
	directory := filepath.Join(scratch, "inspection-input")
	if err := os.Mkdir(directory, 0700); err != nil {
		return "", diagnostic.FileError("create project inspection input directory", err)
	}
	destination := filepath.Join(directory, filepath.Base(source))
	if err := copyClosedProject(ctx, parent, name, destination); err != nil {
		return "", err
	}
	return destination, nil
}

// SQLite opens a private copy in scoped mode so it cannot create auxiliary
// files in the input directory. Copy only a closed, checkpointed database.
func copyScopedProject(ctx context.Context, policy *filescope.Policy, input, destination string) error {
	parent, name, err := policy.OpenInputDirectory(input)
	if err != nil {
		return err
	}
	defer parent.Close()
	return copyClosedProject(ctx, parent, name, destination)
}

func copyClosedProject(ctx context.Context, parent *os.Root, name, destination string) error {
	return readClosedProject(parent, name, func(source *os.File) error {
		copy, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return diagnostic.FileError("create private project copy", err)
		}
		defer copy.Close()
		if err := copyWithContext(ctx, copy, source); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return diagnostic.FileError("copy project input", err)
		}
		if err := copy.Close(); err != nil {
			return diagnostic.FileError("close private project copy", err)
		}
		return nil
	})
}

// readClosedProject pins and validates a closed project throughout a read.
func readClosedProject(parent *os.Root, name string, read func(*os.File) error) error {
	info, err := parent.Lstat(name)
	if err != nil {
		return diagnostic.FileError("inspect closed project input", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("closed project input must be a regular file; use the project path directly")
	}
	if err := checkSourceSidecars(parent, name); err != nil {
		return err
	}
	source, opened, err := filescope.OpenRegular(parent, name)
	if err != nil {
		return diagnostic.FileError("open closed project input", err)
	}
	defer source.Close()
	if !os.SameFile(info, opened) {
		return errors.New("project input changed before copying")
	}
	if err := read(source); err != nil {
		return err
	}
	after, err := parent.Lstat(name)
	if err != nil {
		return diagnostic.FileError("recheck project input", err)
	}
	if !os.SameFile(opened, after) || opened.Size() != after.Size() || !opened.ModTime().Equal(after.ModTime()) {
		return errors.New("project input changed while copying; close it in Audacity and retry")
	}
	return checkSourceSidecars(parent, name)
}

func checkSourceSidecars(parent *os.Root, name string) error {
	for _, suffix := range sqliteSidecars {
		if _, err := parent.Lstat(name + suffix); err == nil {
			return errProjectSidecar
		} else if !errors.Is(err, os.ErrNotExist) {
			return diagnostic.FileError("check project SQLite sidecar", err)
		}
	}
	return nil
}

type contextReader struct {
	ctx context.Context
	in  io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.in.Read(p)
}

func copyWithContext(ctx context.Context, dst io.Writer, source io.Reader) error {
	_, err := io.Copy(dst, contextReader{ctx, source})
	return err
}
