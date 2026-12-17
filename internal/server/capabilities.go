package server

import (
	"context"

	"github.com/asari194617/audacity-mcp/internal/audio"
	"github.com/asari194617/audacity-mcp/internal/desktop"
	"github.com/asari194617/audacity-mcp/internal/projects"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type capabilityWrites struct {
	wav      bool
	projects bool
	desktop  bool
}

type availability struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	SetupHint string `json:"setup_hint,omitempty"`
}

type wavCapabilities struct {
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

type capabilityReport struct {
	WAV      wavCapabilities     `json:"wav"`
	Projects projectCapabilities `json:"projects"`
	Desktop  desktopCapabilities `json:"desktop"`
}

func registerCapabilities(service *mcp.Server, controller *desktop.Controller, engine *audio.Engine, projectEngine *projects.Engine, writes capabilityWrites) {
	local := false
	mcp.AddTool(service, &mcp.Tool{
		Name:        "audacity_capabilities",
		Description: "Check WAV processing, project inspection and processing, and desktop readiness before choosing a workflow. Reports supported formats, limits, Accessibility and the project worker protocol without opening files or navigating menus.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &local},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, capabilityReport, error) {
		const fileSetup = "Enable file output in the MCP server configuration to use this tool."
		const desktopSetup = "Enable desktop writes in the MCP server configuration to dispatch menu commands."
		worker := projectEngine.ProbeWorker(ctx)
		projectInspect := availability{Available: worker.ProtocolVersion != "", Reason: worker.Reason, SetupHint: worker.SetupHint}
		ready := controller.Readiness()
		desktopInspect := availability{Available: ready.Reason == "", Reason: ready.Reason, SetupHint: ready.SetupHint}
		return nil, capabilityReport{
			WAV: wavCapabilities{
				Process:       writeAvailability(availability{Available: true}, writes.wav, fileSetup),
				InputFormats:  []string{"RIFF/WAVE PCM 16-bit", "RIFF/WAVE PCM 24-bit", "RIFF/WAVE PCM 32-bit", "RIFF/WAVE IEEE float 32-bit"},
				OutputFormats: []string{"RIFF/WAVE IEEE float 32-bit"},
				Limits:        engine.Limits(),
			},
			Projects: projectCapabilities{
				Inspect:       projectInspect,
				Process:       writeAvailability(projectInspect, writes.projects, fileSetup),
				InputFormats:  []string{".aup3", ".aup4"},
				OutputFormats: []string{".aup4", ".wav (PCM 16-bit)"},
				Worker:        worker,
				Limits:        projectEngine.Limits(),
			},
			Desktop: desktopCapabilities{
				Inspect:            desktopInspect,
				Invoke:             writeAvailability(desktopInspect, writes.desktop, desktopSetup),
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
