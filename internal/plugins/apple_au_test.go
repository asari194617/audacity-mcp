package plugins

import (
	"math"
	"testing"
)

func TestInstalledAppleLowPass(t *testing.T) {
	info, err := DiscoverAudioUnit(t.Context(), AudioUnitQuery{Subtype: "lpas", SampleRate: 48000, Channels: 2})
	if err != nil {
		t.Skipf("The host cannot initialize Apple's low-pass Audio Unit: %v", err)
	}
	t.Logf("low-pass metadata: %+v", info)
	var cutoff *AudioUnitParameter
	for _, param := range info.Parameters {
		if param.Name == "Cutoff Frequency" || param.ID == 0 {
			cutoff = &param
			break
		}
	}
	if cutoff == nil || !cutoff.Writable || cutoff.Minimum > 200 || cutoff.Maximum < 200 {
		t.Fatalf("no writable cutoff parameter: %+v", info)
	}
	for _, frequency := range []float64{100, 8000} {
		host, err := OpenAudioUnit(t.Context(), AudioUnitSettings{Subtype: "lpas", Parameters: []AudioUnitValue{{ID: cutoff.ID, Value: 200}}}, 48000, 2)
		if err != nil {
			t.Fatal(err)
		}
		var square float64
		for block := 0; block < 12; block++ {
			const frames = 4096
			samples := make([]float32, frames*2)
			for frame := range frames {
				samples[frame*2] = float32(.5 * math.Sin(2*math.Pi*frequency*float64(block*frames+frame)/48000))
			}
			if err := host.Process(samples); err != nil {
				host.Close()
				t.Fatal(err)
			}
			if block == 11 {
				for frame := range frames {
					if math.Abs(float64(samples[frame*2+1])) > 1e-7 {
						t.Fatal("low-pass leaked into silent right channel")
					}
					square += float64(samples[frame*2]) * float64(samples[frame*2]) / frames
				}
			}
		}
		host.Close()
		rms := math.Sqrt(square)
		if frequency == 100 && rms < .2 || frequency == 8000 && rms > .015 {
			t.Errorf("%g Hz, RMS %g", frequency, rms)
		}
	}
}

func TestUnknownAudioUnit(t *testing.T) {
	info, err := DiscoverAudioUnit(t.Context(), AudioUnitQuery{Subtype: "abcd"})
	if err == nil || info.ErrorCode != AudioUnitUnavailable {
		t.Fatal(info, err)
	}
}

func TestInstalledAudioUnitTypes(t *testing.T) {
	for _, subtype := range AudioUnitSubtypes() {
		t.Run(subtype, func(t *testing.T) {
			info, err := DiscoverAudioUnit(t.Context(), AudioUnitQuery{Subtype: subtype, SampleRate: 44100, Channels: 1})
			if err != nil {
				t.Skipf("Audio Unit %s unavailable on this system: %v", subtype, err)
			}
			t.Logf("Audio Unit metadata: %+v", info)
			host, err := OpenAudioUnit(t.Context(), AudioUnitSettings{Subtype: subtype}, 44100, 1)
			if err != nil {
				t.Fatal(err)
			}
			defer host.Close()
			if err := host.Process(make([]float32, 1024)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
