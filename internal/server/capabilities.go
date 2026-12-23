package server

import (
	"context"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/desktop"
	"github.com/asari194617/audacity-mcp/internal/filescope"
	"github.com/asari194617/audacity-mcp/internal/headless"
	"github.com/asari194617/audacity-mcp/internal/plugins"
	"github.com/asari194617/audacity-mcp/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type availability struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	SetupHint string `json:"setup_hint,omitempty"`
}

type wavCapabilities struct {
	Inspect       availability `json:"inspect"`
	Process       availability `json:"process"`
	InputFormats  []string     `json:"input_formats"`
	OutputFormats []string     `json:"output_formats"`
	Limits        audio.Limits `json:"limits"`
}

type projectCapabilities struct {
	Inspect       availability         `json:"inspect"`
	Process       availability         `json:"process"`
	InputFormats  []string             `json:"input_formats"`
	OutputFormats []string             `json:"output_formats"`
	Worker        projects.WorkerProbe `json:"worker"`
	Limits        projects.Limits      `json:"limits"`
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
	FilesystemScope          filescope.Description  `json:"filesystem_scope"`
	MaxHeadlessArgumentBytes int                    `json:"max_headless_argument_bytes"`
	WAV                      wavCapabilities        `json:"wav"`
	Projects                 projectCapabilities    `json:"projects"`
	Desktop                  desktopCapabilities    `json:"desktop"`
	ThirdPartyPlugins        thirdPartyCapabilities `json:"third_party_plugins"`
}

func registerCapabilities(service *mcp.Server, controller *desktop.Controller, engine *audio.Engine, projectEngine *projects.Engine, options Options, reducedDetail bool) {
	local := false
	mcp.AddTool(service, &mcp.Tool{
		Name:        "audacity_capabilities",
		Description: "Check WAV, saved-project, and desktop readiness before choosing a workflow. Reports supported formats, limits, filesystem scope, Accessibility, and project worker compatibility.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &local},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, capabilityReport, error) {
		const fileSetup = "Enable file output in the MCP server configuration to use this tool."
		const desktopSetup = "Enable desktop writes in the MCP server configuration to dispatch menu commands."
		worker := projectEngine.ProbeWorker(ctx)
		projectInspect := availability{Available: worker.ProtocolVersion != "", Reason: worker.Reason, SetupHint: worker.SetupHint}
		scope := engine.FilesystemScope()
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
		if reducedDetail {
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
			WAV: wavCapabilities{
				Inspect:       wavInspect,
				Process:       writeAvailability(wavProcess, options.FileOutput, fileSetup),
				InputFormats:  []string{"RIFF/WAVE PCM 16-bit", "RIFF/WAVE PCM 24-bit", "RIFF/WAVE PCM 32-bit", "RIFF/WAVE IEEE float 32-bit"},
				OutputFormats: []string{"RIFF/WAVE IEEE float 32-bit"},
				Limits:        engine.Limits(),
			},
			Projects: projectCapabilities{
				Inspect:       projectInspect,
				Process:       writeAvailability(projectProcess, options.FileOutput, fileSetup),
				InputFormats:  []string{".aup3", ".aup4"},
				OutputFormats: []string{".aup4", ".wav (PCM 16-bit)"},
				Worker:        worker,
				Limits:        projectEngine.Limits(),
			},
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
