package command

import (
	"context"
	"io"
	"os"

	"github.com/asari194617/audacity-tools/internal/measurements"
)

const measurementLedgerUsage = "measurement-ledger requires init DIR PLAN.json, add DIR [ATTEMPT.json|-], review DIR [REVIEW.json|-], pending DIR, history DIR MEASUREMENT_ID, or export DIR SUMMARY.csv"

func runMeasurementLedger(ctx context.Context, args []string, in io.Reader, out, diagnostics io.Writer) int {
	if len(args) < 2 || len(args) > 3 {
		return inputError(diagnostics, measurementLedgerUsage)
	}
	ledger := measurements.Ledger{}
	directory := args[1]
	var result any
	var err error
	switch args[0] {
	case "init":
		if len(args) != 3 {
			return inputError(diagnostics, measurementLedgerUsage)
		}
		result, err = ledger.Init(ctx, directory, args[2])
	case "add", "review":
		if len(args) == 3 && args[2] != "-" {
			file, err := os.Open(args[2])
			if err != nil {
				return executionError(diagnostics, err)
			}
			defer file.Close()
			in = file
		}
		if args[0] == "add" {
			return runLedgerInput(ctx, in, out, diagnostics, func(input measurements.AttemptInput) (measurements.Attempt, error) {
				return ledger.Add(ctx, directory, input)
			})
		}
		return runLedgerInput(ctx, in, out, diagnostics, func(input measurements.ReviewInput) (measurements.Attempt, error) {
			return ledger.Review(ctx, directory, input)
		})
	case "pending":
		if len(args) != 2 {
			return inputError(diagnostics, measurementLedgerUsage)
		}
		result, err = ledger.Pending(ctx, directory, measurements.Page{})
	case "history":
		if len(args) != 3 {
			return inputError(diagnostics, measurementLedgerUsage)
		}
		result, err = ledger.History(ctx, directory, args[2], measurements.Page{})
	case "export":
		if len(args) != 3 {
			return inputError(diagnostics, measurementLedgerUsage)
		}
		result, err = ledger.Export(ctx, directory, args[2])
	default:
		return inputError(diagnostics, measurementLedgerUsage)
	}
	if err != nil {
		return executionError(diagnostics, err)
	}
	return writeJSON(out, diagnostics, result, 0)
}

func runLedgerInput[T measurements.AttemptInput | measurements.ReviewInput](ctx context.Context, in io.Reader, out, diagnostics io.Writer, apply func(T) (measurements.Attempt, error)) int {
	// Stdin may block after cancellation. Only this read can outlive the call.
	type parsed struct {
		input T
		err   error
	}
	ready := make(chan parsed, 1)
	go func() {
		input, err := measurements.ReadInput[T](ctx, in)
		ready <- parsed{input, err}
	}()
	select {
	case <-ctx.Done():
		return executionError(diagnostics, ctx.Err())
	case outcome := <-ready:
		if outcome.err != nil {
			return inputError(diagnostics, outcome.err.Error())
		}
		result, err := apply(outcome.input)
		if err != nil {
			return executionError(diagnostics, err)
		}
		return writeJSON(out, diagnostics, result, 0)
	}
}
