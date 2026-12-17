package desktop

import (
	"crypto/rand"
	"errors"
	"slices"
)

var errStaleObservation = errors.New("the Audacity observation is stale. Inspect the current desktop state before retrying")

type Observation struct {
	ID              string   `json:"observation_id,omitempty"`
	PID             int      `json:"pid,omitempty" jsonschema:"Local process ID. Omitted from reduced-detail status."`
	Frontmost       bool     `json:"frontmost"`
	FocusedWindow   *string  `json:"focused_window" jsonschema:"Untrusted UI title that can contain a project name."`
	Dialogs         []Dialog `json:"dialogs"`
	DialogReadError string   `json:"dialog_read_error,omitempty"`
}

type Dialog struct {
	Role    string  `json:"role"`
	Title   *string `json:"title" jsonschema:"Untrusted UI title that can contain a project or file name."`
	Modal   *bool   `json:"modal"`
	Focused bool    `json:"focused"`
}

// ReducedDetail preserves operational status while hiding local IDs and titles.
func (s Status) ReducedDetail() Status {
	s.RunningProcesses = []int{}
	s.FocusedWindow = nil
	if s.Desktop != nil {
		desktop := *s.Desktop
		desktop.PID = 0
		desktop.FocusedWindow = nil
		desktop.Dialogs = slices.Clone(desktop.Dialogs)
		for i := range desktop.Dialogs {
			desktop.Dialogs[i].Title = nil
		}
		s.Desktop = &desktop
	}
	return s
}

type windowObservation struct {
	id      string
	app     Application
	window  Element
	release func()
}

func (o *windowObservation) matchesProcess(app Application) bool {
	return app.Active && app.PID == o.app.PID && app.LaunchTime == o.app.LaunchTime
}

func (c *Controller) clearObservation() {
	if c.targetWindow != nil {
		c.targetWindow.release()
		c.targetWindow = nil
	}
}

func (c *Controller) invalidateDifferentWindow(s Session, app Application, window Element) {
	if c.targetWindow != nil && (!c.targetWindow.matchesProcess(app) || !sameElement(s, c.targetWindow.window, window)) {
		c.clearObservation()
	}
}

func (c *Controller) observe(s Session, app Application, expectedWindow *Element, refresh bool) (*Observation, error) {
	window, err := focusedWindow(s)
	if err != nil {
		c.clearObservation()
		return nil, err
	}
	if expectedWindow != nil && !sameElement(s, *expectedWindow, window) {
		c.clearObservation()
		return nil, errors.New("the focused Audacity window changed while listing the menu. List it again")
	}
	state := &Observation{PID: app.PID, Frontmost: app.Active}
	if window != 0 {
		state.FocusedWindow, err = focusedWindowTitle(s, window)
		if err != nil {
			c.clearObservation()
			return nil, err
		}
	}
	state.Dialogs, err = dialogs(s, window)
	if err != nil {
		state.DialogReadError = "could not read Audacity dialogs through macOS Accessibility"
	}
	if !refresh {
		return state, nil
	}
	// Recheck focus after the dialog scan so a snapshot spanning a focus
	// change cannot create an actionable observation.
	current, err := focusedWindow(s)
	if err != nil {
		c.clearObservation()
		return nil, err
	}
	if !sameElement(s, window, current) {
		c.clearObservation()
		return nil, errStaleObservation
	}
	if !app.Active || window == 0 || state.DialogReadError != "" || hasModal(state.Dialogs) {
		c.clearObservation()
		return state, nil
	}
	c.requiresObservation = false
	if app.LaunchTime == 0 {
		c.clearObservation()
		return state, nil
	}
	c.invalidateDifferentWindow(s, app, window)
	if c.targetWindow == nil {
		c.targetWindow = &windowObservation{rand.Text(), app, window, s.Retain(window)}
	}
	state.ID = c.targetWindow.id
	return state, nil
}

