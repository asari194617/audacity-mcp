package main

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/devtools/internal/buildsource"
)

type testTransport func(*http.Request) (*http.Response, error)

func (transport testTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestReleaseLookupAuthentication(t *testing.T) {
	t.Setenv("UPSTREAM_GITHUB_TOKEN", "unit-test-token")
	latest := audacityReleases + "/latest"
	redirect := audacityReleases + "/redirected"
	var requested []string
	fetch := releaseFetch(testTransport(func(request *http.Request) (*http.Response, error) {
		url := request.URL.String()
		requested = append(requested, url)
		want := ""
		if url == latest {
			want = "Bearer unit-test-token"
		}
		if got := request.Header.Get("Authorization"); got != want {
			t.Fatalf("authorization for %s = %q, want %q", url, got, want)
		}
		response := &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}"))}
		if url == latest {
			response.StatusCode = 302
			response.Header.Set("Location", redirect)
		}
		return response, nil
	}))
	for _, url := range []string{latest, buildsource.QtArchiveURL + "/", goReleases} {
		if _, err := fetch(url); err != nil {
			t.Fatal(err)
		}
	}
	if len(requested) != 4 || requested[1] != redirect {
		t.Fatalf("redirect did not run: %v", requested)
	}
}

func TestNewestStableGoWithoutDowngrade(t *testing.T) {
	updater := dependencyUpdater{fetch: func(url string) (string, error) {
		if url != goReleases {
			t.Fatalf("unexpected URL %s", url)
		}
		return `[
			{"version":"go1.28rc1","stable":false},
			{"version":"go1.26.9","stable":true},
			{"version":"go1.27.10","stable":true}
		]`, nil
	}}
	for _, test := range []struct{ current, want string }{
		{"1.27.5", "1.27.10"}, {"1.27.10", ""}, {"1.28.0", ""},
	} {
		if got, err := updater.candidateVersion("go", test.current); err != nil || got != test.want {
			t.Fatalf("candidate for %s = %q, %v, want %q", test.current, got, err, test.want)
		}
	}
}

func TestLatestQtIgnoresPreviewsAndSortsNumerically(t *testing.T) {
	archive := buildsource.QtArchiveURL
	pages := map[string]string{
		archive + "/":      `<a href="6.9/">6.9</a><a href="6.10/">6.10</a><a href="6.11/">6.11</a>`,
		archive + "/6.11/": `<a href="6.11.0-beta/">Preview</a>`,
		archive + "/6.10/": `<a href="6.10.2/">2</a><a href="6.10.10/">10</a>`,
	}
	updater := dependencyUpdater{fetch: func(url string) (string, error) {
		page, ok := pages[url]
		if !ok {
			t.Fatalf("unexpected URL %s", url)
		}
		return page, nil
	}}
	if version, err := updater.latestQtVersion("6.9.1"); err != nil || version != "6.10.10" {
		t.Fatalf("latest Qt = %q, %v", version, err)
	}
}

func TestQtUpdateChecksumsAndProvenance(t *testing.T) {
	for _, invalid := range []bool{false, true} {
		t.Run(fmt.Sprintf("invalid=%t", invalid), func(t *testing.T) {
			const oldVersion, version = "6.10.1", "6.12.1"
			oldPin := buildsource.QtPin{Version: oldVersion, SourceSHA256: map[string]string{"qtbase": "first", "qtdeclarative": "second"}}
			want := map[string]string{"qtbase": strings.Repeat("a", 64), "qtdeclarative": strings.Repeat("b", 64)}
			root := t.TempDir()
			original := fmt.Sprintf("Qt %s available from %s\n", oldVersion, buildsource.QtSourceURL(oldVersion))
			updated := fmt.Sprintf("Qt %s available from %s\n", version, buildsource.QtSourceURL(version))
			paths := []string{filepath.Join(root, "LICENSES/NativeRuntime.txt"), filepath.Join(root, "docs/headless-projects.md")}
			for _, path := range paths {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			updater := dependencyUpdater{root: root, pins: buildsource.Pins{QT: oldPin}, fetch: func(url string) (string, error) {
				for module, checksum := range want {
					archive := module + "-everywhere-src-" + version + ".tar.xz"
					if url == buildsource.QtSourceURL(version)+"/"+archive+".sha256" {
						if invalid && module == "qtdeclarative" {
							archive = "wrong-file.tar.xz"
						}
						return checksum + "  " + archive + "\n", nil
					}
				}
				return "", fmt.Errorf("unexpected URL %s", url)
			}}
			err := updater.updateQt(version)
			if invalid {
				if err == nil || updater.pins.QT.Version != oldVersion || !maps.Equal(updater.pins.QT.SourceSHA256, oldPin.SourceSHA256) {
					t.Fatalf("mismatched checksum should preserve pin: %+v, %v", updater.pins.QT, err)
				}
				updated = original
			} else if err != nil || updater.pins.QT.Version != version || !maps.Equal(updater.pins.QT.SourceSHA256, want) {
				t.Fatalf("updated Qt pin = %+v, %v", updater.pins.QT, err)
			}
			for _, path := range paths {
				if data, err := os.ReadFile(path); err != nil || string(data) != updated {
					t.Fatalf("updated %s = %q, %v, want %q", path, data, err, updated)
				}
			}
		})
	}
}

func TestAudacityReleaseRejectsPrereleases(t *testing.T) {
	release := audacityRelease{Tag: "Audacity-4.0.3", Prerelease: true}
	if _, err := release.version(); err == nil {
		t.Fatal("prerelease accepted")
	}
}
