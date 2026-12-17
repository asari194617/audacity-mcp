//go:build darwin && cgo

package desktop

/*
#cgo LDFLAGS: -framework AppKit -framework ApplicationServices
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"unsafe"
)

type Native struct{}

func (Native) Trusted(prompt bool) (bool, error) {
	flag := C.int(0)
	if prompt {
		flag = 1
	}
	return C.audacity_trusted(flag) != 0, nil
}

func (Native) Metadata() (*string, []Application, error) {
	data := C.audacity_metadata()
	if data == nil {
		return nil, nil, errors.New("could not discover Audacity 4 via AppKit")
	}
	defer C.free(unsafe.Pointer(data))
	var result struct {
		Version *string
		Apps    []Application
	}
	err := json.Unmarshal([]byte(C.GoString(data)), &result)
	return result.Version, result.Apps, err
}

func (Native) Open(pid int) (Session, error) {
	root := C.audacity_root(C.int(pid))
	if root == 0 {
		return nil, errors.New("could not open the Audacity Accessibility session")
	}
	if status := C.audacity_timeout(root, 2); status != 0 {
		C.audacity_release(root)
		return nil, axError("set timeout", int(status))
	}
	return &nativeSession{root: Element(root), pid: pid, held: []C.uintptr_t{root}}, nil
}

type nativeSession struct {
	root Element
	pid  int
	held []C.uintptr_t
}

func (s *nativeSession) Root() Element { return s.root }

func (s *nativeSession) Close() {
	for i := len(s.held) - 1; i >= 0; i-- {
		C.audacity_release(s.held[i])
	}
	s.held = nil
}

func (s *nativeSession) attribute(node Element, name string) (C.uintptr_t, error) {
	key := C.CString(name)
	defer C.free(unsafe.Pointer(key))
	result := C.audacity_attribute(C.uintptr_t(node), key)
	if result.value != 0 {
		s.held = append(s.held, result.value)
	}
	if result.error != 0 {
		return 0, axError("read "+name, int(result.error))
	}
	return result.value, nil
}

func (s *nativeSession) Child(node Element, name string) (Element, error) {
	value, err := s.attribute(node, name)
	return Element(value), err
}

func (s *nativeSession) Children(node Element) ([]Element, error) {
	value, err := s.attribute(node, "AXChildren")
	if err != nil || value == 0 {
		return nil, err
	}
	children := make([]Element, int(C.audacity_count(value)))
	for index := range children {
		children[index] = Element(C.audacity_item(value, C.size_t(index)))
	}
	return children, nil
}

func (s *nativeSession) Text(node Element, name string) (*string, error) {
	value, err := s.attribute(node, name)
	if err != nil || value == 0 {
		return nil, err
	}
	raw := C.audacity_string(value)
	if raw == nil {
		return nil, nil
	}
	defer C.free(unsafe.Pointer(raw))
	text := C.GoString(raw)
	return &text, nil
}

func (s *nativeSession) Enabled(node Element) (*bool, error) {
	value, err := s.attribute(node, "AXEnabled")
	if err != nil {
		return nil, err
	}
	state := C.audacity_boolean(value)
	if state < 0 {
		return nil, nil
	}
	enabled := state == 1
	return &enabled, nil
}

func (s *nativeSession) Press(node Element) error {
	status := C.audacity_press(C.uintptr_t(node), C.int(s.pid))
	switch status {
	case 0:
		return nil
	case 1:
		return errors.New("the menu item is outside the selected Audacity process")
	default:
		return axError("press menu item", int(status))
	}
}

func axError(operation string, status int) error {
	return fmt.Errorf("macOS Accessibility could not %s (AX error %d)", operation, status)
}
