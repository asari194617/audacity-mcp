// Package filescope constrains headless job paths to operator-selected directories.
package filescope

import (
	"errors"
	"fmt"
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

// OpenDirectory opens a caller-selected existing directory within the read or
// output grant. The caller owns the returned handle.
func (p *Policy) OpenDirectory(path string, output bool) (*os.Root, error) {
	if p == nil {
		root, err := os.OpenRoot(path)
		if err != nil {
			return nil, pathError{"cannot open a directory", err}
		}
		return root, nil
	}
	roots, operation := p.read, "read"
	if output {
		roots, operation = p.output, "output"
	}
	root, name, err := locate(roots, path, operation)
	if err != nil {
		return nil, err
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, pathError{"filesystem scope: cannot open a directory within the " + operation + " root", err}
	}
	return dir, nil
}
