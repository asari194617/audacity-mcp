package main

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
)

type loadCommands struct {
	libraries []string
	rpaths    []string
}

func readLoadCommands(path, arch string) (loadCommands, error) {
	output, err := command("otool", "-arch", arch, "-l", path)
	if err != nil {
		return loadCommands{}, err
	}
	var commands loadCommands
	var kind string
	for line := range strings.SplitSeq(output, "\n") {
		field, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		if field == "cmd" {
			kind = value
			continue
		}
		if end := strings.LastIndex(value, " (offset "); end >= 0 {
			value = value[:end]
		}
		switch kind {
		case "LC_LOAD_DYLIB", "LC_LOAD_WEAK_DYLIB", "LC_REEXPORT_DYLIB", "LC_LOAD_UPWARD_DYLIB", "LC_LAZY_LOAD_DYLIB":
			if field == "name" {
				commands.libraries = append(commands.libraries, value)
			}
		case "LC_RPATH":
			if field == "path" {
				commands.rpaths = append(commands.rpaths, value)
			}
		}
	}
	return commands, nil
}

func loaderPath(path, loader, executable string) string {
	if suffix, found := strings.CutPrefix(path, "@loader_path/"); found {
		return filepath.Join(filepath.Dir(loader), suffix)
	}
	if suffix, found := strings.CutPrefix(path, "@executable_path/"); found {
		return filepath.Join(filepath.Dir(executable), suffix)
	}
	return path
}

func locateLibrary(reference, loader, executable string, rpaths, allowed []string) (string, error) {
	var candidates []string
	if name, found := strings.CutPrefix(reference, "@rpath/"); found {
		for _, path := range rpaths {
			candidates = append(candidates, filepath.Join(path, name))
		}
	} else {
		candidates = []string{loaderPath(reference, loader, executable)}
	}
	for _, candidate := range candidates {
		if !isFile(candidate) {
			continue
		}
		resolved, err := canonicalPath(candidate)
		if err != nil {
			return "", err
		}
		for _, root := range allowed {
			if _, inside := relativeWithin(root, resolved); inside {
				return resolved, nil
			}
		}
		return "", fmt.Errorf("dependency is outside the Audacity and Qt builds: %s", resolved)
	}
	return "", fmt.Errorf("%s cannot resolve %s", filepath.Base(loader), reference)
}

func framework(path string) string {
	for dir := filepath.Dir(path); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if strings.HasSuffix(dir, ".framework") {
			return filepath.Base(dir)
		}
	}
	return ""
}

type runtimeFile struct {
	rpaths       []string
	dependencies map[string]string
	target       string
}

func discoverRuntime(worker, qt, arch, destination string) (map[string]runtimeFile, error) {
	executable, err := readLoadCommands(worker, arch)
	if err != nil {
		return nil, err
	}
	allowed := []string{filepath.Dir(filepath.Dir(worker)), qt}
	pending := []string{worker}
	files := make(map[string]runtimeFile)
	targets := make(map[string]string)
	for len(pending) > 0 {
		path := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if _, visited := files[path]; visited {
			continue
		}
		loads, err := readLoadCommands(path, arch)
		if err != nil {
			return nil, err
		}
		search := make([]string, 0, len(loads.rpaths)+len(executable.rpaths))
		for _, item := range loads.rpaths {
			search = append(search, loaderPath(item, path, worker))
		}
		for _, item := range executable.rpaths {
			search = append(search, loaderPath(item, worker, worker))
		}
		dependencies := make(map[string]string)
		for _, name := range loads.libraries {
			if isSystemLibrary(name) {
				continue
			}
			target, err := locateLibrary(name, path, worker, search, allowed)
			if err != nil {
				return nil, err
			}
			dependencies[name] = target
			pending = append(pending, target)
		}
		target := filepath.Join(destination, "lib", framework(path), filepath.Base(path))
		if path == worker {
			target = filepath.Join(destination, workerName)
		}
		if other, exists := targets[target]; exists {
			return nil, fmt.Errorf("worker dependencies have colliding file names: %s and %s", other, path)
		}
		targets[target] = path
		files[path] = runtimeFile{rpaths: loads.rpaths, dependencies: dependencies, target: target}
	}
	return files, nil
}