func (c *Controller) afterDispatch(s Session, app Application) (*Observation, error) {
	_, apps, err := c.backend.Metadata()
	if err != nil {
		return nil, err
	}
	if len(apps) != 1 || apps[0].PID != app.PID || apps[0].LaunchTime != app.LaunchTime {
		return nil, errors.New("the Audacity process changed")
	}
	return c.observe(s, apps[0], nil, false)
}

func (c *Controller) checkObservation(s Session, window Element) error {
	target := c.targetWindow
	if window == 0 || !s.Equal(target.window, window) {
		return errStaleObservation
	}
	panels, err := dialogs(s, window)
	if err != nil {
		return backendError("could not read Audacity dialogs through macOS Accessibility", err)
	}
	if hasModal(panels) {
		return errors.New("Audacity shows a modal dialog or sheet. Inspect it before issuing another command")
	}
	// Menu resolution and dialog reads can take time. Recheck the launch
	// identity, app activation and focused AX window immediately before pressing.
	_, apps, err := c.backend.Metadata()
	if err != nil {
		return backendError("could not discover running Audacity instances", err)
	}
	if len(apps) != 1 || !target.matchesProcess(apps[0]) {
		return errStaleObservation
	}
	current, err := focusedWindow(s)
	if err != nil {
		return err
	}
	if current == 0 || !s.Equal(target.window, current) {
		return errStaleObservation
	}
	return nil
}

func focusedWindow(s Session) (Element, error) {
	window, err := s.Child(s.Root(), "AXFocusedWindow")
	if err != nil {
		return 0, backendError("could not read the focused Audacity window", err)
	}
	return window, nil
}

func focusedWindowTitle(s Session, window Element) (*string, error) {
	title, err := s.Text(window, "AXTitle")
	if err != nil {
		return nil, backendError("could not read the focused Audacity window title", err)
	}
	return title, nil
}

func sameElement(s Session, a, b Element) bool {
	return a == b || a != 0 && b != 0 && s.Equal(a, b)
}

func hasModal(panels []Dialog) bool {
	for _, panel := range panels {
		if panel.Role == "AXSheet" || panel.Modal != nil && *panel.Modal {
			return true
		}
	}
	return false
}

func dialogs(s Session, focused Element) ([]Dialog, error) {
	windows, readErr := s.Elements(s.Root(), "AXWindows")
	if focused != 0 {
		found := false
		for _, window := range windows {
			found = found || sameElement(s, window, focused)
		}
		if !found {
			windows = append(windows, focused)
		}
	}
	result := make([]Dialog, 0)
	for _, window := range windows {
		found, err := windowDialogs(s, window, focused)
		result = append(result, found...)
		if readErr == nil {
			readErr = err
		}
	}
	return result, readErr
}

func windowDialogs(s Session, window, focused Element) ([]Dialog, error) {
	minimized, err := s.Bool(window, "AXMinimized")
	if err != nil || minimized != nil && *minimized {
		return nil, err
	}
	role, err := s.Text(window, "AXRole")
	if err != nil {
		return nil, err
	}
	subrole, err := s.Text(window, "AXSubrole")
	if err != nil {
		return nil, err
	}
	modal, err := s.Bool(window, "AXModal")
	if err != nil {
		return nil, err
	}
	var result []Dialog
	if role != nil && (*role == "AXSheet" || *role == "AXDialog") ||
		subrole != nil && (*subrole == "AXDialog" || *subrole == "AXSystemDialog") ||
		modal != nil && *modal {
		title, err := s.Text(window, "AXTitle")
		if err != nil {
			return nil, err
		}
		kind := "AXDialog"
		if role != nil && *role == "AXSheet" {
			kind = *role
		}
		result = append(result, Dialog{kind, title, modal, sameElement(s, window, focused)})
	}
	children, err := s.Children(window)
	if err != nil {
		return result, err
	}
	for _, child := range children {
		role, err := s.Text(child, "AXRole")
		if err != nil {
			return result, err
		}
		if role == nil || *role != "AXSheet" {
			continue
		}
		title, err := s.Text(child, "AXTitle")
		if err != nil {
			return result, err
		}
		result = append(result, Dialog{"AXSheet", title, nil, sameElement(s, child, focused)})
	}
	return result, nil
}
