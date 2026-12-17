// Package progress carries optional, request-scoped batch progress to callers.
package progress

import "context"

type Phase uint8

const (
	Queued Phase = iota
	Running
	RenderingWAV
	ExportingWAV
	Publishing
	Finished
)

type Update struct {
	Job     int
	Phase   Phase
	Percent int
}

type reporterKey struct{}

type reporter struct {
	notify func(Update)
	job    int
}

// WithReporter attaches a synchronous callback. Workers may call it concurrently.
func WithReporter(ctx context.Context, notify func(Update)) context.Context {
	return context.WithValue(ctx, reporterKey{}, reporter{notify: notify})
}

func ForJob(ctx context.Context, index int) context.Context {
	report, ok := ctx.Value(reporterKey{}).(reporter)
	if !ok {
		return ctx
	}
	report.job = index
	return context.WithValue(ctx, reporterKey{}, report)
}

func Enabled(ctx context.Context) bool {
	return ctx.Value(reporterKey{}) != nil
}

func Report(ctx context.Context, phase Phase, percent int) {
	if report, ok := ctx.Value(reporterKey{}).(reporter); ok && ctx.Err() == nil {
		report.notify(Update{Job: report.job, Phase: phase, Percent: percent})
	}
}
