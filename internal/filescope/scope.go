// Package filescope constrains headless job paths to operator-selected directories.
package filescope

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var ErrOutsideRoots = errors.New("filesystem scope: path is outside configured roots")

// pathError preserves classification without exposing host paths in tool results.
type pathError struct {
	message string
	cause   error
}

func (err pathError) Error() string { return err.message }
func (err pathError) Unwrap() error { return err.cause }

type allowedRoot struct {
	configured string
	resolved   string
	dir        *os.Root
}

// Policy holds open root directories for the lifetime of the MCP server.
// A nil policy preserves unrestricted host file access.
type Policy struct {
	read   []allowedRoot
	output []allowedRoot
}

type Description struct {
	Mode        string   `json:"mode"`
	ReadRoots   []string `json:"read_roots"`
	OutputRoots []string `json:"output_roots"`
}

func New(readRoots, outputRoots []string) (*Policy, error) {
	if len(readRoots) == 0 && len(outputRoots) == 0 {
		return nil, nil
	}
	p := new(Policy)
	var err error
	if p.read, err = openRoots(readRoots, "--read-root"); err == nil {
		p.output, err = openRoots(outputRoots, "--output-root")
	}
	if err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func openRoots(paths []string, flag string) ([]allowedRoot, error) {
	var roots []allowedRoot
	for _, path := range paths {
		if !absolute(path) {
			return roots, fmt.Errorf("%s %q must be absolute and contain no .. components", flag, path)
		}
		configured := filepath.Clean(path)
		resolved, err := filepath.EvalSymlinks(configured)
		if err != nil {
			return roots, fmt.Errorf("%s %q: %w", flag, path, err)
		}
		dir, err := os.OpenRoot(resolved)
		if err != nil {
			return roots, fmt.Errorf("%s %q: %w", flag, path, err)
		}
		roots = append(roots, allowedRoot{configured, resolved, dir})
	}
	return roots, nil
}

func (p *Policy) Close() {
	if p == nil {
		return
	}
	for _, roots := range [][]allowedRoot{p.read, p.output} {
		for _, root := range roots {
			root.dir.Close()
		}
	}
}

func (p *Policy) Describe() Description {
	policy := Description{Mode: "unrestricted", ReadRoots: []string{}, OutputRoots: []string{}}
	if p == nil {
		return policy
	}
	policy.Mode = "restricted"
	for _, root := range p.read {
		policy.ReadRoots = append(policy.ReadRoots, root.configured)
	}
	for _, root := range p.output {
		policy.OutputRoots = append(policy.OutputRoots, root.configured)
	}
	return policy
}

func absolute(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	for _, part := range strings.FieldsFunc(path, func(r rune) bool {
		return r < 128 && os.IsPathSeparator(byte(r))
	}) {
		if part == ".." {
			return false
		}
	}
	return true
}

func locate(roots []allowedRoot, path, operation string) (*os.Root, string, error) {
	if !absolute(path) {
		return nil, "", fmt.Errorf("filesystem scope: %s paths must be absolute and contain no .. components", operation)
	}
	clean := filepath.Clean(path)
	// Prefer the broadest matching listing so nested roots do not narrow a
	// broader grant or make symlink behavior depend on flag order.
	var matched *os.Root
	var relative string
	for _, root := range roots {
		for _, prefix := range []string{root.configured, root.resolved} {
			rel, err := filepath.Rel(prefix, clean)
			if err == nil && filepath.IsLocal(rel) && (matched == nil || len(rel) > len(relative)) {
				matched, relative = root.dir, rel
			}
		}
	}
	if matched == nil {
		return nil, "", ErrOutsideRoots
	}
	return matched, relative, nil
}

// ComparisonRoot supplies the rooted metadata operations used by batch validation.
type ComparisonRoot interface {
	Lstat(string) (os.FileInfo, error)
	Readlink(string) (string, error)
	OpenRoot(string) (*os.Root, error)
}

// PathForComparison selects the configured root for the requested operation.
// The returned view borrows the root for the lifetime of the policy.
func (p *Policy) PathForComparison(path string, output bool) (ComparisonRoot, string, error) {
	if output {
		return locate(p.output, path, "output")
	}
	return locate(p.read, path, "read")
}

// OpenInput opens an existing regular file. The caller owns the returned file.
func (p *Policy) OpenInput(path string) (*os.File, os.FileInfo, error) {
	if p == nil {
		file, info, err := OpenRegular(nil, path)
		if err != nil {
			return nil, nil, pathError{"cannot open a regular input file", err}
		}
		return file, info, nil
	}
	root, name, err := locate(p.read, path, "read")
	if err != nil {
		return nil, nil, err
	}
	file, info, err := OpenRegular(root, name)
	if err != nil {
		return nil, nil, pathError{"filesystem scope: cannot open a regular input file within the read root", err}
	}
	return file, info, nil
}

// OpenRegular checks the opened descriptor as well as the initial metadata.
// A nil root selects the unrestricted host filesystem.
func OpenRegular(root *os.Root, path string) (*os.File, os.FileInfo, error) {
	stat, open := os.Stat, os.OpenFile
	if root != nil {
		stat, open = root.Stat, root.OpenFile
	}
	info, err := stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("input must be a regular file")
	}
	file, err := open(path, regularReadFlags, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err = file.Stat()
	if err == nil && info.Mode().IsRegular() {
		return file, info, nil
	}
	file.Close()
	if err == nil {
		err = errors.New("input must be a regular file")
	}
	return nil, nil, err
}

// OpenInputDirectory returns a scoped parent for operations that must see an
// input and adjacent files together. The caller owns the returned handle.
func (p *Policy) OpenInputDirectory(path string) (*os.Root, string, error) {
	return openParent(p.read, path, "read")
}

func openParent(roots []allowedRoot, path, operation string) (*os.Root, string, error) {
	root, name, err := locate(roots, path, operation)
	if err != nil {
		return nil, "", err
	}
	if name == "." {
		return nil, "", fmt.Errorf("filesystem scope: %s path must name a file under a configured root", operation)
	}
	parent, err := root.OpenRoot(filepath.Dir(name))
	if err != nil {
		return nil, "", pathError{fmt.Sprintf("filesystem scope: cannot open the %s directory within a configured root", operation), err}
	}
	return parent, filepath.Base(name), nil
}

// Output pins the parent of a destination. Staging and publication share it.
type Output struct {
	parent *os.Root
	name   string
}

// OpenOutput requires an existing parent. The caller owns the returned handle.
func (p *Policy) OpenOutput(path string) (*Output, error) {
	parent, name, err := openParent(p.output, path, "output")
	if err != nil {
		return nil, err
	}
	return &Output{parent, name}, nil
}

func (o *Output) Close() {
	o.parent.Close()
}

// CheckNew also checks any names the caller reserves next to its destination.
func (o *Output) CheckNew(suffixes ...string) error {
	for _, suffix := range append([]string{""}, suffixes...) {
		if _, err := o.parent.Lstat(o.name + suffix); err == nil {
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
