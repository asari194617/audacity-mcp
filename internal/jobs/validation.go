package jobs

import (
	"errors"
	"os"
)

// Check describes one part of a dry run. A skipped check never implies success.
type Check struct {
	Name      string `json:"name"`
	Status    string `json:"status" jsonschema:"One of passed, failed or skipped."`
	Reason    string `json:"reason,omitempty" jsonschema:"Why this check was skipped."`
	ErrorCode Code   `json:"error_code,omitempty"`
	Error     string `json:"error,omitempty"`
}

// Validation keeps independent findings even after the first failure. The first
// error determines the usual job outcome unless the job was canceled.
type Validation struct {
	Checks []Check
	Err    error
}

func (v *Validation) Record(name string, err error) {
	check := Check{Name: name, Status: "passed"}
	if err != nil {
		out := NewOutcome(err)
		check.Status, check.ErrorCode, check.Error = "failed", out.ErrorCode, out.Error
		if v.Err == nil || out.Status == Canceled {
			v.Err = err
		}
	}
	v.Checks = append(v.Checks, check)
}

func (v *Validation) Skip(name, reason string) {
	v.Checks = append(v.Checks, Check{Name: name, Status: "skipped", Reason: reason})
}

// ValidateDependencies retains the execution error code for a batch-wide conflict.
func ValidateDependencies(conflict error) Validation {
	var v Validation
	if conflict != nil {
		conflict = WithCode(InvalidBatch, conflict)
	}
	v.Record("dependencies", conflict)
	return v
}

// FinishValidation also covers jobs that never acquired a slot.
func FinishValidation(checks []Check, err, conflict error) ([]Check, error) {
	v := Validation{Checks: checks, Err: err}
	if len(checks) == 0 {
		v.Skip("job", "canceled")
	}
	if conflict != nil {
		conflict = WithCode("path_conflict", conflict)
	}
	v.Record("dependencies", conflict)
	return v.Checks, v.Err
}

func (v *Validation) Destination(name string, err error) {
	if err != nil {
		code := PublicationFailed
		if errors.Is(err, os.ErrExist) {
			code = OutputExists
		}
		err = WithCode(code, err)
	}
	v.Record(name, err)
}
