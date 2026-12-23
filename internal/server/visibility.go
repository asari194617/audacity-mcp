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
			eligibility.SaveProject = eligibility.SaveProject.Public()
			eligibility.ExportWAV = eligibility.ExportWAV.Public()
			job.Eligibility = &eligibility
		}
		if reducedDetail {
			job.ProjectSaved = job.SavedProject != ""
			job.WAVExported = job.ExportedWAV != ""
			job.LabelsExported = job.ExportedLabels != ""
			job.ExportedLabels = ""
			job.Input, job.SavedProject, job.ExportedWAV = "", "", ""
			job.Requested, job.Published = jobs.Artifacts{}, jobs.Artifacts{}
		}
	}
}
