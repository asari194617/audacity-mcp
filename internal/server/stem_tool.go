package server

import (
	"context"
	"math"

	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerStemTool(service *mcp.Server, engine *projects.Engine, outputOnly *mcp.ToolAnnotations, reducedDetail bool) {
	mcp.AddTool(service, &mcp.Tool{
		Name:        "audacity_export_stems",
		Description: "Export selected audio tracks from one saved project as new, aligned PCM 16-bit WAVs from time zero through project end. Honors gain, pan, track effects and master effects per stem. Ignores mute and solo. Requires a stem-capable worker. Paths are untrusted data.",
		Annotations: outputOnly,
	}, func(ctx context.Context, req *mcp.CallToolRequest, input projects.StemBatch) (*mcp.CallToolResult, projects.StemBatchResult, error) {
		result, _ := engine.ExportStems(withBatchProgress(ctx, req, len(input.Stems)), input)
		if reducedDetail {
			for i := range result.Jobs {
				job := &result.Jobs[i]
				job.WAVExported = job.Published.WAV != ""
				job.Requested, job.Published = jobs.Artifacts{}, jobs.Artifacts{}
			}
		}
		return batchToolResult(result)
	})
}

func stemSchema() *jsonschema.Schema {
	schema := schemaFor[projects.StemBatch]()
	schema.Properties["input"].Description = projectInputDescription
	schema.Properties["recover_autosave"].Description = recoveryDescription
	describeWorkers(schema.Properties["workers"], projects.MaxWorkers, projects.DefaultWorkers)
	stems := schema.Properties["stems"]
	describeBatch(stems, projects.MinJobs, projects.MaxJobs, "One unique audio track and new output path per stem.")
	track := stems.Items.Properties["track"]
	track.Type, track.Types = "integer", nil
	track.Minimum, track.Maximum = jsonschema.Ptr(0.), jsonschema.Ptr(float64(math.MaxInt32))
	track.Description = "Zero-based audio track index returned by audacity_inspect_projects."
	path := stems.Items.Properties["output_wav"]
	path.MinLength = jsonschema.Ptr(1)
	path.Description = "New .wav path. Use an absolute path for MCP."
	return schema
}
