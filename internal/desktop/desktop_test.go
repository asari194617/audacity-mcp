package desktop

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeNode struct {
	role, title string
	children    []Element
	enabled     *bool
}
type fakeBackend struct {
	apps                       []Application
	trusted, prompted, pressed bool
	window                     Element
	tree                       map[Element]fakeNode
	windows                    []Element
	subroles                   map[Element]string
	modal, minimized           map[Element]bool
	pressOutcome               Outcome
	pressErr                   error
	onPress, onEnabled         func()
	metadataCalls              int
	retained                   int
	windowListError            error
}

func pointer[T any](v T) *T { return &v }
func fixture() *fakeBackend {
	return &fakeBackend{
		apps:    []Application{{PID: 42, Version: pointer("4.0.2"), LaunchTime: 123, Active: true}},
		trusted: true, window: 8, windows: []Element{8},
		subroles: make(map[Element]string), modal: make(map[Element]bool), minimized: make(map[Element]bool),
		pressOutcome: Dispatched, tree: map[Element]fakeNode{
			2:  {"AXMenuBar", "", []Element{3, 9}, nil},
			3:  {"AXMenuBarItem", "Edit", []Element{4}, pointer(true)},
			4:  {"AXMenu", "", []Element{5, 10}, nil},
			5:  {"AXMenuItem", "Clip", []Element{6}, pointer(true)},
			6:  {"AXMenu", "", []Element{7}, nil},
			7:  {"AXMenuItem", "Split", nil, pointer(true)},
			8:  {"AXWindow", "Demo", nil, nil},
			9:  {"AXMenuBarItem", "Audacity", nil, nil},
			10: {"AXMenuItem", "Undo", nil, pointer(false)},
		}}
}
func (f *fakeBackend) Trusted(prompt bool) (bool, error) { f.prompted = prompt; return f.trusted, nil }
func (f *fakeBackend) Metadata() (*string, []Application, error) {
	f.metadataCalls++
	return pointer("4.0.2"), f.apps, nil
}
func (f *fakeBackend) Open(int) (Session, error) { return f, nil }
func (f *fakeBackend) Close()                    {}
func (f *fakeBackend) Root() Element             { return 1 }
func (f *fakeBackend) Child(_ Element, name string) (Element, error) {
	if name == "AXFocusedWindow" {
		return f.window, nil
	}
	if _, ok := f.tree[2]; ok {
		return 2, nil
	}
	return 0, nil
}
func (f *fakeBackend) Children(e Element) ([]Element, error) { return f.tree[e].children, nil }
func (f *fakeBackend) Text(e Element, name string) (*string, error) {
	node := f.tree[e]
	if name == "AXTitle" {
		return pointer(node.title), nil
	}
	if name == "AXSubrole" {
		return pointer(f.subroles[e]), nil
	}
	return pointer(node.role), nil
}
func (f *fakeBackend) Enabled(e Element) (*bool, error) {
	if f.onEnabled != nil {
		f.onEnabled()
	}
	return f.tree[e].enabled, nil
}
func (f *fakeBackend) Bool(e Element, name string) (*bool, error) {
	var value bool
	var ok bool
	switch name {
	case "AXMinimized":
		value, ok = f.minimized[e]
	case "AXModal":
		value, ok = f.modal[e]
	}
	if ok {
		return pointer(value), nil
	}
	return nil, nil
}
func (f *fakeBackend) Elements(e Element, name string) ([]Element, error) {
	if name == "AXWindows" {
		return f.windows, f.windowListError
	}
	return f.Children(e)
}
func (f *fakeBackend) Equal(a, b Element) bool { return a == b }
func (f *fakeBackend) Retain(Element) func() {
	f.retained++
	return func() { f.retained-- }
}
func (f *fakeBackend) Press(Element) (Outcome, error) {
	f.pressed = true
	if f.onPress != nil {
		f.onPress()
	}
	return f.pressOutcome, f.pressErr
}

