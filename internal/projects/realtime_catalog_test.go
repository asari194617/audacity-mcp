package projects

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validCatalogJSON = `{"effects":[{"id":"native-id","name":"Native effect","track":true,"master":true,"parameters":[{"name":"Gain","type":"number","default":"-6","minimum":-30,"maximum":30,"unit":"dB"}]}]}`

func TestRealtimeEffectCatalogWorkerCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, features, reply, reason string
	}{
		{name: "missing worker", reason: "worker_missing"},
		{name: "legacy realtime edits", features: "realtime_effects", reason: "worker_unsupported"},
		{name: "success", features: "realtime_effects realtime_effect_catalog", reply: validCatalogJSON},
		{name: "invalid metadata", features: "realtime_effects realtime_effect_catalog", reply: `{"effects":[]}`, reason: "worker_catalog_failed"},
		{name: "oversized reply", features: "realtime_effects realtime_effect_catalog", reply: validCatalogJSON + strings.Repeat(" ", workerLogLimit), reason: "worker_catalog_failed"},
		{name: "unknown feature", features: "realtime_effects unrelated_feature", reason: "worker_unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "worker")
			if tc.features != "" {
				script := "#!/bin/sh\ncase \"$1\" in\n" +
					"--protocol-version) echo 1;;\n" +
					"--features) echo '" + tc.features + "';;\n" +
					"--list-realtime-effects) echo '" + tc.reply + "';;\n" +
					"*) exit 2;;\nesac\n"
				if err := os.WriteFile(path, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			engine := NewEngine(path)
			result := engine.ListRealtimeEffects(t.Context())
			if result.Available != (tc.reason == "") || result.Reason != tc.reason {
				t.Fatalf("unexpected discovery result: %+v", result)
			}
			if tc.reason != "" {
				if len(result.Effects) != 0 || result.SetupHint == "" {
					t.Fatalf("unhelpful unavailable result: %+v", result)
				}
				return
			}
			parameter := result.Effects[0].Parameters[0]
			if parameter.Default != "-6" || parameter.Unit != "dB" || *parameter.Minimum != -30 {
				t.Fatalf("unexpected native parameter: %+v", parameter)
			}
		})
	}
}

func TestRealtimeEffectCatalogRejectsInvalidParameterMetadata(t *testing.T) {
	for _, invalid := range []string{
		strings.Replace(validCatalogJSON, `"default":"-6"`, `"default":"31"`, 1),
		strings.Replace(validCatalogJSON, `"default":"-6"`, `"default":"NaN"`, 1),
		strings.Replace(validCatalogJSON, `"type":"number"`, `"type":"unknown"`, 1),
		strings.Replace(validCatalogJSON, `"minimum":-30,`, "", 1),
		strings.Replace(validCatalogJSON, `"maximum":30`, `"maximum":-31`, 1),
	} {
		if _, err := decodeRealtimeCatalog([]byte(invalid)); err == nil {
			t.Fatalf("accepted invalid catalog: %s", invalid)
		}
	}
}
