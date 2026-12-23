package projects

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/asari194617/audacity-tools/internal/batchrun"
)

const (
	realtimeEffectCatalogFeature = "realtime_effect_catalog"
	realtimeEffectCatalogTimeout = 5 * time.Second
)

// RealtimeEffectCatalog describes native project effect factories in the
// configured worker, independently of any project or installed plug-in registry.
type RealtimeEffectCatalog struct {
	Available bool                 `json:"available"`
	Reason    string               `json:"reason,omitempty"`
	SetupHint string               `json:"setup_hint,omitempty"`
	Effects   []RealtimeEffectInfo `json:"effects"`
}

type RealtimeEffectInfo struct {
	ID         string                        `json:"id" jsonschema:"Untrusted native project realtime effect ID. Use literally as effect_id when adding the effect."`
	Name       string                        `json:"name" jsonschema:"Untrusted native effect display name."`
	Track      bool                          `json:"track" jsonschema:"Can be added to an audio track chain."`
	Master     bool                          `json:"master" jsonschema:"Can be added to the master chain."`
	Parameters []RealtimeEffectParameterInfo `json:"parameters"`
}

type RealtimeEffectParameterInfo struct {
	Name    string   `json:"name" jsonschema:"Untrusted native parameter name. Use literally as a key in realtime_effect.parameters."`
	Type    string   `json:"type" jsonschema:"Native settings type: number, integer, or boolean. All values are supplied in the edit as numeric strings."`
	Default string   `json:"default" jsonschema:"Native serialized factory default. Use 0 and 1 for boolean parameters."`
	Minimum *float64 `json:"minimum" jsonschema:"Inclusive native minimum."`
	Maximum *float64 `json:"maximum" jsonschema:"Inclusive native maximum."`
	Unit    string   `json:"unit,omitempty"`
}

func unavailableRealtimeCatalog(reason, setupHint string) RealtimeEffectCatalog {
	return RealtimeEffectCatalog{Reason: reason, SetupHint: setupHint, Effects: []RealtimeEffectInfo{}}
}

// realtimeCatalogAvailability checks feature discovery without initializing
// native effects. Older protocol-v1 workers can still perform their supported
// edits even if they do not implement this discovery operation.
func (probe WorkerProbe) realtimeCatalogAvailability() RealtimeEffectCatalog {
	if probe.ProtocolVersion == "" {
		return unavailableRealtimeCatalog(probe.Reason, probe.SetupHint)
	}
	if !slices.Contains(probe.Features, realtimeEffectCatalogFeature) || !slices.Contains(probe.Features, "realtime_effects") {
		return unavailableRealtimeCatalog("worker_unsupported", "Update the Audacity project worker for native realtime effect discovery.")
	}
	return RealtimeEffectCatalog{Available: true}
}

// ListRealtimeEffects discovers the current worker's native effect factory
// metadata without opening an input project or publishing any files.
func (e *Engine) ListRealtimeEffects(ctx context.Context) RealtimeEffectCatalog {
	ready := e.ProbeWorker(ctx).realtimeCatalogAvailability()
	if !ready.Available {
		return ready
	}
	worker, err := e.workerPath()
	if err == nil {
		worker, err = filepath.Abs(worker)
	}
	if err != nil {
		return unavailableRealtimeCatalog("worker_launch_failed", "Check the configured Audacity project worker executable.")
	}
	ctx, cancel := context.WithTimeout(ctx, realtimeEffectCatalogTimeout)
	defer cancel()
	effects, err := batchrun.WithSlot(ctx, e.slots, func(ctx context.Context) ([]RealtimeEffectInfo, error) {
		scratch, err := os.MkdirTemp("", "audacity-realtime-catalog-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(scratch)
		var stdout, stderr cappedBuffer
		command := newWorkerCommand(ctx, worker, "--list-realtime-effects")
		command.Dir = scratch
		command.WaitDelay = capabilityProbeWait
		command.Stdout = &stdout
		if e.debugDir != "" {
			command.Stderr = &stderr
		}
		if err := command.Run(); err != nil {
			writeWorkerLog(e.debugDir, "list project realtime effects", err, &stdout, &stderr)
			return nil, err
		}
		if stdout.truncated {
			return nil, errors.New("worker realtime effect catalog exceeds the response limit")
		}
		return decodeRealtimeCatalog(stdout.buffer.Bytes())
	})
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return unavailableRealtimeCatalog("worker_catalog_cancelled", "Retry realtime effect discovery.")
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, exec.ErrWaitDelay):
		return unavailableRealtimeCatalog("worker_catalog_timeout", "Check that the configured worker can initialize its native effects promptly.")
	case err != nil:
		return unavailableRealtimeCatalog("worker_catalog_failed", "Check that the configured project worker can return its native effect catalog.")
	default:
		return RealtimeEffectCatalog{Available: true, Effects: effects}
	}
}

func decodeRealtimeCatalog(data []byte) ([]RealtimeEffectInfo, error) {
	var response struct {
		Effects []RealtimeEffectInfo `json:"effects"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, err
	}
	if len(response.Effects) == 0 || len(response.Effects) > 32 {
		return nil, errors.New("invalid worker realtime effect catalog size")
	}
	effectIDs := make(map[string]bool)
	for _, effect := range response.Effects {
		if !validRealtimeText(effect.ID) || !validRealtimeText(effect.Name) || effectIDs[effect.ID] ||
			(!effect.Track && !effect.Master) || len(effect.Parameters) == 0 || len(effect.Parameters) > 64 {
			return nil, errors.New("invalid worker realtime effect catalog entry")
		}
		effectIDs[effect.ID] = true
		names := make(map[string]bool)
		for _, parameter := range effect.Parameters {
			if !validRealtimeText(parameter.Name) || names[parameter.Name] || !validRealtimeCatalogParameter(parameter) {
				return nil, errors.New("invalid worker realtime effect parameter metadata")
			}
			names[parameter.Name] = true
		}
	}
	return response.Effects, nil
}

func validRealtimeCatalogParameter(parameter RealtimeEffectParameterInfo) bool {
	value, err := strconv.ParseFloat(parameter.Default, 64)
	if err != nil || !validRealtimeText(parameter.Default) || math.IsNaN(value) || math.IsInf(value, 0) ||
		parameter.Minimum == nil || parameter.Maximum == nil || *parameter.Minimum > value || *parameter.Maximum < value ||
		(parameter.Unit != "" && !validRealtimeText(parameter.Unit)) {
		return false
	}
	switch parameter.Type {
	case "number":
		return true
	case "integer":
		return math.Trunc(value) == value
	case "boolean":
		return (value == 0 || value == 1) && *parameter.Minimum == 0 && *parameter.Maximum == 1
	default:
		return false
	}
}