func TestDesktopCompatibility(t *testing.T) {
	f := fixture()
	c := New(f)
	status, err := c.Status(true)
	if err != nil || !f.prompted || *status.InstalledVersion != "4.0.2" || *status.FocusedWindow != "Demo" {
		t.Fatal(status, err)
	}
	menu, err := c.Menu(nil)
	if err != nil || len(menu.Items) != 1 || menu.Items[0].Title != "Edit" {
		t.Fatal(menu, err)
	}
	menu, err = c.Menu([]string{"Edit", "Clip"})
	if err != nil || len(menu.Items) != 1 || menu.Items[0].Title != "Split" {
		t.Fatal(menu, err)
	}
	out, err := c.Invoke(t.Context(), []string{"Edit", "Clip", "Split"}, pointer("Demo"), nil)
	if err != nil || !out.Dispatched || !f.pressed {
		t.Fatal(out, err)
	}
}

func TestDesktopRefusesInvalidOrStaleActions(t *testing.T) {
	f := fixture()
	c := New(f)
	for _, test := range []struct {
		path []string
		msg  string
	}{
		{nil, "command path"},
		{[]string{"Edit", "Clip"}, "submenu"},
		{[]string{"Edit", "Undo"}, "disabled"},
		{[]string{"Edit", "Bogus"}, "not found"},
		{[]string{"Edit", ""}, "nonblank"},
		{[]string{"Edit", "Clip", "Split"}, "window changed"},
	} {
		if _, err := c.Invoke(t.Context(), test.path, pointer("Wrong"), nil); err == nil || !strings.Contains(err.Error(), test.msg) {
			t.Fatal(test, err)
		}
	}
	edit := f.tree[4]
	edit.children = append(edit.children, 5)
	f.tree[4] = edit
	if _, err := c.Menu([]string{"Edit", "Clip"}); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatal(err)
	}
	if f.pressed {
		t.Fatal("invalid action dispatched")
	}
}

func TestInvokeCanceledWhileQueued(t *testing.T) {
	f := fixture()
	c := New(f)
	t.Cleanup(c.Close)
	before := observeStatus(t, c)
	reads := f.metadataCalls
	path := []string{"Edit", "Clip", "Split"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// Keep the desktop busy until the incoming request has been canceled.
	c.mu.Lock()
	started, done := make(chan struct{}), make(chan struct{})
	var result ActionResult
	var err error
	go func() {
		close(started)
		result, err = c.Invoke(ctx, path, nil, &before.ID)
		close(done)
	}()
	<-started
	cancel()
	c.mu.Unlock()
	<-done
	if !errors.Is(err, context.Canceled) || result.Outcome != Rejected || result.Dispatched || f.pressed || f.metadataCalls != reads {
		t.Fatalf("queued call = %+v, %v, pressed %v, extra reads %d", result, err, f.pressed, f.metadataCalls-reads)
	}
	if result, err := c.Invoke(t.Context(), path, nil, &before.ID); err != nil || !result.Dispatched || !f.pressed {
		t.Fatalf("subsequent call = %+v, %v", result, err)
	}
}

func TestInvokeCancellationDuringPressPreservesOutcome(t *testing.T) {
	for _, outcome := range []Outcome{Dispatched, Unknown} {
		t.Run(string(outcome), func(t *testing.T) {
			f := fixture()
			c := New(f)
			t.Cleanup(c.Close)
			before := observeStatus(t, c)
			path := []string{"Edit", "Clip", "Split"}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f.onPress, f.pressOutcome = cancel, outcome
			result, err := c.Invoke(ctx, path, nil, &before.ID)
			if err != nil || !f.pressed || result.Outcome != outcome || f.retained != 0 {
				t.Fatalf("press = %+v, %v, retained %d", result, err, f.retained)
			}
			if outcome == Dispatched {
				if !result.Dispatched || result.After == nil {
					t.Fatalf("missing dispatch snapshot: %+v", result)
				}
				return
			}
			if result.Dispatched || !result.RequiresObservation {
				t.Fatalf("missing unknown-outcome warning: %+v", result)
			}
			f.pressed = false
			if retry, err := c.Invoke(t.Context(), path, nil, nil); err == nil || !retry.RequiresObservation || f.pressed {
				t.Fatalf("allowed retry without observation: %+v, %v", retry, err)
			}
		})
	}
}

func TestDesktopUnavailableStates(t *testing.T) {
	f := fixture()
	c := New(f)
	f.trusted = false
	status, err := c.Status(false)
	if err != nil || status.FocusedWindow != nil || status.AccessibilityGranted {
		t.Fatal(status, err)
	}
	if _, err := c.Menu(nil); err == nil || !strings.Contains(err.Error(), "Accessibility") {
		t.Fatal(err)
	}
	f.trusted = true
	f.apps = append(f.apps, Application{PID: 43})
	if _, err := c.Menu(nil); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Fatal(err)
	}
	f.apps = nil
	if _, err := c.Menu(nil); err == nil || !strings.Contains(err.Error(), "open Audacity") {
		t.Fatal(err)
	}
	f.apps = []Application{{PID: 42}}
	f.window = 0
	if status, err := c.Status(false); err != nil || status.FocusedWindow != nil || *status.InstalledVersion != "4.0.2" {
		t.Fatal(status, err)
	}
	delete(f.tree, 2)
	if _, err := c.Menu(nil); err == nil || !strings.Contains(err.Error(), "menu bar") {
		t.Fatal(err)
	}
}

