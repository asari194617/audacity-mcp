//go:build !darwin && !linux

package filescope

import "os"

const regularReadFlags = os.O_RDONLY
