package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/asari194617/audacity-tools/devtools/internal/buildsource"
)

var dyldPathPattern = regexp.MustCompile(`(?m)^dyld\[\d+\]:\s+(?:<[^>]+>\s+)?(/.+)$`)

const sqliteMaxExpressionDepth = 1000

type prebuiltReceipt struct {
	Archive string `json:"archive"`
	SHA256  string `json:"sha256"`
	Release string `json:"release"`
}

type packageInventory struct {
	Version               string            `json:"version"`
	Recipe                string            `json:"recipe"`
	RecipeOverride        string            `json:"recipe_override,omitempty"`
	SourceURL             string            `json:"source_url,omitempty"`
	SourceSHA256          string            `json:"source_sha256,omitempty"`
	BuildInputs           []string          `json:"build_inputs"`
	StartupLibraries      map[string]string `json:"startup_libraries"`
	Prebuilt              *prebuiltReceipt  `json:"prebuilt,omitempty"`
	SourceResolutionStamp *string           `json:"source_resolution_stamp,omitempty"`
	LoadedVersion         string            `json:"loaded_version,omitempty"`
	SourceID              string            `json:"source_id,omitempty"`
	MaxExpressionDepth    int               `json:"max_expression_depth,omitempty"`
}

type audacityInventory struct {
	Version    string   `json:"version"`
	Revision   string   `json:"revision"`
	Submodules []string `json:"submodules"`
}

type workerInventory struct {
	SHA256       string `json:"sha256"`
	Architecture string `json:"architecture"`
}

type qtInventory struct {
	Version          string            `json:"version"`
	StartupLibraries map[string]string `json:"startup_libraries"`
}

type dependencyInventory struct {
	Scope            string                       `json:"scope"`
	ProjectRevision  string                       `json:"project_revision"`
	Worker           workerInventory              `json:"worker"`
	Audacity         audacityInventory            `json:"audacity"`
	MuseDepsRevision string                       `json:"muse_deps_revision"`
	NativePackages   map[string]*packageInventory `json:"native_packages"`
	Qt               qtInventory                  `json:"qt"`
	MacOSLibraries   []string                     `json:"macos_libraries"`
}

func fileSHA256(path string) (string, error) {
	input, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer input.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, input); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", digest.Sum(nil)), nil
}

func cmakeSetting(text []byte, name string) (string, error) {
	pattern := regexp.MustCompile(`(?m)^set\(` + regexp.QuoteMeta(name) + `\s+"?([^"\s)]+)`)
	match := pattern.FindSubmatch(text)
	if len(match) < 2 {
		return "", fmt.Errorf("missing %s", name)
	}
	return string(match[1]), nil
}

func buildPath(build, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(build, path)
}

func workerInputs(ninja, build string) (map[string]struct{}, error) {
	inputs, err := command(ninja, "-C", build, "-t", "inputs", "-E", workerName)
	if err != nil {
		return nil, err
	}
	paths := make(map[string]struct{})
	for name := range strings.SplitSeq(inputs, "\n") {
		if name != "" {
			paths[buildPath(build, name)] = struct{}{}
		}
	}

	// Ninja omits headers learned from the compiler dependency log from its input list.
	dependencies, err := command(ninja, "-C", build, "-t", "deps")
	if err != nil {
		return nil, err
	}
	selected := false
	for line := range strings.SplitSeq(dependencies, "\n") {
		if !strings.HasPrefix(line, " ") {
			target, state, _ := strings.Cut(line, ": #deps ")
			_, selected = paths[buildPath(build, target)]
			selected = selected && strings.HasSuffix(state, "(VALID)")
		} else if selected {
			paths[buildPath(build, strings.TrimSpace(line))] = struct{}{}
		}
	}
	return paths, nil
}

func startupLibraries(worker string) ([]string, error) {
	process := exec.Command(worker, "--protocol-version")
	process.Env = append(cleanRuntimeEnvironment(), "DYLD_PRINT_LIBRARIES=1")
	var stderr bytes.Buffer
	process.Stderr = &stderr
	if err := process.Run(); err != nil {
		return nil, fmt.Errorf("%s: %w: %s", process, err, stderr.String())
	}
	libraries := make(map[string]struct{})
	for _, match := range dyldPathPattern.FindAllStringSubmatch(stderr.String(), -1) {
		if match[1] != worker {
			libraries[match[1]] = struct{}{}
		}
	}
	return sortedKeys(libraries), nil
}

