// Package diagnostic formats errors that can be returned to clients.
package diagnostic

import (
	"errors"
	"io/fs"
)

type publicError struct {
	message string
	cause   error
}

func (err publicError) Error() string { return err.message }
func (err publicError) Unwrap() error { return err.cause }

// Wrap reports a server-authored message while retaining the underlying cause
// for classification. The message must not include input or process text.
func Wrap(message string, cause error) error {
	return publicError{message: message, cause: cause}
}

// FileError describes a filesystem failure without echoing system paths.
func FileError(action string, cause error) error {
	switch {
	case errors.Is(cause, fs.ErrExist):
		return Wrap(action+": already exists", cause)
	case errors.Is(cause, fs.ErrNotExist):
		return Wrap(action+": file or directory not found", cause)
	case errors.Is(cause, fs.ErrPermission):
		return Wrap(action+": permission denied", cause)
	default:
		return Wrap(action+": filesystem error", cause)
	}
}
