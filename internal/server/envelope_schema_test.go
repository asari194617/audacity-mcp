package server

import (
	"encoding/json"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
)

func TestEnvelopeSchemaDiscovery(t *testing.T) {
	schema, err := projectBatchSchema().Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		edit  string
		valid bool
	}{
		{`{"track":0,"envelope_edit":{"clip_index":0,"operation":"set","time_seconds":0,"gain_linear":0.5}}`, true},
		{`{"track":0,"envelope_edit":{"clip_index":0,"operation":"move","time_seconds":0,"to_time_seconds":0.5}}`, true},
		{`{"track":0,"envelope_edit":{"clip_index":0,"operation":"remove","time_seconds":0}}`, true},
		{`{"track":0,"envelope_edit":{"clip_index":0,"operation":"set","time_seconds":0}}`, false},
		{`{"track":0,"envelope_edit":{"clip_index":0,"operation":"remove","time_seconds":0,"gain_linear":1}}`, false},
		{`{"track":0,"envelope_edit":{"clip_index":0,"operation":"move","time_seconds":0}}`, false},
		{`{"track":0,"envelope_edit":{"operation":"remove","time_seconds":0}}`, false},
		{`{"track":0,"envelope_edit":{"clip_index":0,"operation":"remove","time_seconds":null}}`, false},
		{`{"track":0,"envelope_edit":{"clip_index":0,"operation":"set","time_seconds":0,"gain_linear":5}}`, false},
		{`{"track":0,"envelope_edit":null,"mute":false}`, true},
	} {
		var args any
		data := `{"jobs":[{"input":"x.aup3","output_project":"y.aup4","edits":[` + test.edit + `]}]}`
		if err := json.Unmarshal([]byte(data), &args); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(args); (err == nil) != test.valid {
			t.Errorf("validate %s: %v", test.edit, err)
		}
	}
}
