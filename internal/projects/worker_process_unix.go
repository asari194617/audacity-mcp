//go:build darwin || linux

package projects

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func configureWorkerCancellation(cmd *exec.Cmd) {
	// The worker group also includes any helpers that inherit its streams or
	// staged output paths. Stop them before cleaning up the job directory.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
