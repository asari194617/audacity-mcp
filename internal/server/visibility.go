package server

import (
	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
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
			job.AudioExported = job.ExportedAudio != ""
			job.LabelsExported = job.ExportedLabels != ""
			job.ExportedLabels = ""
			job.Input, job.SavedProject, job.ExportedWAV, job.ExportedAudio = "", "", "", ""
			job.Requested, job.Published = jobs.Artifacts{}, jobs.Artifacts{}
		}
	}
}
