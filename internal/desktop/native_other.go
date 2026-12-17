//go:build !darwin || !cgo

package desktop

import "errors"

type Native struct{}

var errUnsupported = errors.New("desktop automation requires a macOS build with cgo enabled")

func (Native) Trusted(bool) (bool, error)                { return false, errUnsupported }
func (Native) Metadata() (*string, []Application, error) { return nil, nil, errUnsupported }
func (Native) Open(int) (Session, error)                 { return nil, errUnsupported }
