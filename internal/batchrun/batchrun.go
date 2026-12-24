// Package batchrun provides scheduling and publication primitives for headless batches.
package batchrun

import (
	"context"
	"os"
	"sync"

	"github.com/asari194617/audacity-tools/internal/progress"
)

// Run executes up to workers jobs per batch, with slots limiting concurrent
// work across all batches of an engine. It assembles results in input order.
// finish receives every job, including jobs canceled before they acquire a slot.
func Run[J, R any](ctx context.Context, slots chan struct{}, workers int, jobs []J,
	run func(context.Context, J) (R, error), finish func(int, J, R, error) R,
) []R {
	results := make([]R, len(jobs))
	queue := make(chan int, len(jobs))
	for index := range jobs {
		queue <- index
	}
	close(queue)

	progress.Report(ctx, progress.Queued, 0)
	var pending sync.WaitGroup
	for range min(workers, cap(slots), len(jobs)) {
		pending.Go(func() {
			for index := range queue {
				job := jobs[index]
				jobCtx := progress.ForJob(ctx, index)
				value, err := WithSlot(jobCtx, slots, func(ctx context.Context) (R, error) {
					progress.Report(ctx, progress.Running, 0)
					return run(ctx, job)
				})
				results[index] = finish(index, job, value, err)
				progress.Report(jobCtx, progress.Finished, 0)
			}
		})
	}
	pending.Wait()
	return results
}

// WithSlot holds an engine slot until run returns, including any job cleanup.
func WithSlot[R any](ctx context.Context, slots chan struct{}, run func(context.Context) (R, error)) (result R, err error) {
	select {
	case <-ctx.Done():
		return result, ctx.Err()
	case slots <- struct{}{}:
		defer func() { <-slots }()
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	return run(ctx)
}

// PublishNewFile makes a finished staged file visible at destination. The
// caller owns staging and cleanup and must stage on the destination filesystem.
func PublishNewFile(ctx context.Context, staged, destination string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// A successful hard link is the publication point. An existing destination
	// stays intact, and cancellation after publication leaves the output visible.
	return os.Link(staged, destination)
}
