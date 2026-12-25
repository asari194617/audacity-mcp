package buildsource

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var submoduleStatus = regexp.MustCompile(`^ ([0-9a-f]{40}) (.+?)(?: \(.*\))?$`)

// Verify checks the configured source identity. Packaging requires a Git checkout
// with the pinned submodules and returns the NUL-delimited tracked file list.
func Verify(source string, pin AudacityPin, packaging bool) ([]byte, error) {
	root, err := resolve(source)
	if err != nil {
		return nil, err
	}
	var list []byte
	var paths []string
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		toplevel, err := git(root, "rev-parse", "--show-toplevel")
		if err != nil {
			return nil, err
		}
		top, err := resolve(strings.TrimRight(string(toplevel), "\r\n"))
		if err != nil {
			return nil, err
		}
		revision, err := git(root, "rev-parse", "--verify", "HEAD^{commit}")
		if err != nil {
			return nil, err
		}
		if top != root || strings.TrimSpace(string(revision)) != pin.Revision {
			return nil, fmt.Errorf("Expected Audacity %s at %s", pin.Version, pin.Revision)
		}
		if !packaging {
			return nil, nil
		}
		actual, err := gitSubmodules(root, git)
		if err != nil {
			return nil, err
		}
		if !maps.Equal(actual, pin.Submodules) {
			return nil, errors.New("initialize the pinned Audacity submodules before packaging")
		}
		list, err = git(root, "ls-files", "--cached", "--recurse-submodules", "-z")
		if err != nil {
			return nil, err
		}
		paths = trackedPaths(list)
	} else if !os.IsNotExist(err) {
		return nil, err
	} else if packaging {
		return nil, errors.New("packaging requires the pinned Audacity Git checkout")
	} else {
		// An extracted source directory can sit inside an unrelated checkout.
		// Select Git mode only from metadata in the source directory itself.
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				name, err := filepath.Rel(root, path)
				if err != nil {
					return err
				}
				paths = append(paths, filepath.ToSlash(name))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	actual, err := treeDigest(root, paths)
	if err != nil {
		return nil, err
	}
	if actual != pin.TreeSHA256 {
		return nil, fmt.Errorf("Audacity source SHA-256 mismatch for %s: %s", pin.Revision, actual)
	}
	return list, nil
}

func AudacityPins(source, version string) (AudacityPin, error) {
	return audacityPins(source, version, git)
}

func audacityPins(source, version string, runGit func(string, ...string) ([]byte, error)) (AudacityPin, error) {
	submodules, err := gitSubmodules(source, runGit)
	if err != nil {
		return AudacityPin{}, err
	}
	if submodules["muse"] == "" || submodules["muse_deps"] == "" {
		return AudacityPin{}, errors.New("Audacity release does not contain the expected Muse submodules")
	}
	files, err := runGit(source, "ls-files", "--cached", "--recurse-submodules", "-z")
	if err != nil {
		return AudacityPin{}, err
	}
	revision, err := runGit(source, "rev-parse", "HEAD^{commit}")
	if err != nil {
		return AudacityPin{}, err
	}
	digest, err := treeDigest(source, trackedPaths(files))
	if err != nil {
		return AudacityPin{}, err
	}
	return AudacityPin{
		Version:    version,
		Revision:   strings.TrimSpace(string(revision)),
		Submodules: submodules,
		TreeSHA256: digest,
	}, nil
}

func resolve(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func git(root string, args ...string) ([]byte, error) {
	command := exec.Command("git", append([]string{"-C", root}, args...)...)
	command.Stderr = os.Stderr
	return command.Output()
}

func gitSubmodules(root string, runGit func(string, ...string) ([]byte, error)) (map[string]string, error) {
	output, err := runGit(root, "submodule", "status", "--recursive")
	if err != nil {
		return nil, err
	}
	submodules := make(map[string]string)
	for line := range strings.SplitSeq(strings.TrimRight(string(output), "\r\n"), "\n") {
		if line == "" {
			continue
		}
		parts := submoduleStatus.FindStringSubmatch(line)
		if parts == nil {
			return nil, fmt.Errorf("Audacity submodule is not at its pinned revision: %s", line)
		}
		submodules[parts[2]] = parts[1]
	}
	return submodules, nil
}

func trackedPaths(list []byte) []string {
	paths := strings.Split(string(list), "\x00")
	return slices.DeleteFunc(paths, func(path string) bool { return path == "" })
}

func treeDigest(root string, paths []string) (string, error) {
	// The original digest sorts by path component, not by the raw path string.
	// For example, "a/b" comes before "a.txt".
	slices.SortFunc(paths, func(a, b string) int {
		return slices.Compare(strings.Split(a, "/"), strings.Split(b, "/"))
	})
	digest := sha256.New()
	for _, name := range paths {
		path := filepath.Join(root, filepath.FromSlash(name))
		info, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		if info.IsDir() {
			continue
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("unexpected file type in Audacity source: %s", path)
		}
		if name == "uncrustify.cfg" {
			// Upstream copies this file into the tree during CMake configuration.
			copy, err := os.ReadFile(path)
			if err != nil {
				return "", err
			}
			original, err := os.ReadFile(filepath.Join(root, "muse", "tools", "codestyle", "uncrustify_muse.cfg"))
			if err != nil {
				return "", err
			}
			if bytes.Equal(copy, original) {
				continue
			}
		}
		fileDigest, err := digestFile(path)
		if err != nil {
			return "", err
		}
		io.WriteString(digest, name)
		mode := '-'
		if info.Mode().Perm()&0o100 != 0 {
			mode = 'x'
		}
		digest.Write([]byte{0, byte(mode)})
		digest.Write(fileDigest)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func digestFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return nil, err
	}
	return digest.Sum(nil), nil
}
