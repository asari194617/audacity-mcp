package projects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/batchrun"
	"github.com/asari194617/audacity-tools/internal/diagnostic"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

// LoadPlayback renders the project's saved mix to private staging and loads the
// result into memory. No user destination is created, and the original project
// is handled with the same scoped snapshot rules as normal project jobs.
func (e *Engine) LoadPlayback(ctx context.Context, input string) (*audio.PlaybackSource, error) {
	job := Job{Input: input}
	if err := validateJob(job); err != nil {
		return nil, jobs.WithCode(jobs.InvalidJob, err)
	}
	worker, err := e.readyWorker(ctx)
	if err != nil {
		return nil, err
	}
	return batchrun.WithSlot(ctx, e.slots, func(ctx context.Context) (*audio.PlaybackSource, error) {
		ctx, cancel := context.WithTimeout(ctx, e.jobTimeout)
		defer cancel()
		scratch, err := os.MkdirTemp("", "audacity-project-playback-")
		if err != nil {
			return nil, diagnostic.FileError("create project playback staging", err)
		}
		defer os.RemoveAll(scratch)
		var source string
		if e.policy == nil {
			source, err = localProjectInput(input)
		} else {
			source = filepath.Join(scratch, "source"+strings.ToLower(filepath.Ext(input)))
			err = copyScopedProject(ctx, e.policy, input, source)
		}
		if err != nil {
			return nil, jobs.InputError(err)
		}
		wav := filepath.Join(scratch, "mix.wav")
		request := makeWorkerRequest(job, source, filepath.Join(scratch, "staged.aup4"), wav)
		if _, err := e.executeWorker(ctx, worker, scratch, maxWorkerResponseBytes, request); err != nil {
			return nil, err
		}
		info, err := os.Lstat(wav)
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("Audacity did not finish rendering the playback mix")
		}
		// Only the internally generated staging path is opened unrestricted.
		return audio.NewEngineWithJobTimeout(e.jobTimeout).LoadPlaybackWAV(ctx, wav)
	})
}
