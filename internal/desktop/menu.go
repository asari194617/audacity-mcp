package desktop

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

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

func resolve(session Session, path []string) (Element, error) {
	parent, err := session.Child(session.Root(), "AXMenuBar")
	if err != nil {
		return 0, backendError("could not read the Audacity menu bar", err)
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
				return 0, fmt.Errorf("menu path is ambiguous at level %d", index+1)
			}
			match = item.element
		}
		if match == 0 {
			return 0, fmt.Errorf("menu path not found at level %d. List the current menu first", index+1)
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
		return nil, backendError("could not read Audacity menu items", err)
	}
	var result []namedItem
	for _, child := range children {
		role, err := session.Text(child, "AXRole")
		if err != nil {
			return nil, backendError("could not read the Audacity menu item role", err)
		}
		nodes := []Element{child}
		if role != nil && *role == "AXMenu" {
			nodes, err = session.Children(child)
			if err != nil {
				return nil, backendError("could not read Audacity menu items", err)
			}
		}
		for _, node := range nodes {
			title, err := session.Text(node, "AXTitle")
			if err != nil {
				return nil, backendError("could not read the Audacity menu item title", err)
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
		return false, backendError("could not read the Audacity menu item role", err)
	}
	if role != nil && (*role == "AXMenuBarItem" || *role == "AXMenu") {
		return true, nil
	}
	children, err := session.Children(element)
	if err != nil {
		return false, backendError("could not read Audacity submenu items", err)
	}
	for _, child := range children {
		role, err := session.Text(child, "AXRole")
		if err != nil {
			return false, backendError("could not read the Audacity menu item role", err)
		}
		if role != nil && (*role == "AXMenu" || *role == "AXMenuItem") {
			return true, nil
		}
	}
	return false, nil
}

func resolveCommand(session Session, path []string) (Element, error) {
	element, err := resolve(session, path)
	if err != nil {
		return 0, err
	}
	submenu, err := hasSubmenu(session, element)
	if err != nil {
		return 0, err
	}
	if submenu {
		return 0, errors.New("that path points to a submenu; choose a command inside it")
	}
	enabled, err := session.Enabled(element)
	if err != nil {
		return 0, backendError("could not read whether the Audacity menu item is enabled", err)
	}
	if enabled == nil || !*enabled {
		return 0, errors.New("the command is disabled or its enabled state is unavailable")
	}
	return element, nil
}