func TestObservationBindsFocusedWindowAndProcess(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*fakeBackend)
	}{
		{"same-title window", func(f *fakeBackend) { f.window = 11 }},
		{"Audacity no longer frontmost", func(f *fakeBackend) { f.apps[0].Active = false }},
		{"new process", func(f *fakeBackend) { f.apps[0].PID = 43 }},
		{"PID reuse", func(f *fakeBackend) { f.apps[0].LaunchTime++ }},
		{"window changed during resolution", func(f *fakeBackend) { f.onEnabled = func() { f.window = 11 } }},
		{"process changed during resolution", func(f *fakeBackend) { f.onEnabled = func() { f.apps[0].LaunchTime++ } }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := fixture()
			f.tree[11] = f.tree[8]
			f.windows = append(f.windows, 11)
			c := New(f)
			t.Cleanup(c.Close)
			state := observeStatus(t, c)
			menu, err := c.Menu([]string{"Edit", "Clip"})
			if err != nil || menu.Desktop.ID == "" || menu.Desktop.ID != state.ID || f.retained != 1 {
				t.Fatalf("menu did not reuse the observed window: %+v, %v", menu, err)
			}
			tt.change(f)
			result, err := c.Invoke(t.Context(), []string{"Edit", "Clip", "Split"}, pointer("Demo"), &state.ID)
			if !errors.Is(err, errStaleObservation) || result.Outcome != Rejected ||
				!result.RequiresObservation || f.pressed || f.retained != 0 {
				t.Fatalf("unexpected result %+v, error %v, pressed %v, retained %d", result, err, f.pressed, f.retained)
			}
		})
	}
}

func TestObservationReissuedAfterDispatchOrObservedFocusChange(t *testing.T) {
	f := fixture()
	f.tree[11] = f.tree[8]
	c := New(f)
	t.Cleanup(c.Close)
	before := observeStatus(t, c)
	f.window = 11
	other := observeStatus(t, c)
	f.window = 8
	fresh := observeStatus(t, c)
	if other.ID == before.ID || fresh.ID == before.ID || fresh.ID == other.ID {
		t.Fatal("reused a preceding focus observation", before, other, fresh)
	}
	path := []string{"Edit", "Clip", "Split"}
	result, err := c.Invoke(t.Context(), path, nil, &fresh.ID)
	if err != nil || result.Outcome != Dispatched || !result.Dispatched || result.After == nil || result.After.ID != "" || f.retained != 0 {
		t.Fatalf("unexpected dispatch %+v, %v", result, err)
	}
	if result, err := c.Invoke(t.Context(), path, nil, &fresh.ID); !errors.Is(err, errStaleObservation) || result.Outcome != Rejected {
		t.Fatalf("reused a consumed observation %+v, %v", result, err)
	}
	if again := observeStatus(t, c); again.ID == fresh.ID {
		t.Fatal("reissued the dispatched observation")
	}
}

