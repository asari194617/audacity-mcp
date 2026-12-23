package desktop

import (
	"errors"

	"github.com/asari194617/audacity-tools/internal/diagnostic"
)

// Backend diagnostics can contain process or system detail. Preserve their
// causes internally while giving clients a short, server-authored message.
func backendError(message string, cause error) error {
	if errors.Is(cause, errUnsupported) {
		return errUnsupported
	}
	return diagnostic.Wrap(message, cause)
}
