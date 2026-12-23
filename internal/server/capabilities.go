package server

import (
	"context"
	"slices"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/headless"
	"github.com/asari194617/audacity-tools/internal/plugins"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/asari194617/audacity-tools/internal/timeline"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type availability struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	SetupHint string `json:"setup_hint,omitempty"`
}

type wavCapabilities struct {
	RangeEdits     []string     `json:"range_edits"`
	Generate       availability `json:"generate"`
	GeneratorTypes []string     `json:"generator_types"`
	Inspect        availability `json:"inspect"`
	Process        availability `json:"process"`
	InputFormats   []string     `json:"input_formats"`
	OutputFormats  []string     `json:"output_formats"`
	Limits         audio.Limits `json:"limits"`
	Effects        []string     `json:"effects"`
}

type projectCapabilities struct {
	Create              availability         `json:"create"`
	History             availability         `json:"history"`
	MaxHistorySnapshots int                  `json:"max_history_snapshots"`
	Inspect             availability         `json:"inspect"`
	Process             availability         `json:"process"`
	InputFormats        []string             `json:"input_formats"`
	OutputFormats       []string             `json:"output_formats"`
	Worker              projects.WorkerProbe `json:"worker"`
	Limits              projects.Limits      `json:"limits"`
}

type desktopCapabilities struct {
	Inspect            availability `json:"inspect"`
	Invoke             availability `json:"invoke"`
	Accessibility      string       `json:"accessibility"`
	RunningInstances   *int         `json:"running_instances,omitempty"`
	MaxMenuPathDepth   int          `json:"max_menu_path_depth"`
	MaxMenuTitleLength int          `json:"max_menu_title_length"`
}

type thirdPartyCapabilities struct {
	plugins.Capabilities
	ApplyAudioUnit availability `json:"apply_audio_unit"`
}

type capabilityReport struct {
	ThirdPartyPlugins        thirdPartyCapabilities   `json:"third_party_plugins"`
	FilesystemScope          filescope.Description    `json:"filesystem_scope"`
	MaxHeadlessArgumentBytes int                      `json:"max_headless_argument_bytes"`
	WAV                      wavCapabilities          `json:"wav"`
	AudioCodecs              []codecs.Format          `json:"audio_codecs"`
	Projects                 projectCapabilities      `json:"projects"`
	Desktop                  desktopCapabilities      `json:"desktop"`
	Transport                availability             `json:"transport"`
	Recording                captureCapabilities      `json:"recording"`
	AudioExport              audio.ExportCapabilities `json:"audio_export"`
}

