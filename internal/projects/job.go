package projects

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/codecs"
	"github.com/asari194617/audacity-mcp/internal/diagnostic"
	"github.com/asari194617/audacity-mcp/internal/jobs"
	"github.com/asari194617/audacity-mcp/internal/progress"
)

func (e *Engine) runJob(ctx context.Context, worker string, job Job, responseBytes int, dryRun bool) (result JobResult, err error) {
	ctx, cancel := context.WithTimeout(ctx, e.jobTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := validateJob(job); err != nil {
		return result, jobs.WithCode(jobs.InvalidJob, err)
	}
	if dryRun {
		// Only stage a private inspection snapshot. Keep caller destinations
		// out of both output preparation and the worker request.
		job.OutputProject, job.OutputWAV, job.OutputAudio = "", "", ""
	}
	if job.OutputAudio != "" {
		if err := codecs.ValidateOutputOptions(ctx, job.OutputAudio, job.Export.CodecOptions()); err != nil {
			return result, err
		}
	}
	var source string
	if e.policy == nil && job.CreateSampleRate == nil {
		source, err = localProjectInput(job.Input)
		if err != nil {
			return result, jobs.InputError(err)
		}
	}
	scratch, err := os.MkdirTemp("", "audacity-project-")
	if err != nil {
		return result, diagnostic.FileError("create project scratch directory", err)
	}
	defer os.RemoveAll(scratch)

	project, err := prepareOutput(e.policy, scratch, job.OutputProject, "staged.aup4", "stage scoped project output", sqliteSidecars...)
	if err != nil {
		return result, publicationError(err)
	}
	defer project.close()

	var wav stagedOutput
	if job.audioDestination() != "" {
		wav, err = prepareOutput(e.policy, scratch, job.audioDestination(), "staged.wav", "stage scoped audio output")
		if err != nil {
			return result, publicationError(err)
		}
		defer wav.close()
	}
	if job.CreateSampleRate == nil && (e.policy != nil || job.historyOutput || job.historyInputSHA != "") {
		source = filepath.Join(scratch, "source"+strings.ToLower(filepath.Ext(job.Input)))
		if e.policy != nil {
			err = copyScopedProject(ctx, e.policy, job.Input, source)
		} else {
			err = copyLocalHistoryProject(ctx, job.Input, source)
		}
		if err != nil {
			return result, jobs.InputError(err)
		}
		if job.historyInputSHA != "" {
			digest, err := historyFileDigest(ctx, source)
			if err != nil {
				return result, err
			}
			if digest != job.historyInputSHA {
				return result, historyChangedError()
			}
		}
	}
	request := makeWorkerRequest(job, source, project.path, wav.path)
	for index, spec := range job.Imports {
		staged, err := stageImport(ctx, e.policy, scratch, index, spec)
		if err != nil {
			return JobResult{ImportIndex: &index}, err
		}
		request.Imports = append(request.Imports, staged)
	}
	if dryRun {
		request.PreflightEdits, request.Edits = request.Edits, nil
	}
	request.ReportExport = job.audioDestination() != "" && progress.Enabled(ctx)
	result, err = e.executeWorker(ctx, worker, scratch, responseBytes, request)
	if err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if dryRun {
		return result, nil
	}
	if job.Export != nil {
		if err := validateProjectExportSource(job.Export, job.audioDestination(), &result); err != nil {
			return result, err
		}
		result.Export = nil
		info, err := convertProjectWAV(ctx, wav.path, job.Export, job.audioDestination())
		if err != nil {
			return result, err
		}
		info = info.ForDestination(job.audioDestination())
		result.Export = &info
	}
	if job.OutputAudio != "" {
		wav.path, err = encodeProjectAudio(ctx, wav.path, job.OutputAudio, job.Export.CodecOptions())
		if err != nil {
			return result, err
		}
	}
	if job.OutputProject != "" || job.audioDestination() != "" {
		progress.Report(ctx, progress.Publishing, 0)
	}
	if job.OutputProject != "" {
		if err := closedProject(project.path); err != nil {
			return result, publicationError(err)
		}
		if job.historyOutput {
			result.historyOutputSHA, err = historyFileDigest(ctx, project.path)
			if err != nil {
				return result, publicationError(err)
			}
		}
		if err := publishWorkerOutput(ctx, project.path, job.OutputProject, project.scope, sqliteSidecars...); err != nil {
			return result, publicationError(err)
		}
		// Report the visible project even if WAV publication fails.
		result.SavedProject = job.OutputProject
	}
	if job.audioDestination() != "" {
		if err := publishWorkerOutput(ctx, wav.path, job.audioDestination(), wav.scope); err != nil {
			return result, publicationError(err)
		}
		result.ExportedWAV, result.ExportedAudio = job.OutputWAV, job.OutputAudio
	}
	return result, nil
}

func validateJob(job Job) error {
	if job.CreateSampleRate != nil {
		if job.Input != "" || job.RecoverAutosave {
			return errors.New("create_sample_rate cannot be combined with input or recover_autosave")
		}
		if *job.CreateSampleRate < MinProjectRate || *job.CreateSampleRate > MaxProjectRate {
			return fmt.Errorf("create_sample_rate must be between %d and %d Hz", MinProjectRate, MaxProjectRate)
		}
		if job.OutputProject == "" && job.audioDestination() == "" {
			return errors.New("create_sample_rate requires an output path")
		}
	} else {
		extension := strings.ToLower(filepath.Ext(job.Input))
		if extension != ".aup3" && extension != ".aup4" {
			return errors.New("input must be an .aup3 or .aup4 project")
		}
	}
	if err := validateImports(job); err != nil {
		return err
	}
	if job.OutputProject != "" && !strings.EqualFold(filepath.Ext(job.OutputProject), ".aup4") {
		return errors.New("Audacity 4 saves edited projects with the .aup4 extension")
	}
	if job.OutputWAV != "" && !strings.EqualFold(filepath.Ext(job.OutputWAV), ".wav") {
		return errors.New("audio output must have a .wav extension")
	}
	if job.OutputAudio != "" && (job.OutputWAV != "" || !codecs.IsCompressedOutput(job.OutputAudio)) {
		return errors.New("output_audio requires a supported compressed extension and excludes output_wav")
	}
	if job.Export != nil && job.audioDestination() == "" {
		return errors.New("export settings require output_wav or output_audio")
	}
	if err := audio.ValidateExport(job.Export, audio.EncodingPCM16, job.OutputAudio != ""); err != nil {
		return err
	}
	if len(job.Edits) > MaxEdits || (len(job.Edits) != 0 && job.OutputProject == "" && job.audioDestination() == "") {
		return fmt.Errorf("up to %d edits are supported, and edits require an output path", MaxEdits)
	}
	for _, edit := range job.Edits {
		if err := validateTrackEdit(edit); err != nil {
			return err
		}
		if edit.Name != nil && (strings.TrimSpace(*edit.Name) == "" || len(*edit.Name) > MaxTrackNameBytes || strings.ContainsRune(*edit.Name, '\x00')) {
			return fmt.Errorf("a track name must be nonblank and at most %d bytes", MaxTrackNameBytes)
		}
		if !between(edit.GainDB, MinGainDB, MaxGainDB) || !between(edit.Pan, MinPan, MaxPan) || !between(edit.SplitAtSeconds, 0, math.MaxFloat64) {
			return errors.New("project edit has invalid gain, pan or split values")
		}
	}
	return nil
}

func between(value *float64, lo, hi float64) bool {
	return value == nil || (*value >= lo && *value <= hi)
}

func localProjectInput(path string) (string, error) {
	source, err := filepath.Abs(path)
	if err != nil {
		return "", diagnostic.FileError("resolve project input path", err)
	}
	info, err := os.Stat(source)
	if err != nil {
		return "", diagnostic.FileError("inspect project input", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("input project must be a regular file")
	}
	return source, nil
}
