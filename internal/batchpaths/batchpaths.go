// Package batchpaths checks that batch jobs can run independently.
package batchpaths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/asari194617/audacity-tools/internal/filescope"
)

type Job struct {
	Input            string
	AdditionalInputs []string
	Outputs          []string
}

// Check rejects conflicting paths before any jobs start. Projects already
// reject in-place jobs at this boundary. WAV jobs handle those at publication.
func Check(jobs []Job, rejectInPlace bool) error {
	return CheckScoped(jobs, rejectInPlace, nil)
}

// CheckScoped compares paths through the same pinned roots used by the jobs.
// Paths outside their applicable roots are left to per-job validation.
func CheckScoped(jobs []Job, rejectInPlace bool, policy *filescope.Policy) error {
	return FindConflicts(jobs, rejectInPlace, policy).First
}

// Conflicts retains at most one finding per job, even if many paths coincide.
type Conflicts struct {
	First error
	ByJob []error
}

func (c *Conflicts) add(a, b int, err error) {
	if c.First == nil {
		c.First = err
	}
	for _, index := range []int{a, b} {
		if c.ByJob[index] == nil {
			c.ByJob[index] = err
		}
	}
}

func FindConflicts(jobs []Job, rejectInPlace bool, policy *filescope.Policy) Conflicts {
	if policy == nil {
		return check(jobs, rejectInPlace, func(name string, output, additional bool) identity {
			fallback, err := filepath.Abs(name)
			if err != nil {
				fallback = name
			}
			return identify(name, fallback, !output, pathAccess{os.Lstat, os.Readlink, volumeName, false})
		})
	}
	return check(jobs, rejectInPlace, func(name string, output, additional bool) identity {
		root, relative, err := policy.PathForComparison(name, output)
		if err != nil || relative == "." {
			return identity{}
		}
		access := pathAccess{root.Lstat, root.Readlink, func(path, suffix string) (string, bool) {
			return scopedVolumeName(root, path, suffix)
		}, true}
		followLeaf := !output && (!rejectInPlace || additional)
		id := identify(relative, filepath.Clean(name), followLeaf, access)
		if !output && !followLeaf && id.anchor != nil && id.anchor.Mode()&os.ModeSymlink != 0 {
			// Scoped project input filenames must refer directly to the database.
			return identity{}
		}
		return id
	})
}

func check(jobs []Job, rejectInPlace bool, lookup func(string, bool, bool) identity) Conflicts {
	conflicts := Conflicts{ByJob: make([]error, len(jobs))}
	type path struct {
		job      int
		identity identity
	}
	var outputs []path
	for index, job := range jobs {
		for _, name := range job.Outputs {
			if name != "" {
				outputs = append(outputs, path{index, lookup(name, true, false)})
			}
		}
	}
	if len(outputs) == 0 {
		return conflicts
	}

	var inputs []path
	for index, job := range jobs {
		if job.Input != "" {
			inputs = append(inputs, path{index, lookup(job.Input, false, false)})
		}
		for _, name := range job.AdditionalInputs {
			if name != "" {
				inputs = append(inputs, path{index, lookup(name, false, true)})
			}
		}
	}
	for index, output := range outputs {
		for _, earlier := range outputs[:index] {
			if output.identity.same(earlier.identity) {
				conflicts.add(earlier.job, output.job, fmt.Errorf("duplicate output path in jobs %d and %d", earlier.job+1, output.job+1))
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
				conflicts.add(output.job, input.job, fmt.Errorf("job %d output is also its input project", output.job+1))
				continue
			}
			conflicts.add(output.job, input.job, fmt.Errorf("job %d output overlaps job %d input. Submit dependent stages as sequential requests",
				output.job+1, input.job+1))
		}
	}
	return conflicts
}

type identity struct {
	anchor          os.FileInfo
	suffix          string
	caseInsensitive bool
	fallback        string
}

func (a identity) same(b identity) bool {
	if a.anchor == nil || b.anchor == nil {
		return a.fallback != "" && a.fallback == b.fallback
	}
	return os.SameFile(a.anchor, b.anchor) &&
		(a.suffix == b.suffix || (a.caseInsensitive && b.caseInsensitive && strings.EqualFold(a.suffix, b.suffix)))
}

type pathAccess struct {
	lstat      func(string) (os.FileInfo, error)
	readlink   func(string) (string, error)
	volumeName func(string, string) (string, bool)
	scoped     bool
}

// An existing path is identified by its file identity. For a future path,
// record the nearest existing ancestor and the remaining names. Inputs follow
// final symlinks, including dangling ones, since publishing the target can
// make the input readable. Outputs publish a new directory entry.
func identify(name, fallback string, followLeaf bool, access pathAccess) identity {
	result := identity{fallback: fallback}
	prefix, suffix := name, ""
	separator := string(filepath.Separator)
	links := 0
	for {
		info, err := access.lstat(prefix)
		switch {
		case err == nil:
			if info.Mode()&os.ModeSymlink != 0 && (followLeaf || suffix != "") {
				target, err := access.readlink(prefix)
				if err != nil || links == 40 {
					return result
				}
				if access.scoped && filepath.IsAbs(target) {
					return identity{}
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
			if suffix != "" {
				if !info.IsDir() {
					return result
				}
				result.suffix, result.caseInsensitive = access.volumeName(prefix, filepath.Clean(suffix))
			}
			result.anchor = info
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
			if access.scoped {
				return identity{}
			}
			// Leave inaccessible or invalid paths to the engine's usual
			// per-job checks while still catching exact path conflicts.
			return result
		}
	}
}
