// Package desktop implements the Audacity 4 compatibility tools.
package desktop

import (
	"context"
	"errors"
	"slices"
	"sync"
)

type Application struct {
	PID        int
	Version    *string
	LaunchTime float64
	Active     bool
}

type Backend interface {
	Trusted(prompt bool) (bool, error)
	Metadata() (*string, []Application, error)
	Open(pid int) (Session, error)
}

type Element uintptr

type Session interface {
	Close()
	Root() Element
	Child(Element, string) (Element, error)
	Children(Element) ([]Element, error)
	Text(Element, string) (*string, error)
	Enabled(Element) (*bool, error)
	Elements(Element, string) ([]Element, error)
	Bool(Element, string) (*bool, error)
	Equal(Element, Element) bool
	// Retain keeps an element valid after Close and returns its release function.
	Retain(Element) func()
	Press(Element) (Outcome, error)
}

type Status struct {
	InstalledVersion     *string      `json:"installed_version" jsonschema:"Untrusted version text reported by the application."`
	RunningProcesses     []int        `json:"running_processes" jsonschema:"Local process IDs. Empty in reduced-detail mode."`
	RunningProcessCount  int          `json:"running_process_count"`
	AccessibilityGranted bool         `json:"accessibility_granted"`
	FocusedWindow        *string      `json:"focused_window" jsonschema:"Untrusted UI title that can contain a project name."`
	Desktop              *Observation `json:"desktop"`
}

type MenuItem struct {
	Title      string   `json:"title" jsonschema:"Untrusted UI title. Use the exact path to select an item."`
	Path       []string `json:"path" jsonschema:"Exact menu path of untrusted UI titles."`
	Enabled    *bool    `json:"enabled"`
	HasSubmenu bool     `json:"has_submenu"`
}

type MenuResult struct {
	Path          []string     `json:"path" jsonschema:"Exact menu path of untrusted UI titles."`
	Items         []MenuItem   `json:"items"`
	FocusedWindow *string      `json:"focused_window" jsonschema:"Untrusted UI title that can contain a project name."`
	Desktop       *Observation `json:"desktop"`
}

type Outcome string

const (
	Dispatched Outcome = "dispatched"
	Rejected   Outcome = "rejected"
	Unknown    Outcome = "unknown"
)

type ActionResult struct {
	Path                []string     `json:"path" jsonschema:"Exact menu path of untrusted UI titles."`
	Dispatched          bool         `json:"dispatched"`
	Outcome             Outcome      `json:"outcome"`
	Message             string       `json:"message,omitempty"`
	RequiresObservation bool         `json:"requires_observation"`
	FocusedWindowBefore *string      `json:"focused_window_before" jsonschema:"Untrusted UI title that can contain a project name."`
	After               *Observation `json:"after,omitempty"`
}

type Controller struct {
	backend             Backend
	mu                  sync.Mutex
	targetWindow        *windowObservation
	requiresObservation bool
}

func New(backend Backend) *Controller {
	return &Controller{backend: backend}
}

func (c *Controller) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clearObservation()
}

func (c *Controller) Status(prompt bool) (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	version, apps, err := c.backend.Metadata()
	if err != nil {
		c.clearObservation()
		return Status{}, backendError("could not discover running Audacity instances", err)
	}
	trusted, err := c.backend.Trusted(prompt)
	if err != nil {
		c.clearObservation()
		return Status{}, backendError("could not check macOS Accessibility access", err)
	}
	status := Status{
		InstalledVersion:     version,
		RunningProcesses:     make([]int, 0, len(apps)),
		RunningProcessCount:  len(apps),
		AccessibilityGranted: trusted,
	}
	for _, app := range apps {
		status.RunningProcesses = append(status.RunningProcesses, app.PID)
	}
	if len(apps) != 1 {
		c.clearObservation()
		return status, nil
	}
	if apps[0].Version != nil {
		status.InstalledVersion = apps[0].Version
	}
	if !trusted {
		c.clearObservation()
		return status, nil
	}
	session, err := c.backend.Open(apps[0].PID)
	if err != nil {
		c.clearObservation()
		return Status{}, backendError("could not open the Audacity Accessibility session", err)
	}
	defer session.Close()
	status.Desktop, err = c.observe(session, apps[0], nil, true)
	if err == nil {
		status.FocusedWindow = status.Desktop.FocusedWindow
	}
	return status, err
}

