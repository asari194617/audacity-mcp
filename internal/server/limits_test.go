package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/headless"
	"github.com/asari194617/audacity-tools/internal/projects"
	"github.com/asari194617/audacity-tools/internal/recording"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestHeadlessMCPArgumentsLimit(t *testing.T) {
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	service := New(audio.NewEngine(), projects.NewEngine("/nonexistent/native-worker"), true)
	session, err := service.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	conn, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	largePath := strings.Repeat("a", headless.RequestBytes)
	for name, args := range map[string]any{
		"audacity_analyze_audio":     WAVProbeInput{Path: largePath},
		"audacity_measure_frequency": audio.FrequencyRequest{Path: largePath, FrequenciesHz: []float64{1004}, FrameCount: 4096},
		"audacity_probe_wav":         WAVProbeInput{Path: largePath},
		"audacity_detect_silence":    audio.SilenceRequest{Path: largePath},
		"audacity_process_batch":     audio.Batch{Jobs: []audio.Job{{Input: largePath, Output: "unwritten.wav"}}},
		"audacity_process_projects":  projects.Batch{Jobs: []projects.Job{{Input: largePath}}},
		"audacity_inspect_projects":  ProjectInspection{Inputs: []string{largePath}},
		"audacity_run_duplex":        recording.DuplexRequest{Steps: []recording.DuplexStep{{Stimulus: largePath, CaptureSeconds: 1}}},
	} {
		result, err := conn.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || !result.IsError || len(result.Content) != 1 {
			t.Fatalf("%s returned %v, %v", name, result, err)
		}
		content, ok := result.Content[0].(*mcp.TextContent)
		if !ok || !strings.Contains(content.Text, "headless tool arguments exceed 1 MiB") {
			t.Fatalf("%s returned %v", name, result.Content)
		}
	}
	if _, err := conn.ListTools(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestStdioShutdownCancelsActiveRequest(t *testing.T) {
	lifetime, shutdown := context.WithCancel(t.Context())
	defer shutdown()
	started := make(chan struct{})
	errCh := make(chan error, 1)
	handler := cancelOnShutdown(lifetime)(func(ctx context.Context, _ string, _ mcp.Request) (mcp.Result, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	go func() {
		_, err := handler(t.Context(), "tools/call", nil)
		errCh <- err
	}()
	<-started
	shutdown()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("request still active after server shutdown")
	}
}
