package server

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/asari194617/audacity-tools/internal/progress"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const progressInterval = 250 * time.Millisecond

func withBatchProgress(ctx context.Context, req *mcp.CallToolRequest, jobs int) context.Context {
	token := req.Params.GetProgressToken()
	switch value := token.(type) {
	case string:
	case float64:
		// The SDK decodes metadata numbers as float64. Larger integers may
		// already have been rounded, so use strings for those tokens.
		if math.Trunc(value) != value || math.Abs(value) >= 1<<53 {
			return ctx
		}
	default:
		return ctx
	}

	var lock sync.Mutex
	var lastSent time.Time
	var aggregate float64
	var finished int
	var stopped bool
	seen := make(map[progress.Phase]bool)
	positions := make(map[int]float64)

	return progress.WithReporter(ctx, func(update progress.Update) {
		lock.Lock()
		defer lock.Unlock()
		if stopped || ctx.Err() != nil {
			return
		}

		var position float64
		var message string
		switch update.Phase {
		case progress.Queued:
			message = fmt.Sprintf("Queued %d jobs", jobs)
		case progress.Running:
			position, message = 0.1, "running"
		case progress.RenderingWAV:
			position = 0.1 + 0.7*float64(update.Percent)/100
			message = fmt.Sprintf("rendering WAV (%d%%)", update.Percent)
		case progress.ExportingWAV:
			position = 0.1 + 0.7*float64(update.Percent)/100
			message = fmt.Sprintf("exporting WAV (%d%%)", update.Percent)
		case progress.Publishing:
			position, message = 0.9, "publishing"
		case progress.Finished:
			position, message = 1, "finished"
		}

		if update.Phase != progress.Queued {
			previous := positions[update.Job]
			if position <= previous {
				return
			}
			positions[update.Job] = position
			aggregate += position - previous
			if update.Phase == progress.Finished {
				finished++
			}
		}

		if seen[update.Phase] && finished != jobs && time.Since(lastSent) < progressInterval {
			return
		}
		if finished == jobs {
			aggregate = float64(jobs)
		}
		if update.Phase != progress.Queued {
			message = fmt.Sprintf("Job %d %s. %d/%d jobs finished.", update.Job+1, message, finished, jobs)
		}
		if err := req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
			ProgressToken: token, Progress: aggregate, Total: float64(jobs), Message: message,
		}); err != nil {
			stopped = true
		}
		seen[update.Phase] = true
		lastSent = time.Now()
	})
}