func packageDetails(name, deps, recipes, revision, root string, files, loaded []string, locks [][]string) (*packageInventory, error) {
	directory := filepath.Join(deps, name)
	specPath := filepath.Join(recipes, "recipes", name, "spec.cmake")
	if name == "sqlite" {
		specPath = filepath.Join(root, "native", "project-worker", "sqlite-spec.cmake")
	}
	spec, err := os.ReadFile(specPath)
	if err != nil {
		return nil, err
	}
	version, err := cmakeSetting(spec, "DEP_VERSION")
	if err != nil {
		return nil, err
	}
	libraries, err := libraryHashes(directory, loaded)
	if err != nil {
		return nil, err
	}
	info := &packageInventory{
		Version:          version,
		Recipe:           fmt.Sprintf("https://github.com/musescore/muse_deps/tree/%s/recipes/%s", revision, name),
		BuildInputs:      make([]string, 0, len(files)),
		StartupLibraries: libraries,
	}
	if name == "sqlite" {
		info.RecipeOverride = "native/project-worker/sqlite.cmake"
		info.SourceURL, err = cmakeSetting(spec, "DEP_SOURCE_URL")
		if err != nil {
			return nil, err
		}
		info.SourceSHA256, err = cmakeSetting(spec, "DEP_SOURCE_SHA256")
		if err != nil {
			return nil, err
		}
	}
	for _, path := range files {
		relative, err := filepath.Rel(directory, path)
		if err != nil {
			return nil, err
		}
		info.BuildInputs = append(info.BuildInputs, relative)
	}
	slices.Sort(info.BuildInputs)
	prebuilt := filepath.Join(directory, ".prebuilt")
	if isFile(prebuilt) {
		content, err := os.ReadFile(prebuilt)
		if err != nil {
			return nil, err
		}
		archive := strings.TrimSpace(string(content))
		matches := 0
		for _, entry := range locks {
			if len(entry) >= 7 && entry[0] == name && entry[1] == version && entry[4] == archive {
				matches++
				info.Prebuilt = &prebuiltReceipt{entry[4], entry[5], entry[6]}
			}
		}
		if matches != 1 {
			return nil, fmt.Errorf("%s prebuilt archive does not match its locked recipe", name)
		}
		return info, nil
	}
	for _, stamp := range []string{".build_stamp", ".populated"} {
		path := filepath.Join(directory, stamp)
		if isFile(path) {
			content, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			value := strings.TrimSpace(string(content))
			info.SourceResolutionStamp = &value
			return info, nil
		}
	}
	return nil, fmt.Errorf("%s is missing its source build receipt", name)
}

func libraryHashes(root string, paths []string) (map[string]string, error) {
	hashes := make(map[string]string, len(paths))
	for _, path := range paths {
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
		}
		hashes[relative], err = fileSHA256(path)
		if err != nil {
			return nil, err
		}
	}
	return hashes, nil
}

func sourceInventory(root, upstream, recipes string) (audacityInventory, string, error) {
	var source audacityInventory
	settings, err := os.ReadFile(filepath.Join(upstream, "version.cmake"))
	if err != nil {
		return source, "", err
	}
	var version []string
	for _, part := range []string{"MAJOR", "MINOR", "PATCH"} {
		value, err := cmakeSetting(settings, "MUSE_APP_VERSION_"+part)
		if err != nil {
			return source, "", err
		}
		version = append(version, value)
	}
	source.Version = strings.Join(version, ".")
	if _, err := os.Stat(filepath.Join(upstream, ".git")); err == nil {
		source.Revision, err = command("git", "-C", upstream, "rev-parse", "HEAD")
		if err != nil {
			return source, "", err
		}
		process := exec.Command("git", "-C", upstream, "submodule", "status", "--recursive")
		status, err := process.Output()
		if err != nil {
			return source, "", commandError(process, err)
		}
		source.Submodules = make([]string, 0)
		for line := range strings.SplitSeq(strings.TrimRight(string(status), "\n"), "\n") {
			if line != "" {
				source.Submodules = append(source.Submodules, line)
			}
		}
		revision, err := command("git", "-C", recipes, "rev-parse", "HEAD")
		return source, revision, err
	} else if !os.IsNotExist(err) {
		return source, "", err
	}
	// Only attribute the Git pins to a verified archive tree.
	pins, err := buildsource.Load(root)
	if err != nil {
		return source, "", err
	}
	if _, err := buildsource.Verify(upstream, pins.Audacity, false); err != nil {
		return source, "", err
	}
	source.Revision = pins.Audacity.Revision
	for _, name := range sortedKeys(pins.Audacity.Submodules) {
		source.Submodules = append(source.Submodules, fmt.Sprintf(" %s %s", pins.Audacity.Submodules[name], name))
	}
	return source, pins.Audacity.Submodules["muse_deps"], nil
}

func cacheSetting(cache []byte, key string) string {
	for line := range bytes.SplitSeq(cache, []byte{'\n'}) {
		if value, found := bytes.CutPrefix(line, []byte(key+"=")); found {
			return string(value)
		}
	}
	return ""
}

