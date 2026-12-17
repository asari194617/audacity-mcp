//go:build !darwin && !linux

package projects

import "os/exec"

// Keep exec.CommandContext's worker cancellation on other platforms.
func configureWorkerCancellation(_ *exec.Cmd) {}
