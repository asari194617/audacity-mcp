//go:build !darwin || !cgo

package desktop

type Native struct{}

func (Native) Trusted(bool) (bool, error)                { return false, errUnsupported }
func (Native) Metadata() (*string, []Application, error) { return nil, nil, errUnsupported }
func (Native) Open(int) (Session, error)                 { return nil, errUnsupported }
