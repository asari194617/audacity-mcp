package desktop

import "errors"

var errUnsupported = errors.New("desktop automation requires a macOS build with cgo enabled")

type Readiness struct {
	Accessibility    string
	RunningInstances *int
	Reason           string
	SetupHint        string
}

// Readiness checks desktop prerequisites without opening an Accessibility
// session, reading window titles, or requesting permission.
func (c *Controller) Readiness() Readiness {
	result := Readiness{Accessibility: "unknown"}
	if !c.mu.TryLock() {
		result.Reason = "desktop_busy"
		result.SetupHint = "Retry after the current desktop request completes."
		return result
	}
	defer c.mu.Unlock()
	trusted, err := c.backend.Trusted(false)
	switch {
	case errors.Is(err, errUnsupported):
		result.Accessibility = "unsupported"
		result.Reason = "desktop_unsupported"
		result.SetupHint = "Run a macOS build with cgo enabled for desktop automation."
		return result
	case err != nil:
		result.Reason = "accessibility_unknown"
		result.SetupHint = "Check the MCP host's Accessibility settings in your macOS session."
		return result
	case trusted:
		result.Accessibility = "granted"
	default:
		result.Accessibility = "denied"
	}
	_, apps, err := c.backend.Metadata()
	if err != nil {
		result.Reason = "desktop_discovery_failed"
		result.SetupHint = "Check that the MCP server is running in your macOS desktop session."
		return result
	}
	running := len(apps)
	result.RunningInstances = &running
	switch {
	case running == 0:
		result.Reason = "audacity_not_running"
		result.SetupHint = "Install Audacity 4 if needed, then open it in your macOS session."
	case running > 1:
		result.Reason = "multiple_audacity_instances"
		result.SetupHint = "Close extra Audacity 4 instances before using desktop tools."
	case !trusted:
		result.Reason = "accessibility_denied"
		result.SetupHint = "Grant the MCP host access in System Settings under Privacy & Security > Accessibility."
	}
	return result
}
