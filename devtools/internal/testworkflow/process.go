// Package testworkflow runs black-box tests against the public executables.
package testworkflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CLIOptions describes the expected process result and where to decode stdout.
type CLIOptions struct {
	Input          string
	Environment    []string
	Dir            string
	Status         int
	StderrContains string
	NoJSON         bool
	Result         any
}

func RunCLI(cli string, args []string, opts CLIOptions) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, cli, args...)
	command.Env = opts.Environment
	command.Dir = opts.Dir
	command.Stdin = strings.NewReader(opts.Input)
	var diagnostics bytes.Buffer
	command.Stderr = &diagnostics
	stdout, err := command.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%v: %w", command.Args, ctx.Err())
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return nil, fmt.Errorf("%v: %w", command.Args, err)
	}
	if status := command.ProcessState.ExitCode(); status != opts.Status {
		return nil, fmt.Errorf("%v: exit = %d, want %d\nstdout: %s\nstderr: %s", command.Args, status, opts.Status, stdout, &diagnostics)
	}
	stderr := diagnostics.String()
	if (opts.StderrContains == "" && stderr != "") ||
		(opts.StderrContains != "" && !strings.Contains(stderr, opts.StderrContains)) {
		return nil, fmt.Errorf("%v: unexpected stderr %q, wanted %q", command.Args, stderr, opts.StderrContains)
	}
	if opts.NoJSON {
		if len(stdout) != 0 {
			return nil, fmt.Errorf("%v: unexpected stdout %q", command.Args, stdout)
		}
		return nil, nil
	}
	var value map[string]any
	target := opts.Result
	if target == nil {
		target = &value
	}
	if err := json.Unmarshal(stdout, target); err != nil {
		return nil, fmt.Errorf("%v: decode %q: %w", command.Args, stdout, err)
	}
	return value, nil
}

func TemporaryDirectory(prefix string) (string, error) {
	root, err := os.MkdirTemp("", prefix)
	if err != nil {
		return "", err
	}
	directory, err := filepath.EvalSymlinks(root)
	if err != nil {
		os.Remove(root)
		return "", err
	}
	return directory, nil
}
