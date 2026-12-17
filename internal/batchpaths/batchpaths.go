// Package batchpaths checks that batch jobs can run independently.
package batchpaths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Job struct {
	Input   string
	Outputs []string
}

// Check rejects conflicting paths before any jobs start. Projects already
// reject in-place jobs at this boundary. WAV jobs handle those at publication.
func Check(jobs []Job, rejectInPlace bool) error {
	type path struct {
		job      int
		name     string
		identity identity
	}
	var outputs []path
	for index, job := range jobs {
		for _, name := range job.Outputs {
			if name != "" {
				outputs = append(outputs, path{index, name, identify(name, false)})
			}
		}
	}
	if len(outputs) == 0 {
		return nil
	}

	var inputs []path
	for index, job := range jobs {
		if job.Input != "" {
			inputs = append(inputs, path{index, job.Input, identify(job.Input, true)})
		}
	}
	for index, output := range outputs {
		for _, earlier := range outputs[:index] {
			if output.identity.same(earlier.identity) {
				return fmt.Errorf("duplicate output path %q in jobs %d and %d", output.name, earlier.job+1, output.job+1)
			}
		}
		for _, input := range inputs {
			if output.job == input.job && !rejectInPlace {
				continue
			}
			if !output.identity.same(input.identity) {
				continue
			}
			if output.job == input.job {
				return fmt.Errorf("job %d output %q is also its input project", output.job+1, output.name)
			}
			return fmt.Errorf("job %d output %q overlaps job %d input %q. Submit dependent stages as sequential requests",
				output.job+1, output.name, input.job+1, input.name)
		}
	}
	return nil
}

type identity struct {
	anchor          os.FileInfo
	suffix          string
	caseInsensitive bool
	fallback        string
}

func (a identity) same(b identity) bool {
	if a.anchor == nil || b.anchor == nil {
		return a.fallback == b.fallback
	}
	return os.SameFile(a.anchor, b.anchor) &&
		(a.suffix == b.suffix || (a.caseInsensitive && b.caseInsensitive && strings.EqualFold(a.suffix, b.suffix)))
}

// An existing path is identified by its file identity. For a future path,
// record the nearest existing ancestor and the remaining names. Inputs follow
// final symlinks, including dangling ones, since publishing the target can
// make the input readable. Outputs publish a new directory entry.
func identify(name string, followLeaf bool) identity {
	fallback, err := filepath.Abs(name)
	if err != nil {
		fallback = name
	}
	result := identity{fallback: fallback}
	prefix, suffix := name, ""
	separator := string(filepath.Separator)
	links := 0
	for {
		info, err := os.Lstat(prefix)
		switch {
		case err == nil:
			if info.Mode()&os.ModeSymlink != 0 && (followLeaf || suffix != "") {
				target, err := os.Readlink(prefix)
				if err != nil || links == 40 {
					return result
				}
				if !filepath.IsAbs(target) {
					parent, _ := filepath.Split(prefix)
					target = parent + target
				}
				prefix = target
				if suffix != "" {
					prefix += separator + suffix
					suffix = ""
				}
				links++
				continue
			}
			result.anchor = info
			if suffix != "" {
				result.suffix, result.caseInsensitive = volumeName(prefix, filepath.Clean(suffix))
			}
			return result
		case errors.Is(err, os.ErrNotExist):
			parent, leaf := filepath.Split(prefix)
			if leaf == "" {
				return result
			}
			if suffix == "" {
				suffix = leaf
			} else {
				suffix = leaf + separator + suffix
			}
			// Keep raw spelling when checking ancestors so a ".." after
			// a symlink is interpreted by the filesystem.
			prefix = strings.TrimRight(parent, separator)
			if prefix == "" {
				prefix = "."
				if parent != "" {
					prefix = separator
				}
			}
		default:
			// Leave inaccessible or invalid paths to the engine's usual
			// per-job checks while still catching exact path conflicts.
			return result
		}
	}
}
