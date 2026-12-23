package server

import (
	"encoding/json"

	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func batchToolResult[T interface{ ResultStatus() jobs.Status }](value T) (*mcp.CallToolResult, T, error) {
	switch value.ResultStatus() {
	case jobs.Succeeded, jobs.Partial:
		return nil, value, nil
	default:
		// The SDK only generates structured content automatically for successful tool results.
		data, err := json.Marshal(value)
		if err != nil {
			return nil, value, err
		}
		return &mcp.CallToolResult{
			IsError:           true,
			StructuredContent: json.RawMessage(data),
			Content:           []mcp.Content{&mcp.TextContent{Text: string(data)}},
		}, value, nil
	}
}