func relocate(source, arch string, file runtimeFile, files map[string]runtimeFile, isWorker bool) error {
	destination := file.target
	if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
		return err
	}
	architectures, err := command("lipo", "-archs", source)
	if err != nil {
		return err
	}
	if architectures == arch {
		err = copyFile(source, destination, 0755)
	} else {
		_, err = command("lipo", source, "-thin", arch, "-output", destination)
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(destination, 0755); err != nil {
		return err
	}
	if _, err := command("codesign", "-d", destination); err == nil {
		if _, err := command("codesign", "--remove-signature", destination); err != nil {
			return err
		}
	}
	var edits []string
	if !isWorker {
		edits = append(edits, "-id", "@rpath/"+filepath.Base(destination))
	}
	for _, original := range sortedKeys(file.dependencies) {
		relative, err := filepath.Rel(filepath.Dir(destination), files[file.dependencies[original]].target)
		if err != nil {
			return err
		}
		edits = append(edits, "-change", original, "@loader_path/"+relative)
	}
	for _, path := range file.rpaths {
		edits = append(edits, "-delete_rpath", path)
	}
	if len(edits) > 0 {
		if _, err := command("install_name_tool", append(edits, destination)...); err != nil {
			return err
		}
	}
	if _, err := command("strip", "-S", destination); err != nil {
		return err
	}
	if _, err := command("codesign", "--force", "--sign", "-", destination); err != nil {
		return err
	}
	_, err = command("codesign", "--verify", "--strict", destination)
	return err
}

func validateRuntimeFile(path, executable, arch string) error {
	loads, err := readLoadCommands(path, arch)
	if err != nil {
		return err
	}
	if len(loads.rpaths) > 0 {
		return fmt.Errorf("%s still has build-time search paths: %v", filepath.Base(path), loads.rpaths)
	}
	for _, name := range loads.libraries {
		if !isSystemLibrary(name) && (!strings.HasPrefix(name, "@loader_path/") || !isFile(loaderPath(name, path, executable))) {
			return fmt.Errorf("%s has a nonportable dependency: %s", filepath.Base(path), name)
		}
	}
	return nil
}

func packageRuntime(worker, qt, archive, notices, licenses string) error {
	worker, err := canonicalPath(worker)
	if err != nil {
		return err
	}
	qt, err = canonicalPath(qt)
	if err != nil {
		return err
	}
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x86_64"
	}
	stage, err := os.MkdirTemp("", "audacity-package-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	files, err := discoverRuntime(worker, qt, arch, stage)
	if err != nil {
		return err
	}
	var members []string
	for _, source := range sortedKeys(files) {
		file := files[source]
		if err := relocate(source, arch, file, files, source == worker); err != nil {
			return err
		}
		members = append(members, file.target)
		if framework(source) != "" {
			plist := filepath.Join(filepath.Dir(file.target), "Resources", "Info.plist")
			if err := os.MkdirAll(filepath.Dir(plist), 0755); err != nil {
				return err
			}
			if err := copyFile(filepath.Join(filepath.Dir(source), "Resources", "Info.plist"), plist, 0644); err != nil {
				return err
			}
			members = append(members, plist)
		}
	}
	executable := files[worker].target
	for _, file := range files {
		if err := validateRuntimeFile(file.target, executable, arch); err != nil {
			return err
		}
	}
	process := exec.Command(executable, "--protocol-version")
	process.Env = cleanRuntimeEnvironment()
	output, err := process.Output()
	if err != nil {
		return commandError(process, err)
	}
	if strings.TrimSpace(string(output)) != "1" {
		return fmt.Errorf("relocated worker has an unexpected protocol: %q", output)
	}
	slices.Sort(members)
	if err := writeRuntimeArchive(archive, stage, members); err != nil {
		return err
	}
	if err := writeNotices(worker, qt, files, licenses, notices); err != nil {
		return err
	}
	info, err := os.Stat(archive)
	if err != nil {
		return err
	}
	fmt.Printf("Packaged %d libraries for %s (%d bytes)\n", len(files)-1, arch, info.Size())
	return nil
}

