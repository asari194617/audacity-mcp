package plugins

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/asari194617/audacity-tools/internal/filescope"
)

const registryFixture = `{"version":4,"plugins":[
  {"state":"Validated","meta":{"id":"Effect_AudioUnit_Apple_AULowpass_appl/aufx/lpas/Apple: AULowpass","type":"AudioUnit","vendor":"Apple","attributes":{"activated":"true","isRealtimeCapable":"true","title":"AULowpass","version":"1.6.0"}}},
  {"state":"Validated","meta":{"id":"Effect_VST3_TestVendor_Gain_/private/Test.vst3","type":"VstPlugin","vendor":"TestVendor","attributes":{"activated":"false","title":"Gain","isRealtimeCapable":"true"}}},
  {"state":"Failed","path":"/private/Broken.vst3"},
  {"state":"Validated","path":"Tst1/aufx/gain/Test: Gain","meta":{"type":"AudioUnit","id":"Effect_AudioUnit_Test_Tone_Tst1/aufx/gain/Test: Gain","attributes":{"title":"Custom Gain","activated":"true"}}},
  {"state":"Validated","meta":{"id":"ignored","type":"BuiltIn","attributes":{"title":"Gain"}}}
]}`

func TestCachedPluginInventory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "known_audio_plugins.json")
	if err := os.WriteFile(path, []byte(registryFixture), 0600); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	result, err := Read(t.Context(), policy, Request{Registry: path})
	if err != nil || result.Registry.Status != "available" || result.RegistryVersion != 4 || len(result.Plugins) != 4 {
		t.Fatal(result, err)
	}
	states := map[string]Plugin{}
	for _, plugin := range result.Plugins {
		states[plugin.Name] = plugin
		if plugin.ProjectHosting || plugin.Reason != unsupported {
			t.Fatal(plugin)
		}
	}
	au, vst, broken := states["AULowpass"], states["Gain"], states["Broken.vst3"]
	if au.Enabled == nil || !*au.Enabled || au.Format != "audio_unit" || au.ValidationState != "Validated" || au.RealtimeCapable == nil || !*au.RealtimeCapable ||
		vst.Enabled == nil || *vst.Enabled || vst.Format != "vst3" || vst.ParameterDiscovery || broken.ValidationState != "Failed" || broken.Enabled != nil {
		t.Fatal(states)
	}
	if nativeAudioUnitSupported && (au.StandaloneAudioUnit != "lpas" || au.AudioUnitManufacturer != "appl" || !au.ParameterDiscovery) {
		t.Fatal(au)
	}
	custom := states["Custom Gain"]
	if nativeAudioUnitSupported && (custom.StandaloneAudioUnit != "gain" || custom.AudioUnitManufacturer != "Tst1" || !custom.ParameterDiscovery) {
		t.Fatal(custom)
	}
	result.ReduceDetail()
	for _, plugin := range result.Plugins {
		if plugin.ID != "" {
			t.Fatal(plugin)
		}
	}
	restricted, err := filescope.New([]string{t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restricted.Close()
	result, err = Read(t.Context(), restricted, Request{Registry: path})
	if err != nil || result.Registry.Reason != "outside_read_roots" || len(result.Plugins) != 0 {
		t.Fatal(result, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err = Read(t.Context(), policy, Request{Registry: path})
	if err != nil || result.Registry.Reason != "registry_invalid" || len(result.Plugins) != 0 {
		t.Fatal(result, err)
	}
}

func TestBundleDiscoveryDoesNotFollowDirectorySymlinks(t *testing.T) {
	dir := t.TempDir()
	for _, relative := range []string{"Vendor/Compressor.vst3/Contents", "Filter.VST3/Contents", "Vendor/NotAPlugin"} {
		if err := os.MkdirAll(filepath.Join(dir, relative), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "Link.vst3")); err != nil {
		t.Fatal(err)
	}
	policy, err := filescope.New([]string{dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()
	result := Inventory{}
	result.scanBundleRoots(t.Context(), policy, []bundleRoot{{base: dir, location: "user", format: "vst3", extension: ".vst3"}})
	if len(result.BundleCandidates) != 2 || result.BundleCandidates[0].Name != "Filter.VST3" || result.BundleCandidates[1].Name != "Vendor/Compressor.vst3" || result.BundleSources[0].Status != "available" {
		t.Fatal(result)
	}
}
