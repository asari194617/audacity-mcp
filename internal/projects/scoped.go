package projects

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/filescope"
)

var sqliteSidecars = []string{"-wal", "-shm", "-journal"}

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
			return diagnostic.FileError("create scoped project snapshot", err)
		}
		defer copy.Close()
		if err := copyWithContext(ctx, copy, source); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return diagnostic.FileError("copy scoped project input", err)
		}
		if err := copy.Close(); err != nil {
			return diagnostic.FileError("close scoped project snapshot", err)
		}
		return nil
	})
}

// readClosedProject pins and validates a closed project throughout a read.
func readClosedProject(parent *os.Root, name string, read func(*os.File) error) error {
	info, err := parent.Lstat(name)
	if err != nil {
		return diagnostic.FileError("inspect scoped project input", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("scoped project input must be a regular file; use the project path directly")
	}
	if err := checkSourceSidecars(parent, name); err != nil {
		return err
	}
	source, opened, err := filescope.OpenRegular(parent, name)
	if err != nil {
		return diagnostic.FileError("open scoped project input", err)
	}
	defer source.Close()
	if !os.SameFile(info, opened) {
		return errors.New("scoped project input changed before copying")
	}
	if err := read(source); err != nil {
		return err
	}
	after, err := parent.Lstat(name)
	if err != nil {
		return diagnostic.FileError("recheck scoped project input", err)
	}
	if !os.SameFile(opened, after) || opened.Size() != after.Size() || !opened.ModTime().Equal(after.ModTime()) {
		return errors.New("scoped project input changed while copying; close it in Audacity and retry")
	}
	return checkSourceSidecars(parent, name)
}

func checkSourceSidecars(parent *os.Root, name string) error {
	for _, suffix := range sqliteSidecars {
		if _, err := parent.Lstat(name + suffix); err == nil {
			return errors.New("scoped project input has a SQLite sidecar; close the project in Audacity and use a checkpointed copy")
		} else if !errors.Is(err, os.ErrNotExist) {
			return diagnostic.FileError("check scoped project SQLite sidecar", err)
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