func writeRuntimeArchive(path, root string, members []string) (err error) {
	output, err := os.Create(path)
	if err != nil {
		return err
	}
	compressed, err := gzip.NewWriterLevel(output, 6)
	if err != nil {
		return errors.Join(err, output.Close())
	}
	archive := tar.NewWriter(compressed)
	defer func() {
		err = errors.Join(err, archive.Close(), compressed.Close(), output.Close())
	}()
	for _, path := range members {
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if err := appendArchiveMember(archive, relative, path); err != nil {
			return err
		}
	}
	return nil
}

func appendArchiveMember(archive *tar.Writer, name, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	header := &tar.Header{
		Typeflag: tar.TypeReg, Name: filepath.ToSlash(name), Size: info.Size(),
		Mode: int64(info.Mode().Perm()), ModTime: time.Unix(0, 0),
	}
	if err := archive.WriteHeader(header); err != nil {
		return err
	}
	_, err = io.Copy(archive, file)
	return err
}

func writeNotices(worker, qt string, files map[string]runtimeFile, qtLicenses, path string) error {
	var modules []string
	for item := range files {
		if _, inside := relativeWithin(qt, item); inside {
			modules = append(modules, filepath.Base(item))
		}
	}
	slices.Sort(modules)
	var notices strings.Builder
	add := func(path string) error {
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(&notices, "\n--- %s ---\n%s\n", filepath.Base(path),
			strings.TrimRightFunc(strings.ToValidUTF8(string(content), "\uFFFD"), unicode.IsSpace))
		return nil
	}
	license, err := os.ReadFile("LICENSES/NativeRuntime.txt")
	if err != nil {
		return err
	}
	notices.Write(license)
	fmt.Fprintf(&notices, "\nBundled Qt libraries: %s\n", strings.Join(modules, ", "))
	notices.WriteString("\nAudacity and native runtime license texts\n")
	if err := add("LICENSES/Audacity.txt"); err != nil {
		return err
	}
	copyrightFiles, err := matchingFiles(qtLicenses, "*.txt")
	if err != nil {
		return err
	}
	if len(copyrightFiles) == 0 {
		return errors.New("Qt license texts are required")
	}
	for _, file := range copyrightFiles {
		if err := add(file); err != nil {
			return err
		}
	}
	notices.WriteString("\nAudacity native dependency notices\n")
	deps := filepath.Join(filepath.Dir(filepath.Dir(worker)), "_deps")
	depDirectories, err := os.ReadDir(deps)
	if os.IsNotExist(err) {
		err = nil
	}
	if err != nil {
		return err
	}
	for _, dependency := range depDirectories {
		directory := filepath.Join(deps, dependency.Name())
		if info, err := os.Stat(directory); err != nil || !info.IsDir() {
			continue
		}
		files, err := matchingFiles(filepath.Join(directory, "licenses"), "*")
		if err != nil {
			return err
		}
		for _, file := range files {
			fmt.Fprintf(&notices, "\nComponent: %s\n", dependency.Name())
			if err := add(file); err != nil {
				return err
			}
		}
	}
	notices.WriteString("\nQt third-party notices and source details (SPDX)\n")
	for _, module := range []string{"qtbase", "qtdeclarative"} {
		matches, err := matchingFiles(filepath.Join(qt, "sbom"), module+"-*.spdx.json")
		if err != nil {
			return err
		}
		// The standalone worker can be built with the base SDK alone.
		if module == "qtdeclarative" && len(matches) == 0 {
			continue
		}
		if len(matches) != 1 {
			return fmt.Errorf("expected one Qt SBOM for %s", module)
		}
		if err := add(matches[0]); err != nil {
			return err
		}
	}
	return os.WriteFile(path, []byte(notices.String()), 0644)
}

func matchingFiles(directory, pattern string) ([]string, error) {
	items, err := os.ReadDir(directory)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, item := range items {
		matches, err := filepath.Match(pattern, item.Name())
		if err != nil {
			return nil, err
		}
		path := filepath.Join(directory, item.Name())
		if matches && isFile(path) {
			paths = append(paths, path)
		}
	}
	return paths, nil
}
