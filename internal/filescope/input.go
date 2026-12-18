package filescope

import (
	"errors"
	"os"
)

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