func TestObservationReportsModalAndDelayedOutcomes(t *testing.T) {
	path := []string{"Edit", "Clip", "Split"}
	t.Run("dispatch opens a dialog", func(t *testing.T) {
		f := fixture()
		c := New(f)
		t.Cleanup(c.Close)
		f.onPress = func() {
			f.tree[12] = fakeNode{role: "AXWindow", title: "Export"}
			f.subroles[12] = "AXDialog"
			f.modal[12] = true
			f.windows = append(f.windows, 12)
			f.window = 12
		}
		before := observeStatus(t, c)
		out, err := c.Invoke(t.Context(), path, nil, &before.ID)
		if err != nil || out.Outcome != Dispatched || out.After == nil || len(out.After.Dialogs) != 1 {
			t.Fatalf("missing post-dispatch dialog %+v, %v", out, err)
		}
		dialog := out.After.Dialogs[0]
		if dialog.Title == nil || *dialog.Title != "Export" || dialog.Modal == nil || !*dialog.Modal || !dialog.Focused {
			t.Fatalf("wrong dialog %+v", dialog)
		}
		if state := observeStatus(t, c); state.ID != "" || len(state.Dialogs) != 1 {
			t.Fatalf("modal observation was actionable %+v", state)
		}
	})
	t.Run("unknown before a delayed sheet", func(t *testing.T) {
		f := fixture()
		c := New(f)
		t.Cleanup(c.Close)
		f.pressOutcome = Unknown
		f.pressErr = errors.New("AX timed out on /private/example.aup4")
		before := observeStatus(t, c)
		out, err := c.Invoke(t.Context(), path, nil, &before.ID)
		if err != nil || out.Dispatched || out.Outcome != Unknown || out.After != nil ||
			!out.RequiresObservation || !strings.Contains(out.Message, "may have run") ||
			strings.Contains(out.Message, "/private/example.aup4") {
			t.Fatalf("unexpected timeout %+v, %v", out, err)
		}
		f.pressed = false
		if out, err = c.Invoke(t.Context(), path, pointer("Demo"), nil); err == nil || out.Outcome != Rejected || !out.RequiresObservation || f.pressed {
			t.Fatalf("allowed a title-based retry without observing %+v, %v", out, err)
		}
		f.tree[13] = fakeNode{role: "AXSheet", title: "Save"}
		project := f.tree[8]
		project.children = []Element{13}
		f.tree[8] = project
		if state := observeStatus(t, c); state.ID != "" || len(state.Dialogs) != 1 || state.Dialogs[0].Role != "AXSheet" {
			t.Fatalf("missing delayed sheet %+v", state)
		}
		project.children = nil
		f.tree[8] = project
		fresh := observeStatus(t, c)
		f.pressOutcome, f.pressErr = Dispatched, nil
		if out, err = c.Invoke(t.Context(), path, nil, &fresh.ID); err != nil || out.Outcome != Dispatched || fresh.ID == before.ID {
			t.Fatalf("fresh observation failed %+v, %v", out, err)
		}
	})
	t.Run("sheet appears before dispatch without changing the focused AX window", func(t *testing.T) {
		f := fixture()
		c := New(f)
		t.Cleanup(c.Close)
		before := observeStatus(t, c)
		f.tree[13] = fakeNode{role: "AXSheet"}
		project := f.tree[8]
		project.children = []Element{13}
		f.tree[8] = project
		out, err := c.Invoke(t.Context(), path, nil, &before.ID)
		if err == nil || out.Outcome != Rejected || f.pressed || !out.RequiresObservation {
			t.Fatalf("issued a command with a sheet attached %+v, %v", out, err)
		}
	})
}

func TestObservationReportsPartialDialogRead(t *testing.T) {
	f := fixture()
	c := New(f)
	t.Cleanup(c.Close)
	f.tree[11] = fakeNode{role: "AXWindow", title: "Minimized"}
	f.modal[11], f.minimized[11] = true, true
	f.windows = append(f.windows, 11)
	if before := observeStatus(t, c); before.ID == "" || len(before.Dialogs) != 0 {
		t.Fatalf("included a minimized dialog %+v", before)
	}
	f.windowListError = errors.New("AX window list unavailable for /private/example.aup4")
	state := observeStatus(t, c)
	if state.ID != "" || state.DialogReadError != "could not read Audacity dialogs through macOS Accessibility" || f.retained != 0 {
		t.Fatalf("unexpected partial observation %+v", state)
	}
}

func observeStatus(t *testing.T, c *Controller) *Observation {
	t.Helper()
	status, err := c.Status(false)
	if err != nil || status.Desktop == nil {
		t.Fatalf("missing desktop state %+v, %v", status, err)
	}
	return status.Desktop
}