func registerCapabilities(service *mcp.Server, controller *desktop.Controller, engine *audio.Engine, projectEngine *projects.Engine, options Options, reducedDetail bool) {
	local := false
	mcp.AddTool(service, &mcp.Tool{
		Name:        "audacity_capabilities",
		Description: "Check audio formats, saved-project, headless playback and recording, and desktop readiness before choosing a workflow. Reports supported codecs, limits, filesystem scope, Accessibility, and project worker compatibility.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &local},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, capabilityReport, error) {
		const fileSetup = "Enable file output in the MCP server configuration to use this tool."
		const desktopSetup = "Enable desktop writes in the MCP server configuration to dispatch menu commands."
		worker := projectEngine.ProbeWorker(ctx)
		projectInspect := availability{Available: worker.ProtocolVersion != "", Reason: worker.Reason, SetupHint: worker.SetupHint}
		scope := engine.FilesystemScope()
		projectCreate := projectInspect
		if projectCreate.Available && !slices.Contains(worker.Features, "create_import") {
			projectCreate = availability{Reason: "worker_unsupported", SetupHint: "Update the Audacity project worker for project creation."}
		}
		if projectCreate.Available && scope.Mode == "restricted" && len(scope.OutputRoots) == 0 {
			projectCreate = availability{Reason: "output_roots_required", SetupHint: "Configure MCP output roots to create artifacts."}
		}
		wavInspect := availability{Available: true}
		if scope.Mode == "restricted" && len(scope.ReadRoots) == 0 {
			wavInspect = availability{Reason: "read_roots_required", SetupHint: "Configure MCP read roots to inspect inputs."}
			projectInspect = wavInspect
		}
		wavProcess, projectProcess := wavInspect, projectInspect
		if wavInspect.Available && scope.Mode == "restricted" && len(scope.OutputRoots) == 0 {
			noOutput := availability{Reason: "output_roots_required", SetupHint: "Configure MCP output roots to create artifacts."}
			wavProcess = noOutput
			if projectInspect.Available {
				projectProcess = noOutput
			}
		}
		wavGenerate := availability{Available: true}
		if scope.Mode == "restricted" && len(scope.OutputRoots) == 0 {
			wavGenerate = availability{Reason: "output_roots_required", SetupHint: "Configure MCP output roots to create artifacts."}
		}
		projectHistory := writeAvailability(projectProcess, options.FileOutput, fileSetup)
		if reducedDetail {
			projectHistory = availability{Reason: "reduced_detail_mode", SetupHint: "Disable reduced-detail mode to return caller-owned history snapshot paths."}
			scope.ReadRoots, scope.OutputRoots = []string{}, []string{}
		}
		audioUnitProcess := wavProcess
		if len(plugins.AudioUnitSubtypes()) == 0 {
			audioUnitProcess = availability{Reason: "audio_unit_host_unavailable", SetupHint: "Use a macOS build with cgo and an installed system Audio Unit."}
		}
		ready := controller.Readiness()
		desktopInspect := availability{Available: ready.Reason == "", Reason: ready.Reason, SetupHint: ready.SetupHint}
		return nil, capabilityReport{
			ThirdPartyPlugins:        thirdPartyCapabilities{Capabilities: plugins.Describe(), ApplyAudioUnit: writeAvailability(audioUnitProcess, options.FileOutput, fileSetup)},
			FilesystemScope:          scope,
			MaxHeadlessArgumentBytes: headless.RequestBytes,
			AudioExport:              audio.ExportFormats(),
			AudioCodecs:              codecs.Discover(ctx),
			Transport:                transportAvailability(engine, options),
			WAV: wavCapabilities{
				Generate:       writeAvailability(wavGenerate, options.FileOutput, fileSetup),
				GeneratorTypes: audio.GeneratorTypes(),
				Inspect:        wavInspect,
				Process:        writeAvailability(wavProcess, options.FileOutput, fileSetup),
				InputFormats:   []string{"RIFF/WAVE PCM 16-bit", "RIFF/WAVE PCM 24-bit", "RIFF/WAVE PCM 32-bit", "RIFF/WAVE IEEE float 32-bit"},
				OutputFormats:  []string{"RIFF/WAVE IEEE float 32-bit", "RIFF/WAVE PCM 16-bit", "RIFF/WAVE PCM 24-bit", "RIFF/WAVE PCM 32-bit"},
				Limits:         engine.Limits(),
				Effects:        effectNames(),
				RangeEdits:     timeline.Types(),
			},
			Projects: projectCapabilities{
				History: projectHistory, MaxHistorySnapshots: projects.MaxHistorySnapshots,
				Create:        writeAvailability(projectCreate, options.FileOutput, fileSetup),
				Inspect:       projectInspect,
				Process:       writeAvailability(projectProcess, options.FileOutput, fileSetup),
				InputFormats:  []string{".aup3", ".aup4"},
				OutputFormats: []string{".aup4", ".wav (PCM 16-bit default; configurable with a compatible worker)", ".txt (label text with a compatible worker)"},
				Worker:        worker,
				Limits:        projectEngine.Limits(),
			},
			Recording: recordingCapabilities(engine, options),
			Desktop: desktopCapabilities{
				Inspect:            desktopInspect,
				Invoke:             writeAvailability(desktopInspect, options.DesktopWrites, desktopSetup),
				Accessibility:      ready.Accessibility,
				RunningInstances:   ready.RunningInstances,
				MaxMenuPathDepth:   desktop.MaxMenuPathDepth,
				MaxMenuTitleLength: desktop.MaxMenuTitleLength,
			},
		}, nil
	})
}

func writeAvailability(ready availability, enabled bool, setupHint string) availability {
	if enabled {
		return ready
	}
	return availability{Reason: "writes_disabled", SetupHint: setupHint}
}

func effectNames() []string {
	catalog := audio.Effects()
	names := make([]string, len(catalog))
	for i, effect := range catalog {
		names[i] = effect.Type
	}
	return names
}
