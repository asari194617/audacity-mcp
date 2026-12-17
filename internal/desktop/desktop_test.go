package desktop

import (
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
}

func pointer[T any](v T) *T { return &v }
func fixture() *fakeBackend {
	return &fakeBackend{apps: []Application{{42, pointer("4.0.2")}}, trusted: true, window: 8, tree: map[Element]fakeNode{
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
	return pointer(node.role), nil
}
func (f *fakeBackend) Enabled(e Element) (*bool, error) { return f.tree[e].enabled, nil }
func (f *fakeBackend) Press(Element) error              { f.pressed = true; return nil }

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
	out, err := c.Invoke([]string{"Edit", "Clip", "Split"}, pointer("Demo"))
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
		if _, err := c.Invoke(test.path, pointer("Wrong")); err == nil || !strings.Contains(err.Error(), test.msg) {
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
