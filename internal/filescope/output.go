package filescope

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Output pins the parent of a destination. Staging and publication share it.
type Output struct {
	parent *os.Root
	name   string
}

// OpenOutput requires an existing parent. The caller owns the returned handle.
func (p *Policy) OpenOutput(path string) (*Output, error) {
	if p == nil {
		parent, err := p.OpenDirectory(filepath.Dir(path), true)
		if err != nil {
			return nil, err
		}
		return &Output{parent, filepath.Base(path)}, nil
	}
	parent, name, err := openParent(p.output, path, "output")
	if err != nil {
		return nil, err
	}
	return &Output{parent, name}, nil
}

func (o *Output) Close() {
	o.parent.Close()
}

// CheckNew checks that the destination and its companion names are unoccupied.
func (o *Output) CheckNew(suffixes ...string) error {
	return checkNew(o.parent.Lstat, o.name, suffixes)
}

// CheckNewLocal performs the same check for an unrestricted destination.
func CheckNewLocal(path string, suffixes ...string) error {
	return checkNew(os.Lstat, path, suffixes)
}

func checkNew(lstat func(string) (os.FileInfo, error), name string, suffixes []string) error {
	for _, suffix := range append([]string{""}, suffixes...) {
		if _, err := lstat(name + suffix); err == nil {
			if suffix != "" {
				return pathError{"a SQLite sidecar for the output already exists", os.ErrExist}
			}
			return pathError{"output already exists", os.ErrExist}
		} else if !errors.Is(err, os.ErrNotExist) {
			return pathError{"cannot check the output destination", err}
		}
	}
	return nil
}

func (o *Output) Publish(ctx context.Context, build func(io.Writer) error, companionSuffixes ...string) error {
	return o.PublishWithHook(ctx, build, nil, companionSuffixes...)
}

// PublishWithHook runs beforeLink after staging and destination companion
// checks, immediately before the final cancellation check and publication.
func (o *Output) PublishWithHook(ctx context.Context, build func(io.Writer) error, beforeLink func(), companionSuffixes ...string) error {
	dir := ".audacity-mcp-" + rand.Text()
	if err := o.parent.Mkdir(dir, 0700); err != nil {
		return pathError{"cannot create an output staging directory", err}
	}
	defer o.parent.RemoveAll(dir)
	staged := filepath.Join(dir, "staged")
	file, err := o.parent.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return pathError{"cannot open the output staging file", err}
	}
	defer file.Close()
	if err := build(file); err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return pathError{"cannot build the staged output", err}
		}
		return err
	}
	if err := file.Close(); err != nil {
		return pathError{"cannot close the staged output", err}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(companionSuffixes) != 0 {
		if err := o.CheckNew(companionSuffixes...); err != nil {
			return err
		}
	}
	if beforeLink != nil {
		beforeLink()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := o.parent.Link(staged, o.name); err != nil {
		if errors.Is(err, os.ErrExist) {
			return pathError{"output already exists", err}
		}
		return pathError{"cannot publish the staged output", err}
	}
	return nil
}