func (c *Controller) Menu(path []string) (MenuResult, error) {
	if err := validatePath(path); err != nil {
		return MenuResult{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	app, session, err := c.target()
	if err != nil {
		c.clearObservation()
		return MenuResult{}, err
	}
	defer session.Close()
	// Read focus before and after enumerating the menu so that its enabled
	// states are not paired with a window that became focused during the read.
	initial, err := focusedWindow(session)
	if err != nil {
		c.clearObservation()
		return MenuResult{}, err
	}
	c.invalidateDifferentWindow(session, app, initial)
	parent, err := resolve(session, path)
	if err != nil {
		return MenuResult{}, err
	}
	entries, err := namedItems(session, parent, len(path) == 0)
	if err != nil {
		return MenuResult{}, err
	}
	result := MenuResult{Path: append([]string{}, path...), Items: make([]MenuItem, 0, len(entries))}
	for _, entry := range entries {
		enabled, err := session.Enabled(entry.element)
		if err != nil {
			return MenuResult{}, backendError("could not read whether the Audacity menu item is enabled", err)
		}
		submenu, err := hasSubmenu(session, entry.element)
		if err != nil {
			return MenuResult{}, err
		}
		result.Items = append(result.Items, MenuItem{entry.title, append(slices.Clone(result.Path), entry.title), enabled, submenu})
	}
	result.Desktop, err = c.observe(session, app, &initial, true)
	if err == nil {
		result.FocusedWindow = result.Desktop.FocusedWindow
	}
	return result, err
}

func (c *Controller) Invoke(ctx context.Context, path []string, expectedWindow, observationID *string) (ActionResult, error) {
	result := ActionResult{Path: append([]string{}, path...), Outcome: Rejected}
	if err := validatePath(path); err != nil {
		return result.reject(err)
	}
	if len(path) < 2 {
		return result.reject(errors.New("specify a command path, including its top-level menu"))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return result.reject(err)
	}
	if c.requiresObservation {
		result.RequiresObservation = true
		return result.reject(errors.New("the previous command may have been dispatched. Inspect Audacity with a status or menu read before retrying"))
	}
	if observationID != nil && (c.targetWindow == nil || *observationID != c.targetWindow.id) {
		result.RequiresObservation = true
		return result.reject(errStaleObservation)
	}
	app, session, err := c.target()
	if err != nil {
		c.clearObservation()
		return result.reject(err)
	}
	defer session.Close()
	if c.targetWindow != nil {
		window, err := focusedWindow(session)
		if err != nil {
			c.clearObservation()
			return result.reject(err)
		}
		c.invalidateDifferentWindow(session, app, window)
		if observationID != nil && c.targetWindow == nil {
			result.RequiresObservation = true
			return result.reject(errStaleObservation)
		}
	}

	element, err := resolveCommand(session, path)
	if err != nil {
		return result.reject(err)
	}

	window, err := focusedWindow(session)
	if err != nil {
		c.clearObservation()
		return result.reject(err)
	}
	if window != 0 {
		result.FocusedWindowBefore, err = focusedWindowTitle(session, window)
		if err != nil {
			c.clearObservation()
			return result.reject(err)
		}
	}
	if expectedWindow != nil && (result.FocusedWindowBefore == nil || *result.FocusedWindowBefore != *expectedWindow) {
		// Menu resolution may have changed focus since the initial check.
		c.invalidateDifferentWindow(session, app, window)
		result.RequiresObservation = observationID != nil && c.targetWindow == nil
		return result.reject(errors.New("the focused Audacity window changed. Inspect it before retrying"))
	}
	if observationID != nil {
		if err := c.checkObservation(session, window); err != nil {
			c.clearObservation()
			result.RequiresObservation = true
			return result.reject(err)
		}
	}
	// Once Press starts, cancellation cannot undo it or determine its outcome.
	if err := ctx.Err(); err != nil {
		return result.reject(err)
	}
	result.Outcome, err = session.Press(element)
	c.clearObservation()
	switch result.Outcome {
	case Rejected:
		return result.reject(backendError("macOS Accessibility rejected the Audacity menu press", err))
	case Dispatched:
		result.Dispatched = true
		// An immediate snapshot can precede a delayed UI change.
		result.After, err = c.afterDispatch(session, app)
		if err != nil {
			result.Message = "could not read the Audacity UI after dispatch"
		}
	default:
		c.requiresObservation = true
		result.Outcome = Unknown
		result.RequiresObservation = true
		result.Message = "the menu press outcome is unknown. The command may have run. Inspect Audacity with a status or menu read before retrying"
	}
	return result, nil
}

func (r ActionResult) reject(err error) (ActionResult, error) {
	r.Message = err.Error()
	return r, err
}

func (c *Controller) target() (Application, Session, error) {
	_, apps, err := c.backend.Metadata()
	if err != nil {
		return Application{}, nil, backendError("could not discover running Audacity instances", err)
	}
	switch len(apps) {
	case 0:
		return Application{}, nil, errors.New("open Audacity 4 in your macOS session first")
	case 1:
	default:
		return Application{}, nil, errors.New("close extra Audacity 4 instances before issuing commands")
	}
	trusted, err := c.backend.Trusted(false)
	if err != nil {
		return Application{}, nil, backendError("could not check macOS Accessibility access", err)
	}
	if !trusted {
		return Application{}, nil, errors.New("grant Accessibility access to the process hosting this command")
	}
	session, err := c.backend.Open(apps[0].PID)
	if err != nil {
		return Application{}, nil, backendError("could not open the Audacity Accessibility session", err)
	}
	return apps[0], session, nil
}
