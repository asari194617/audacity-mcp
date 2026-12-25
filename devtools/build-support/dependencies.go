package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asari194617/audacity-tools/devtools/internal/buildsource"
)

const (
	audacityRepo     = "https://github.com/audacity/audacity.git"
	audacityReleases = "https://api.github.com/repos/audacity/audacity/releases"
	goReleases       = "https://go.dev/dl/?mode=json"
)

var (
	stableVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type dependencyUpdater struct {
	root  string
	pins  buildsource.Pins
	fetch func(string) (string, error)
}

type audacityRelease struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

func releaseFetch(transport http.RoundTripper) func(string) (string, error) {
	client := &http.Client{
		Timeout:   90 * time.Second,
		Transport: transport,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			// Authenticate only the original GitHub release lookup, never redirects.
			request.Header.Del("Authorization")
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		},
	}
	return func(url string) (string, error) {
		request, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return "", err
		}
		request.Header.Set("User-Agent", "audacity-mcp-dependency-updater")
		if token := os.Getenv("UPSTREAM_GITHUB_TOKEN"); token != "" && strings.HasPrefix(url, audacityReleases+"/") {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := client.Do(request)
		if err != nil {
			return "", err
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return "", fmt.Errorf("%s returned HTTP %d", url, response.StatusCode)
		}
		body, err := io.ReadAll(response.Body)
		return string(body), err
	}
}

func versionNumber(version string) ([3]int, error) {
	var number [3]int
	if !stableVersion.MatchString(version) {
		return number, fmt.Errorf("invalid stable version: %s", version)
	}
	for index, part := range strings.Split(version, ".") {
		value, err := strconv.Atoi(part)
		if err != nil {
			return number, err
		}
		number[index] = value
	}
	return number, nil
}

func latestVersion(versions []string) (string, error) {
	latest := ""
	var newest [3]int
	for _, version := range versions {
		number, err := versionNumber(version)
		if err != nil {
			return "", err
		}
		if latest == "" || slices.Compare(number[:], newest[:]) > 0 {
			latest, newest = version, number
		}
	}
	if latest == "" {
		return "", errors.New("no stable releases found")
	}
	return latest, nil
}

func (release audacityRelease) version() (string, error) {
	if release.Draft || release.Prerelease {
		return "", errors.New("Audacity release is not stable")
	}
	version, found := strings.CutPrefix(release.Tag, "Audacity-")
	if !found {
		return "", errors.New("unexpected Audacity tag format")
	}
	_, err := versionNumber(version)
	return version, err
}

func (updater dependencyUpdater) audacityRelease(path string) (audacityRelease, error) {
	data, err := updater.fetch(audacityReleases + path)
	if err != nil {
		return audacityRelease{}, err
	}
	var release audacityRelease
	err = json.Unmarshal([]byte(data), &release)
	return release, err
}

func (updater dependencyUpdater) stableGoVersions() ([]string, error) {
	data, err := updater.fetch(goReleases)
	if err != nil {
		return nil, err
	}
	var releases []struct {
		Version string `json:"version"`
		Stable  bool   `json:"stable"`
	}
	if err := json.Unmarshal([]byte(data), &releases); err != nil {
		return nil, err
	}
	var versions []string
	for _, release := range releases {
		if release.Stable {
			versions = append(versions, strings.TrimPrefix(release.Version, "go"))
		}
	}
	return versions, nil
}

func (updater dependencyUpdater) latestQtVersion(current string) (string, error) {
	// The worker links Qt 6. Check published patch releases across that major.
	number, err := versionNumber(current)
	if err != nil {
		return "", err
	}
	archive, err := updater.fetch(buildsource.QtArchiveURL + "/")
	if err != nil {
		return "", err
	}
	seriesPattern := regexp.MustCompile(fmt.Sprintf(`href="(%d\.([0-9]+))/"`, number[0]))
	type series struct {
		name  string
		minor int
	}
	var options []series
	for _, match := range seriesPattern.FindAllStringSubmatch(archive, -1) {
		minor, err := strconv.Atoi(match[2])
		if err != nil {
			return "", err
		}
		options = append(options, series{match[1], minor})
	}
	slices.SortFunc(options, func(a, b series) int { return cmp.Compare(b.minor, a.minor) })
	for _, option := range options {
		page, err := updater.fetch(buildsource.QtArchiveURL + "/" + option.name + "/")
		if err != nil {
			return "", err
		}
		pattern := regexp.MustCompile(`href="(` + regexp.QuoteMeta(option.name) + `\.[0-9]+)/"`)
		matches := pattern.FindAllStringSubmatch(page, -1)
		if len(matches) == 0 {
			continue
		}
		versions := make([]string, 0, len(matches))
		for _, match := range matches {
			versions = append(versions, match[1])
		}
		return latestVersion(versions)
	}
	return "", errors.New("no stable Qt releases found in the official archive")
}

func (updater dependencyUpdater) currentVersion(component string) (string, error) {
	switch component {
	case "go":
		version, err := os.ReadFile(filepath.Join(updater.root, ".go-version"))
		return strings.TrimSpace(string(version)), err
	case "audacity":
		return updater.pins.Audacity.Version, nil
	case "qt":
		return updater.pins.QT.Version, nil
	default:
		return "", fmt.Errorf("unknown dependency: %s", component)
	}
}

