package buildsource

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const QtArchiveURL = "https://download.qt.io/archive/qt"

type AudacityPin struct {
	Version    string            `json:"version"`
	Revision   string            `json:"revision"`
	Submodules map[string]string `json:"submodules"`
	TreeSHA256 string            `json:"tree_sha256"`
}

type QtPin struct {
	Version      string            `json:"version"`
	SourceSHA256 map[string]string `json:"source_sha256"`
}

type Pins struct {
	Audacity AudacityPin `json:"audacity"`
	QT       QtPin       `json:"qt"`
}

func Path(root string) string {
	return filepath.Join(root, "scripts", "native-dependencies.json")
}

func Load(root string) (Pins, error) {
	data, err := os.ReadFile(Path(root))
	if err != nil {
		return Pins{}, err
	}
	var pins Pins
	err = json.Unmarshal(data, &pins)
	return pins, err
}

func QtSourceURL(version string) string {
	series := version
	if end := strings.LastIndex(version, "."); end >= 0 {
		series = version[:end]
	}
	return QtArchiveURL + "/" + series + "/" + version + "/submodules"
}
