//go:build darwin || linux

package filescope

import (
	"os"
	"syscall"
)

// Opening with O_NONBLOCK lets us check the descriptor even if a concurrently
// replaced path now points to a non-regular file. Regular file reads are unchanged.
const regularReadFlags = os.O_RDONLY | syscall.O_NONBLOCK
