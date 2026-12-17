// Package desktop implements the Audacity 4 compatibility tools.
package desktop

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

type Application struct {
	PID     int
	Version *string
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
	Press(Element) error
}

type Status struct {
	InstalledVersion     *string `json:"installed_version"`
	RunningProcesses     []int   `json:"running_processes"`
	AccessibilityGranted bool    `json:"accessibility_granted"`
	FocusedWindow        *string `json:"focused_window"`
}

type MenuItem struct {
	Title      string   `json:"title"`
	Path       []string `json:"path"`
	Enabled    *bool    `json:"enabled"`
	HasSubmenu bool     `json:"has_submenu"`
}

type MenuResult struct {
	Path          []string   `json:"path"`
	Items         []MenuItem `json:"items"`
	FocusedWindow *string    `json:"focused_window"`
}

type ActionResult struct {
	Path                []string `json:"path"`
	Dispatched          bool     `json:"dispatched"`
	FocusedWindowBefore *string  `json:"focused_window_before"`
}

type Controller struct {
	backend Backend
	mu      sync.Mutex
}

func New(backend Backend) *Controller {
	return &Controller{backend: backend}
}

func (c *Controller) Status(prompt bool) (Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	version, apps, err := c.backend.Metadata()
	if err != nil {
		return Status{}, err
	}
	trusted, err := c.backend.Trusted(prompt)
	if err != nil {
		return Status{}, err
	}
	status := Status{
		InstalledVersion:     version,
		RunningProcesses:     make([]int, 0, len(apps)),
		AccessibilityGranted: trusted,
	}
	for _, app := range apps {
		status.RunningProcesses = append(status.RunningProcesses, app.PID)
	}
	if len(apps) != 1 {
		return status, nil
	}
	if apps[0].Version != nil {
		status.InstalledVersion = apps[0].Version
	}
	if !trusted {
		return status, nil
	}
	session, err := c.backend.Open(apps[0].PID)
	if err != nil {
		return Status{}, err
	}
	defer session.Close()
	status.FocusedWindow, err = windowTitle(session)
	return status, err
}

func (c *Controller) Menu(path []string) (MenuResult, error) {
	if err := validatePath(path); err != nil {
		return MenuResult{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	session, err := c.target()
	if err != nil {
		return MenuResult{}, err
	}
	defer session.Close()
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
			return MenuResult{}, err
		}
		submenu, err := hasSubmenu(session, entry.element)
		if err != nil {
			return MenuResult{}, err
		}
		result.Items = append(result.Items, MenuItem{entry.title, append(slices.Clone(result.Path), entry.title), enabled, submenu})
	}
	result.FocusedWindow, err = windowTitle(session)
	return result, err
}

func (c *Controller) Invoke(path []string, expected *string) (ActionResult, error) {
	if err := validatePath(path); err != nil {
		return ActionResult{}, err
	}
	if len(path) < 2 {
		return ActionResult{}, errors.New("specify a command path, including its top-level menu")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	session, err := c.target()
	if err != nil {
		return ActionResult{}, err
	}
	defer session.Close()
	element, err := resolve(session, path)
	if err != nil {
		return ActionResult{}, err
	}
	submenu, err := hasSubmenu(session, element)
	if err != nil {
		return ActionResult{}, err
	}
	if submenu {
		return ActionResult{}, errors.New("that path points to a submenu; choose a command inside it")
	}
	enabled, err := session.Enabled(element)
	if err != nil {
		return ActionResult{}, err
	}
	if enabled == nil || !*enabled {
		return ActionResult{}, errors.New("the command is disabled or its enabled state is unavailable")
	}
	window, err := windowTitle(session)
	if err != nil {
		return ActionResult{}, err
	}
	if expected != nil && (window == nil || *window != *expected) {
		return ActionResult{}, errors.New("the focused Audacity window changed; inspect it before retrying")
	}
	if err := session.Press(element); err != nil {
		return ActionResult{}, err
	}
	return ActionResult{Path: path, Dispatched: true, FocusedWindowBefore: window}, nil
}

func (c *Controller) target() (Session, error) {
	_, apps, err := c.backend.Metadata()
	if err != nil {
		return nil, err
	}
	switch len(apps) {
	case 0:
		return nil, errors.New("open Audacity 4 in your macOS session first")
	case 1:
	default:
		return nil, errors.New("close extra Audacity 4 instances before issuing commands")
	}
	trusted, err := c.backend.Trusted(false)
	if err != nil {
		return nil, err
	}
	if !trusted {
		return nil, errors.New("grant Accessibility access to the process hosting this command")
	}
	return c.backend.Open(apps[0].PID)
}

const (
	MaxMenuPathDepth   = 8
	MaxMenuTitleLength = 240
)

func validatePath(path []string) error {
	msg := "use up to eight nonblank menu titles of at most 240 characters"
	if len(path) > MaxMenuPathDepth {
		return errors.New(msg)
	}
	for _, title := range path {
		if strings.TrimSpace(title) == "" || utf8.RuneCountInString(title) > MaxMenuTitleLength || strings.ContainsRune(title, 0) {
			return errors.New(msg)
		}
	}
	return nil
}

func windowTitle(session Session) (*string, error) {
	window, err := session.Child(session.Root(), "AXFocusedWindow")
	if err != nil || window == 0 {
		return nil, err
	}
	return session.Text(window, "AXTitle")
}

func resolve(session Session, path []string) (Element, error) {
	parent, err := session.Child(session.Root(), "AXMenuBar")
	if err != nil {
		return 0, err
	}
	if parent == 0 {
		return 0, errors.New("Audacity did not expose its menu bar; bring it to the foreground")
	}
	for index, title := range path {
		items, err := namedItems(session, parent, index == 0)
		if err != nil {
			return 0, err
		}
		var match Element
		for _, item := range items {
			if item.title != title {
				continue
			}
			if match != 0 {
				return 0, fmt.Errorf("menu path is ambiguous at %q", title)
			}
			match = item.element
		}
		if match == 0 {
			return 0, fmt.Errorf("menu path not found at %q; list the current menu first", title)
		}
		parent = match
	}
	return parent, nil
}

type namedItem struct {
	title   string
	element Element
}

func namedItems(session Session, parent Element, topLevel bool) ([]namedItem, error) {
	children, err := session.Children(parent)
	if err != nil {
		return nil, err
	}
	var result []namedItem
	for _, child := range children {
		role, err := session.Text(child, "AXRole")
		if err != nil {
			return nil, err
		}
		nodes := []Element{child}
		if role != nil && *role == "AXMenu" {
			nodes, err = session.Children(child)
			if err != nil {
				return nil, err
			}
		}
		for _, node := range nodes {
			title, err := session.Text(node, "AXTitle")
			if err != nil {
				return nil, err
			}
			if title == nil || *title == "" || (topLevel && slices.Contains([]string{"Apple", "Audacity", "Audacity 4"}, *title)) {
				continue
			}
			result = append(result, namedItem{*title, node})
		}
	}
	return result, nil
}

func hasSubmenu(session Session, element Element) (bool, error) {
	role, err := session.Text(element, "AXRole")
	if err != nil {
		return false, err
	}
	if role != nil && (*role == "AXMenuBarItem" || *role == "AXMenu") {
		return true, nil
	}
	children, err := session.Children(element)
	if err != nil {
		return false, err
	}
	for _, child := range children {
		role, err := session.Text(child, "AXRole")
		if err != nil {
			return false, err
		}
		if role != nil && (*role == "AXMenu" || *role == "AXMenuItem") {
			return true, nil
		}
	}
	return false, nil
}
