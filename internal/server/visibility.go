package server

import (
	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/jobs"
	"github.com/asari194617/audacity-mcp/internal/projects"
)

func applyWAVVisibility(result *audio.BatchResult, reducedDetail bool) {
	if !reducedDetail {
		return
	}
	for i := range result.Jobs {
		job := &result.Jobs[i]
		job.Input, job.Output = "", ""
		job.Requested, job.Published = jobs.Artifacts{}, jobs.Artifacts{}
	}
}

func applyProjectVisibility(result *projects.BatchResult, reducedDetail bool) {
	for i := range result.Jobs {
		job := &result.Jobs[i]
		if job.Eligibility != nil {
			eligibility := *job.Eligibility
			eligibility.SaveProject = publicEligibility(eligibility.SaveProject)
			eligibility.ExportWAV = publicEligibility(eligibility.ExportWAV)
			job.Eligibility = &eligibility
		}
		if reducedDetail {
			job.ProjectSaved = job.SavedProject != ""
			job.WAVExported = job.ExportedWAV != ""
			job.Input, job.SavedProject, job.ExportedWAV = "", "", ""
			job.Requested, job.Published = jobs.Artifacts{}, jobs.Artifacts{}
		}
	}
}

func publicEligibility(eligibility projects.OutputEligibility) projects.OutputEligibility {
	if eligibility.Supported {
		return projects.OutputEligibility{Supported: true}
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
