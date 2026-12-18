package desktop

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestReducedStatusPreservesUsableObservationAndMenuTitles(t *testing.T) {
	const title = "  Chorus \"B\" <draft> — 雨\nTake 2  "
	f := fixture()
	project := f.tree[f.window]
	project.title = title
	f.tree[f.window] = project
	f.tree[11] = fakeNode{role: "AXWindow", title: title}
	f.subroles[11] = "AXDialog"
	f.modal[11] = false
	f.windows = append(f.windows, 11)
	command := f.tree[7]
	command.title = title
	f.tree[7] = command

	c := New(f)
	t.Cleanup(c.Close)
	status, err := c.Status(false)
	if err != nil || status.Desktop == nil || status.Desktop.ID == "" {
		t.Fatalf("missing status observation %+v, %v", status, err)
	}
	reduced := status.ReducedDetail()
	if len(reduced.RunningProcesses) != 0 || reduced.RunningProcessCount != 1 || reduced.FocusedWindow != nil ||
		reduced.Desktop.PID != 0 || reduced.Desktop.FocusedWindow != nil || reduced.Desktop.Dialogs[0].Title != nil ||
		!reduced.Desktop.Frontmost || reduced.Desktop.Dialogs[0].Role != "AXDialog" || reduced.Desktop.ID != status.Desktop.ID {
		t.Fatalf("incorrect reduced status %+v", reduced)
	}
	data, err := json.Marshal(reduced)
	if err != nil || strings.Contains(string(data), `"pid"`) || strings.Contains(string(data), "Chorus") {
		t.Fatalf("reduced status leaks local detail: %s, %v", data, err)
	}
	if status.Desktop.PID != 42 || *status.FocusedWindow != title || *status.Desktop.Dialogs[0].Title != title {
		t.Fatal("redaction modified the original status")
	}
	menu, err := c.Menu([]string{"Edit", "Clip"})
	if err != nil || *menu.FocusedWindow != title || len(menu.Items) != 1 || menu.Items[0].Title != title {
		t.Fatalf("menu changed the literal title %+v, %v", menu, err)
	}
	action, err := c.Invoke(t.Context(), menu.Items[0].Path, menu.FocusedWindow, &reduced.Desktop.ID)
	if err != nil || !action.Dispatched || action.Path[2] != title {
		t.Fatalf("redaction interfered with guarded dispatch %+v, %v", action, err)
	}
}

func TestActionDiagnosticsOmitInputAndBackendText(t *testing.T) {
	f := fixture()
	c := New(f)
	t.Cleanup(c.Close)
	const localText = "/private/example.aup4"
	action, err := c.Invoke(t.Context(), []string{"Edit", localText}, nil, nil)
	if err == nil || action.Message != "menu path not found at level 2. List the current menu first" {
		t.Fatalf("unexpected diagnostic %+v, %v", action, err)
	}
	f.pressOutcome = Rejected
	f.pressErr = errors.New("cannot press in " + localText)
	action, err = c.Invoke(t.Context(), []string{"Edit", "Clip", "Split"}, nil, nil)
	if !errors.Is(err, f.pressErr) || strings.Contains(err.Error(), localText) || strings.Contains(action.Message, localText) {
		t.Fatalf("raw backend message reached the client: %+v, %v", action, err)
	}
}
