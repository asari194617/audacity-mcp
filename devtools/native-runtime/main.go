package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const workerName = "audacity-project-worker"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "package":
			if len(args) == 7 && args[5] == "--qt-licenses" {
				return packageRuntime(args[1], args[2], args[3], args[4], args[6])
			}
		case "inventory":
			if len(args) == 5 {
				return writeInventory(args[1], args[2], args[3], args[4])
			}
		case "overlay":
			if len(args) == 3 {
				return writeOverlay(args[1], args[2])
			}
		}
	}
	return errors.New("usage: native-runtime package WORKER QT_PREFIX ARCHIVE NOTICES --qt-licenses DIR\n" +
		"       native-runtime inventory AUDACITY_SOURCE BUILD_DIR QT_PREFIX OUTPUT\n" +
		"       native-runtime overlay PAYLOAD_DIR OUTPUT")
}

func writeOverlay(payload, output string) error {
	payload, err := canonicalPath(payload)
	if err != nil {
		return err
	}
	projects, err := canonicalPath("internal/projects")
	if err != nil {
		return err
	}
	overlay := struct{ Replace map[string]string }{Replace: make(map[string]string)}
	for _, name := range []string{"runtime.tar.gz", "runtime-notices.txt"} {
		overlay.Replace[filepath.Join(projects, name)] = filepath.Join(payload, name)
	}
	return writeJSON(output, overlay)
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0644)
}

func command(name string, args ...string) (string, error) {
	process := exec.Command(name, args...)
	output, err := process.Output()
	return strings.TrimSpace(string(output)), commandError(process, err)
}

func commandError(process *exec.Cmd, err error) error {
	if err == nil {
		return nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		return fmt.Errorf("%s: %w: %s", process, err, strings.TrimSpace(string(exit.Stderr)))
	}
	return fmt.Errorf("%s: %w", process, err)
}

func canonicalPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func relativeWithin(root, path string) (string, bool) {
	relative, err := filepath.Rel(root, path)
	return relative, err == nil && filepath.IsLocal(relative)
}

func isSystemLibrary(path string) bool {
	return strings.HasPrefix(path, "/usr/lib/") || strings.HasPrefix(path, "/System/Library/")
}

func cleanRuntimeEnvironment() []string {
	var environment []string
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "DYLD_") && !strings.HasPrefix(entry, "QT_") {
			environment = append(environment, entry)
		}
	}
	return environment
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func sortedKeys[V any](values map[string]V) []string {
	return slices.Sorted(maps.Keys(values))
}

func copyFile(from, to string, mode os.FileMode) error {
	input, err := os.Open(from)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(output, input)
	return errors.Join(err, output.Close())
}
