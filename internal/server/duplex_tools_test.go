package server

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/audio"
	"github.com/asari194617/audacity-tools/internal/recording"
	"github.com/asari194617/audacity-tools/internal/transport"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpTimedInput struct{ closed chan struct{} }

func (mcpTimedInput) Discover() recording.Inventory {
	return recording.Inventory{Available: true, Devices: []recording.Device{{ID: "input", InputChannels: 1, NominalSampleRate: 8000, Default: true}}}
}
func (b mcpTimedInput) OpenTimed(_ context.Context, _ recording.Device, _ int, consume func([]byte, time.Time, bool), _ func(error)) (recording.TimedSource, error) {
	consume([]byte{0, 0}, time.Now(), false)
	return b, nil
}
func (mcpTimedInput) Pause() error      { return nil }
func (mcpTimedInput) Resume() error     { return nil }
func (mcpTimedInput) CheckRoute() error { return nil }
func (b mcpTimedInput) Close() error    { close(b.closed); return nil }

type mcpOutput struct{ started, closed chan struct{} }

func (mcpOutput) Discover() transport.OutputInventory {
	return transport.OutputInventory{Available: true, Devices: []transport.OutputDevice{{ID: "output", OutputChannels: 2, Default: true}}}
}
func (b mcpOutput) Prepare(_ context.Context, _ *audio.PlaybackSource, _ transport.OutputDevice, _ []int) (transport.Stimulus, error) {
	return b, nil
}
func (b mcpOutput) StartAt(time.Time) error { close(b.started); return nil }
func (mcpOutput) Check() error              { return nil }
func (b mcpOutput) Close()                  { close(b.closed) }

func TestDuplexMCPDiscoveryAndDisconnect(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		input := mcpTimedInput{closed: make(chan struct{})}
		output := mcpOutput{started: make(chan struct{}), closed: make(chan struct{})}
		engine := audio.NewEngine()
		service := mcp.NewServer(&mcp.Implementation{Name: "duplex test", Version: "1"}, nil)
		registerDuplexTools(service, engine, input, output, Options{FileOutput: enabled}, false)
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		serverPeer, clientPeer := net.Pipe()
		defer serverPeer.Close()
		defer clientPeer.Close()
		session, err := service.Connect(ctx, &mcp.IOTransport{Reader: serverPeer, Writer: serverPeer}, nil)
		if err != nil {
			t.Fatal(err)
		}
		client, err := mcp.NewClient(&mcp.Implementation{Name: "caller", Version: "1"}, nil).
			Connect(ctx, &mcp.IOTransport{Reader: clientPeer, Writer: clientPeer}, nil)
		if err != nil {
			t.Fatal(err)
		}
		list, err := client.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]bool{"audacity_list_audio_outputs": true, "audacity_run_duplex": enabled} {
			if got := slices.ContainsFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == name }); got != want {
				t.Fatalf("%s visible %v, want %v", name, got, want)
			}
		}
		inventory, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "audacity_list_audio_outputs"})
		if err != nil || inventory.IsError || inventory.StructuredContent.(map[string]any)["available"] != true {
			t.Fatalf("inventory %+v, %v", inventory, err)
		}
		if !enabled {
			clientPeer.Close()
			_ = session.Wait()
			continue
		}

		dir := t.TempDir()
		stimulusPath, response := filepath.Join(dir, "stimulus.wav"), filepath.Join(dir, "response.wav")
		stimulus, err := engine.PrepareRecordingOutput(stimulusPath)
		if err != nil {
			t.Fatal(err)
		}
		defer stimulus.Close()
		if err := stimulus.Publish(ctx, 8000, 1, make([]byte, 16_000)); err != nil {
			t.Fatal(err)
		}
		callDone := make(chan error, 1)
		go func() {
			_, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "audacity_run_duplex", Arguments: recording.DuplexRequest{
				Steps: []recording.DuplexStep{{Stimulus: stimulusPath, CaptureSeconds: .5, Output: response}},
			}})
			callDone <- err
		}()
		select {
		case <-output.started:
		case err := <-callDone:
			t.Fatalf("duplex call returned before starting: %v", err)
		case <-ctx.Done():
			t.Fatal("duplex call did not start")
		}
		clientPeer.Close()
		for _, closed := range []chan struct{}{output.closed, input.closed} {
			select {
			case <-closed:
			case <-ctx.Done():
				t.Fatal("disconnect did not stop duplex")
			}
		}
		if _, err := os.Stat(response); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("disconnect published an incomplete response", err)
		}
		_ = session.Wait()
	}
}
