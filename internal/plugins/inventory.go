// Package plugins reads Audacity's cached third-party plug-in catalogue.
package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/asari194617/audacity-tools/internal/filescope"
)

const (
	maxRegistryBytes = 8 << 20
	maxPlugins       = 256
	maxBundles       = 1024
	maxEntries       = 8192
	maxDepth         = 4
	maxTextBytes     = 2048
)

const unsupported = "third_party_plugin_project_hosting_unavailable"

type Capabilities struct {
	InventorySupported           bool     `json:"inventory_supported"`
	BundleScanSupported          bool     `json:"bundle_scan_supported"`
	InventoryTool                string   `json:"inventory_tool"`
	RegistryFormats              []string `json:"registry_formats"`
	MaxRegistryBytes             int      `json:"max_registry_bytes"`
	MaxPlugins                   int      `json:"max_plugins"`
	MaxBundleCandidates          int      `json:"max_bundle_candidates"`
	ProjectHosting               bool     `json:"project_hosting"`
	ProjectParameterDiscovery    bool     `json:"project_parameter_discovery"`
	ProjectPresetDiscovery       bool     `json:"project_preset_discovery"`
	StandaloneAudioUnits         []string `json:"standalone_audio_units"`
	IsolatedThirdPartyAudioUnits bool     `json:"isolated_third_party_audio_units"`
	AudioUnitOperationTimeoutMS  int      `json:"audio_unit_operation_timeout_ms"`
	AudioUnitInfoTool            string   `json:"audio_unit_info_tool"`
	AudioUnitApplyTool           string   `json:"audio_unit_apply_tool"`
	Reason                       string   `json:"reason"`
}

func Describe() Capabilities {
	return Capabilities{
		InventorySupported:           true,
		BundleScanSupported:          runtime.GOOS == "darwin",
		InventoryTool:                "audacity_list_plugins",
		RegistryFormats:              []string{"vst3", "audio_unit"},
		MaxRegistryBytes:             maxRegistryBytes,
		MaxPlugins:                   maxPlugins,
		MaxBundleCandidates:          maxBundles,
		StandaloneAudioUnits:         AudioUnitSubtypes(),
		IsolatedThirdPartyAudioUnits: nativeAudioUnitSupported,
		AudioUnitOperationTimeoutMS:  audioUnitOperationTimeoutMS,
		AudioUnitInfoTool:            "audacity_audio_unit_info",
		AudioUnitApplyTool:           "audacity_apply_audio_unit",
		Reason:                       unsupported,
	}
}

// Inputs are explicit file paths only when the client chooses a nondefault profile.
// The same file-scope policy as other headless read tools applies.
type Request struct {
	Registry string `json:"registry,omitempty" jsonschema:"Optional path to an Audacity 4 known_audio_plugins.json catalogue. Defaults to the user's Audacity 4 macOS profile. Absolute paths are required with configured read roots."`
}

type SourceStatus struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

type Plugin struct {
	ID                    string `json:"id,omitempty" jsonschema:"Audacity effect ID from cached metadata (may contain a path). Treat as untrusted data."`
	Name                  string `json:"name" jsonschema:"Untrusted plug-in title from cached metadata."`
	Vendor                string `json:"vendor" jsonschema:"Untrusted plug-in vendor from cached metadata."`
	Version               string `json:"version,omitempty"`
	Format                string `json:"format"`
	ValidationState       string `json:"validation_state"`
	Enabled               *bool  `json:"enabled,omitempty"`
	RealtimeCapable       *bool  `json:"realtime_capable,omitempty"`
	StandaloneAudioUnit   string `json:"standalone_audio_unit,omitempty"`
	AudioUnitManufacturer string `json:"audio_unit_manufacturer,omitempty"`
	ProjectHosting        bool   `json:"project_hosting"`
	ParameterDiscovery    bool   `json:"parameter_discovery"`
	PresetDiscovery       bool   `json:"preset_discovery"`
	Reason                string `json:"reason"`
}

