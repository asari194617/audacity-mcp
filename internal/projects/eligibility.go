package projects

// Public replaces worker-provided diagnostics and unknown reasons with fixed text.
func (eligibility OutputEligibility) Public() OutputEligibility {
	if eligibility.Supported {
		return OutputEligibility{Supported: true}
	}
	switch eligibility.Reason {
	case "no_audio":
		eligibility.Message = "The project has no audio to export."
	case "unavailable_master_realtime_effect":
		eligibility.Message = "A master realtime effect is unavailable in the headless worker."
	case "unavailable_track_realtime_effect":
		eligibility.Message = "A track realtime effect is unavailable in the headless worker."
	default:
		eligibility.Reason = "unsupported_project_output"
		eligibility.Message = "The headless worker cannot create this project output."
	}
	return eligibility
}
