package filescope

import (
	"errors"
	"os"
	"path/filepath"
)

// CheckDestination checks the parent and prospective names without creating
// staging files or probing write access. Execution repeats all output checks.
func (p *Policy) CheckDestination(path string, suffixes ...string) error {
	if p != nil {
		output, err := p.OpenOutput(path)
		if err != nil {
			return err
		}
		defer output.Close()
		return output.CheckNew(suffixes...)
	}
	parent, _ := filepath.Split(path)
	if parent == "" {
		parent = "."
	}
	info, err := os.Stat(parent)
	if err != nil {
		return pathError{"cannot inspect the output directory", err}
	}
	if !info.IsDir() {
		return errors.New("output parent must be a directory")
	}
	return CheckNewLocal(path, suffixes...)
}