func writeInventory(upstream, build, qt, output string) error {
	upstream, err := canonicalPath(upstream)
	if err != nil {
		return err
	}
	build, err = canonicalPath(build)
	if err != nil {
		return err
	}
	qt, err = canonicalPath(qt)
	if err != nil {
		return err
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	cache, err := os.ReadFile(filepath.Join(build, "CMakeCache.txt"))
	if err != nil {
		return err
	}
	ninja := cacheSetting(cache, "CMAKE_MAKE_PROGRAM:FILEPATH")
	if ninja == "" {
		return errors.New("CMake build has no Ninja path")
	}
	sourceDirectory := cacheSetting(cache, "AUDACITY_SOURCE_DIR:PATH")
	standalone := sourceDirectory != ""
	if !standalone {
		sourceDirectory = cacheSetting(cache, "CMAKE_HOME_DIRECTORY:INTERNAL")
	}
	configuredSource, err := canonicalPath(sourceDirectory)
	if sourceDirectory == "" || err != nil || configuredSource != upstream {
		return errors.New("CMake build does not match the Audacity source directory")
	}

	worker := filepath.Join(build, "project-worker", workerName)
	deps := filepath.Join(build, "_deps")
	loaded, err := startupLibraries(worker)
	if err != nil {
		return err
	}
	inputs, err := workerInputs(ninja, build)
	if err != nil {
		return err
	}
	packageInputs := make(map[string][]string)
	runtimeInputs := make(map[string][]string)
	names := make(map[string]struct{})
	for path := range inputs {
		if relative, inside := relativeWithin(deps, path); inside && isFile(path) {
			name, _, _ := strings.Cut(relative, string(os.PathSeparator))
			packageInputs[name] = append(packageInputs[name], path)
			names[name] = struct{}{}
		}
	}
	var qtLibraries []string
	macOSLibraries := make([]string, 0)
	for _, path := range loaded {
		if relative, inside := relativeWithin(deps, path); inside {
			name, _, _ := strings.Cut(relative, string(os.PathSeparator))
			runtimeInputs[name] = append(runtimeInputs[name], path)
			names[name] = struct{}{}
		} else if _, inside := relativeWithin(qt, path); inside {
			qtLibraries = append(qtLibraries, path)
		} else if isSystemLibrary(path) {
			macOSLibraries = append(macOSLibraries, path)
		} else {
			return fmt.Errorf("worker loaded a library outside the audited roots: %s", path)
		}
	}
	sqliteLibraries := runtimeInputs["sqlite"]
	if len(qtLibraries) == 0 || len(sqliteLibraries) != 1 {
		return errors.New("worker did not load the expected Qt and SQLite libraries")
	}
	if standalone && (len(qtLibraries) != 1 || framework(qtLibraries[0]) != "QtCore.framework") {
		return fmt.Errorf("standalone worker loaded Qt libraries other than Qt Core: %v", qtLibraries)
	}

	recipes := filepath.Join(upstream, "muse_deps")
	audacity, revision, err := sourceInventory(root, upstream, recipes)
	if err != nil {
		return err
	}
	lock, err := os.ReadFile(filepath.Join(recipes, "prebuilt.lock"))
	if err != nil {
		return err
	}
	var locks [][]string
	for line := range strings.SplitSeq(string(lock), "\n") {
		locks = append(locks, strings.Fields(line))
	}
	packages := make(map[string]*packageInventory, len(names))
	for _, name := range sortedKeys(names) {
		details, err := packageDetails(name, deps, recipes, revision, root, packageInputs[name], runtimeInputs[name], locks)
		if err != nil {
			return err
		}
		packages[name] = details
	}
	sqlite := packages["sqlite"]
	sqlite.LoadedVersion, sqlite.SourceID, err = sqliteLibraryInfo(sqliteLibraries[0])
	if err != nil {
		return err
	}
	if sqlite.LoadedVersion != sqlite.Version {
		return errors.New("loaded SQLite version does not match its recipe")
	}
	sqlite.MaxExpressionDepth = sqliteMaxExpressionDepth
	qtSettings, err := os.ReadFile(filepath.Join(qt, "lib", "cmake", "Qt6", "Qt6ConfigVersionImpl.cmake"))
	if err != nil {
		return err
	}
	qtVersion, err := cmakeSetting(qtSettings, "PACKAGE_VERSION")
	if err != nil {
		return err
	}
	qtHashes, err := libraryHashes(qt, qtLibraries)
	if err != nil {
		return err
	}
	projectRevision, err := command("git", "-C", root, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	workerSHA, err := fileSHA256(worker)
	if err != nil {
		return err
	}
	architecture, err := command("xcrun", "lipo", "-archs", worker)
	if err != nil {
		return err
	}
	inventory := dependencyInventory{
		Scope:            "macOS development worker build inputs and startup libraries",
		ProjectRevision:  projectRevision,
		Worker:           workerInventory{SHA256: workerSHA, Architecture: architecture},
		Audacity:         audacity,
		MuseDepsRevision: revision,
		NativePackages:   packages,
		Qt:               qtInventory{Version: qtVersion, StartupLibraries: qtHashes},
		MacOSLibraries:   macOSLibraries,
	}
	if err := os.MkdirAll(filepath.Dir(output), 0755); err != nil {
		return err
	}
	return writeJSON(output, inventory)
}
