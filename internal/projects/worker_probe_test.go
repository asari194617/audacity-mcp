package projects

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkerProbeBoundsProcessAndPipeWaits(t *testing.T) {
	for name, command := range map[string]string{
		"worker hangs":         "exec sleep 3",
		"worker leaves a pipe": "sleep 3 & echo 1",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			worker := filepath.Join(t.TempDir(), "hanging-worker")
			if err := os.WriteFile(worker, []byte("#!/bin/sh\n"+command+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			report := NewEngine(worker).ProbeWorker(t.Context())
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("probe exceeded its deadline: %v", elapsed)
			}
			if report.Reason != "worker_probe_timeout" || report.ProtocolVersion != "" || report.SetupHint == "" {
				t.Fatal(report)
			}
		})
	}
}

func TestWorkerProbeWithNoConfiguredPath(t *testing.T) {
	if report := NewEngine("").ProbeWorker(t.Context()); report.Reason != "worker_missing" || report.SetupHint == "" {
		t.Fatal(report)
	}
}

func TestWorkerProbeRejectsTruncatedOutput(t *testing.T) {
	worker := filepath.Join(t.TempDir(), "long-output-worker")
	script := "#!/bin/sh\necho 1; printf '%9000s' ''; echo extra\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if report := NewEngine(worker).ProbeWorker(t.Context()); report.Reason != "worker_protocol_mismatch" || report.ProtocolVersion != "" {
		t.Fatal(report)
	}
}

func TestWorkerFeatureProbeHasIndependentDeadline(t *testing.T) {
	worker := filepath.Join(t.TempDir(), "worker")
	script := "#!/bin/sh\ncase \"$1\" in --protocol-version) sleep 0.6; echo 1;; --features) sleep 0.6; echo 'track_edits envelope_edits';; esac\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	report := NewEngine(worker).ProbeWorker(t.Context())
	if report.ProtocolVersion != "1" || len(report.Features) != 2 || report.Features[0] != "track_edits" || report.Features[1] != "envelope_edits" {
		t.Fatalf("feature discovery lost its time budget after protocol verification: %+v", report)
	}
}

func TestWorkerFeatureProbeBoundsHangingWorker(t *testing.T) {
	worker := filepath.Join(t.TempDir(), "worker")
	script := "#!/bin/sh\ncase \"$1\" in --protocol-version) echo 1;; --features) exec sleep 5;; esac\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	report := NewEngine(worker).ProbeWorker(t.Context())
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("feature probe exceeded its deadline: %v", elapsed)
	}
	if report.ProtocolVersion != "1" || len(report.Features) != 0 {
		t.Fatalf("expected compatible version without discovered features: %+v", report)
	}
}