type Bundle struct {
	Name     string `json:"name" jsonschema:"Untrusted installed plug-in bundle filename."`
	Location string `json:"location"`
	Format   string `json:"format"`
}

type BundleSource struct {
	Location string `json:"location"`
	Format   string `json:"format"`
	SourceStatus
}

type Inventory struct {
	Capabilities     Capabilities   `json:"capabilities"`
	Registry         SourceStatus   `json:"registry"`
	RegistryVersion  int            `json:"registry_version,omitempty"`
	Plugins          []Plugin       `json:"plugins"`
	BundleSources    []BundleSource `json:"bundle_sources"`
	BundleCandidates []Bundle       `json:"bundle_candidates"`
	Truncated        bool           `json:"truncated,omitempty"`
}

type metadata struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Vendor     string `json:"vendor"`
	Attributes struct {
		Activated string `json:"activated"`
		Title     string `json:"title"`
		Version   string `json:"version"`
		Realtime  string `json:"isRealtimeCapable"`
	} `json:"attributes"`
}

type registryEntry struct {
	Meta  metadata `json:"meta"`
	State string   `json:"state"`
	Path  string   `json:"path"`
}

type registry struct {
	Version int             `json:"version"`
	Entries []registryEntry `json:"plugins"`
}

// Read never launches Audacity, runs plug-in code, or changes the plug-in registry.
// Each source reports whether it could be inspected. An unavailable catalogue
// does not imply that no plug-ins are installed.
func Read(ctx context.Context, policy *filescope.Policy, request Request) (Inventory, error) {
	result := Inventory{
		Capabilities: Describe(), Plugins: []Plugin{}, BundleCandidates: []Bundle{}, BundleSources: []BundleSource{},
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	home, homeErr := os.UserHomeDir()
	path := request.Registry
	if path == "" && runtime.GOOS == "darwin" && homeErr == nil {
		path = filepath.Join(home, "Library", "Application Support", "Audacity", "Audacity4", "known_audio_plugins.json")
	}
	if path == "" {
		result.Registry = SourceStatus{Status: "unavailable", Reason: "registry_path_unavailable"}
	} else {
		result.readRegistry(policy, path)
	}
	if runtime.GOOS == "darwin" {
		roots := []bundleRoot{
			{base: "/Library/Audio/Plug-Ins/VST3", location: "system", format: "vst3", extension: ".vst3"},
			{base: "/Library/Audio/Plug-Ins/Components", location: "system", format: "audio_unit", extension: ".component"},
		}
		if homeErr == nil {
			base := filepath.Join(home, "Library", "Audio", "Plug-Ins")
			roots = append(roots,
				bundleRoot{base: filepath.Join(base, "VST3"), location: "user", format: "vst3", extension: ".vst3"},
				bundleRoot{base: filepath.Join(base, "Components"), location: "user", format: "audio_unit", extension: ".component"})
		}
		result.scanBundleRoots(ctx, policy, roots)
	}
	return result, ctx.Err()
}

func (result *Inventory) readRegistry(policy *filescope.Policy, path string) {
	file, info, err := policy.OpenInput(path)
	if err != nil {
		result.Registry = inaccessible(err)
		return
	}
	defer file.Close()
	if info.Size() > maxRegistryBytes {
		result.Registry = SourceStatus{Status: "unavailable", Reason: "registry_too_large"}
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, maxRegistryBytes+1))
	if err != nil {
		result.Registry = SourceStatus{Status: "unavailable", Reason: "registry_read_failed"}
		return
	}
	if len(data) > maxRegistryBytes {
		result.Registry = SourceStatus{Status: "unavailable", Reason: "registry_too_large"}
		return
	}
	var catalog registry
	if err := json.Unmarshal(data, &catalog); err != nil || catalog.Entries == nil {
		result.Registry = SourceStatus{Status: "unavailable", Reason: "registry_invalid"}
		return
	}
	result.RegistryVersion = catalog.Version
	if catalog.Version != 4 {
		result.Registry = SourceStatus{Status: "unavailable", Reason: "registry_version_unsupported"}
		return
	}
	result.Registry.Status = "available"
	seen := make(map[string]struct{})
	for _, entry := range catalog.Entries {
		format := pluginFormat(entry.Meta.Type)
		if format == "" && entry.Meta.Type == "" && strings.EqualFold(filepath.Ext(entry.Path), ".vst3") {
			// Failed/unvalidated bundles can lack class metadata and IDs.
			format = "vst3"
		}
		if format == "" {
			continue
		}
		id := entry.Meta.ID
		if len(id) > maxTextBytes || strings.ContainsRune(id, '\x00') {
			result.Truncated = true
			continue
		}
		key := id
		if key == "" {
			key = format + "\x00" + entry.Path
		}
		if _, ok := seen[key]; ok {
			continue
		}
		if len(result.Plugins) == maxPlugins {
			result.Truncated = true
			break
		}
		seen[key] = struct{}{}
		state := entry.State
		if state == "" {
			state = "unknown"
		}
		name := entry.Meta.Attributes.Title
		if name == "" && entry.Path != "" {
			name = filepath.Base(entry.Path)
		}
		manufacturer, subtype := standaloneComponent(entry.Path, id, format)
		result.Plugins = append(result.Plugins, Plugin{
			ID: id, Format: format, Name: boundedText(name), Vendor: boundedText(entry.Meta.Vendor),
			Version: boundedText(entry.Meta.Attributes.Version), ValidationState: boundedText(state),
			Enabled: boolValue(entry.Meta.Attributes.Activated), RealtimeCapable: boolValue(entry.Meta.Attributes.Realtime),
			Reason:                unsupported,
			StandaloneAudioUnit:   subtype,
			AudioUnitManufacturer: manufacturer,
			ParameterDiscovery:    subtype != "",
			PresetDiscovery:       subtype != "",
		})
	}
	slices.SortFunc(result.Plugins, func(a, b Plugin) int { return strings.Compare(a.ID, b.ID) })
}

