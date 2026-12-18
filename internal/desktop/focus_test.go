package desktop

import (
	"errors"
	"testing"
)

func TestTitleGuardInvalidatesObservationOnFocusChange(t *testing.T) {
	for _, tt := range []struct {
		name   string
		withID bool
	}{
		{"both guards", true},
		{"title only", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := fixture()
			f.tree[11] = fakeNode{role: "AXWindow", title: "Other"}
			f.windows = append(f.windows, 11)
			c := New(f)
			t.Cleanup(c.Close)
			path := []string{"Edit", "Clip", "Split"}
			before := observeStatus(t, c)
			if before.ID == "" || before.FocusedWindow == nil {
				t.Fatalf("missing initial guards: %+v", before)
			}
			var id *string
			if tt.withID {
				id = &before.ID
			}
			f.onEnabled = func() { f.window = 11 }
			out, err := c.Invoke(t.Context(), path, before.FocusedWindow, id)
			if err == nil || out.Outcome != Rejected || out.RequiresObservation != tt.withID || f.pressed || f.retained != 0 {
				t.Errorf("focus change: %+v, error %v, pressed %v, retained %d", out, err, f.pressed, f.retained)
			}

			// Returning to the original window must not revive the old ID.
			f.onEnabled = nil
			f.window = 8
			out, err = c.Invoke(t.Context(), path, before.FocusedWindow, &before.ID)
			if !errors.Is(err, errStaleObservation) || out.Outcome != Rejected || !out.RequiresObservation || f.pressed {
				t.Fatalf("stale retry: %+v, error %v, pressed %v", out, err, f.pressed)
			}

			if tt.withID {
				fresh := observeStatus(t, c)
				if fresh.ID == "" || fresh.ID == before.ID {
					t.Fatalf("expected a new observation: %+v", fresh)
				}
				id = &fresh.ID
			}
			out, err = c.Invoke(t.Context(), path, before.FocusedWindow, id)
			if err != nil || out.Outcome != Dispatched || !f.pressed {
				t.Fatalf("valid retry: %+v, error %v, pressed %v", out, err, f.pressed)
			}
		})
	}
}