func (updater dependencyUpdater) candidateVersion(component, current string) (string, error) {
	var latest string
	var err error
	switch component {
	case "go":
		var versions []string
		versions, err = updater.stableGoVersions()
		if err == nil {
			latest, err = latestVersion(versions)
		}
	case "audacity":
		var release audacityRelease
		release, err = updater.audacityRelease("/latest")
		if err == nil {
			latest, err = release.version()
		}
	case "qt":
		latest, err = updater.latestQtVersion(current)
	}
	if err != nil {
		return "", err
	}
	newer, err := isNewer(latest, current)
	if !newer || err != nil {
		return "", err
	}
	return latest, nil
}

func isNewer(candidate, current string) (bool, error) {
	left, err := versionNumber(candidate)
	if err != nil {
		return false, err
	}
	right, err := versionNumber(current)
	return slices.Compare(left[:], right[:]) > 0, err
}

func (updater *dependencyUpdater) updateAudacity(version string) error {
	release, err := updater.audacityRelease("/tags/Audacity-" + version)
	if err != nil {
		return err
	}
	actual, err := release.version()
	if err != nil {
		return err
	}
	if actual != version {
		return errors.New("Audacity release does not match the requested version")
	}
	directory, err := os.MkdirTemp("", "audacity-upstream-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	source := filepath.Join(directory, "source")
	clone := exec.Command("git", "clone", "--depth", "1", "--branch", release.Tag,
		"--recurse-submodules", "--shallow-submodules", audacityRepo, source)
	clone.Stderr = os.Stderr
	if err := clone.Run(); err != nil {
		return err
	}
	pin, err := buildsource.AudacityPins(source, version)
	if err != nil {
		return err
	}
	// Keep the vendored Biquad implementation and its provenance aligned with the worker.
	filters := make(map[string][]byte)
	for _, name := range []string{"Biquad.cpp", "Biquad.h"} {
		data, err := os.ReadFile(filepath.Join(source, "au3", "libraries", "au3-math", name))
		if err != nil {
			return err
		}
		filters[name] = data
	}
	for name, data := range filters {
		if err := os.WriteFile(filepath.Join(updater.root, "internal", "filters", name), data, 0o644); err != nil {
			return err
		}
	}
	old := updater.pins.Audacity
	if err := updater.replaceInFiles([]string{
		"LICENSES/NativeRuntime.txt", "LICENSES/Distribution.txt", "internal/filters/UPSTREAM.md",
		"README.md", "docs/architecture.md", "docs/headless-projects.md",
		"docs/mcp-setup.md", "internal/projects/worker_probe.go",
	}, strings.NewReplacer(old.Version, version, old.Revision, pin.Revision)); err != nil {
		return err
	}
	updater.pins.Audacity = pin
	return nil
}

func (updater *dependencyUpdater) updateQt(version string) error {
	old := updater.pins.QT
	oldNumber, err := versionNumber(old.Version)
	if err != nil {
		return err
	}
	newNumber, err := versionNumber(version)
	if err != nil {
		return err
	}
	if newNumber[0] != oldNumber[0] {
		return errors.New("Qt major upgrades require changing the worker integration")
	}
	checksums := make(map[string]string)
	for _, module := range slices.Sorted(maps.Keys(old.SourceSHA256)) {
		name := fmt.Sprintf("%s-everywhere-src-%s.tar.xz", module, version)
		url := fmt.Sprintf("%s/%s.sha256", buildsource.QtSourceURL(version), name)
		data, err := updater.fetch(url)
		if err != nil {
			return err
		}
		fields := strings.Fields(data)
		if len(fields) != 2 || strings.TrimLeft(fields[1], "*") != name {
			return fmt.Errorf("unexpected Qt checksum file: %s", url)
		}
		if !sha256Pattern.MatchString(fields[0]) {
			return fmt.Errorf("invalid SHA-256: %s", fields[0])
		}
		checksums[module] = fields[0]
	}
	if err := updater.replaceInFiles([]string{"LICENSES/NativeRuntime.txt", "docs/headless-projects.md"}, strings.NewReplacer(
		buildsource.QtSourceURL(old.Version), buildsource.QtSourceURL(version), old.Version, version,
	)); err != nil {
		return err
	}
	updater.pins.QT = buildsource.QtPin{Version: version, SourceSHA256: checksums}
	return nil
}

func (updater dependencyUpdater) replaceInFiles(paths []string, replacements *strings.Replacer) error {
	for _, relative := range paths {
		path := filepath.Join(updater.root, relative)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := replacements.Replace(string(data))
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (updater dependencyUpdater) update(component, version string) error {
	switch component {
	case "go":
		versions, err := updater.stableGoVersions()
		if err != nil {
			return err
		}
		if !slices.Contains(versions, version) {
			return fmt.Errorf("Go %s is not listed as a stable release", version)
		}
		return os.WriteFile(filepath.Join(updater.root, ".go-version"), []byte(version+"\n"), 0o644)
	case "audacity":
		if err := updater.updateAudacity(version); err != nil {
			return err
		}
	case "qt":
		if err := updater.updateQt(version); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(updater.pins, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(buildsource.Path(updater.root), append(data, '\n'), 0o644)
}

func (updater dependencyUpdater) run(component string, arguments []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("dependencies", flag.ContinueOnError)
	check := flags.Bool("check", false, "print a newer stable version, if any")
	version := flags.String("version", "", "prepare the specified newer stable release")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 0 || *check == (*version != "") {
		return errors.New(usage)
	}
	current, err := updater.currentVersion(component)
	if err != nil {
		return err
	}
	if *check {
		candidate, err := updater.candidateVersion(component, current)
		if err == nil && candidate != "" {
			_, err = fmt.Fprintln(stdout, candidate)
		}
		return err
	}
	newer, err := isNewer(*version, current)
	if err != nil {
		return err
	}
	if !newer {
		return errors.New("version must be newer than the current pin")
	}
	return updater.update(component, *version)
}