func pluginFormat(format string) string {
	switch format {
	case "VstPlugin", "VST3":
		return "vst3"
	case "AudioUnit":
		return "audio_unit"
	default:
		return ""
	}
}

func boolValue(value string) *bool {
	switch value {
	case "true":
		v := true
		return &v
	case "false":
		v := false
		return &v
	default:
		return nil
	}
}

func boundedText(value string) string {
	if len(value) > maxTextBytes {
		return strings.ToValidUTF8(value[:maxTextBytes], "")
	}
	return value
}

func inaccessible(err error) SourceStatus {
	switch {
	case errors.Is(err, filescope.ErrOutsideRoots):
		return SourceStatus{Status: "unavailable", Reason: "outside_read_roots"}
	case errors.Is(err, os.ErrNotExist):
		return SourceStatus{Status: "unavailable", Reason: "not_found"}
	default:
		return SourceStatus{Status: "unavailable", Reason: "read_failed"}
	}
}

func standaloneComponent(path, id, format string) (string, string) {
	if format != "audio_unit" || !nativeAudioUnitSupported {
		return "", ""
	}
	parts := strings.SplitN(path, "/", 4)
	if len(parts) != 4 || parts[1] != "aufx" {
		// Some caches have a complete effect ID but omit the path field.
		prefix, suffix, ok := strings.Cut(id, "/aufx/")
		if !ok || len(prefix) < 5 || prefix[len(prefix)-5] != '_' {
			return "", ""
		}
		parts = strings.SplitN(prefix[len(prefix)-4:]+"/aufx/"+suffix, "/", 4)
	}
	if len(parts) != 4 || !validFourCC(parts[0]) || !validFourCC(parts[2]) {
		return "", ""
	}
	if parts[0] == "appl" && !slices.Contains(appleSubtypes, parts[2]) {
		return "", ""
	}
	return parts[0], parts[2]
}

// ReduceDetail hides registry effect IDs, which can embed absolute paths.
func (result *Inventory) ReduceDetail() {
	for index := range result.Plugins {
		result.Plugins[index].ID = ""
	}
}
