package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/desktop"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type cancelMenuBackend struct {
	visibilityBackend
	onEnabled func()
	presses   int
}

func (b *cancelMenuBackend) Open(int) (desktop.Session, error) { return b, nil }

func (b *cancelMenuBackend) Enabled(item desktop.Element) (*bool, error) {
	if b.onEnabled != nil {
		b.onEnabled()
	}
	return b.visibilityBackend.Enabled(item)
}

func (b *cancelMenuBackend) Press(item desktop.Element) (desktop.Outcome, error) {
	b.presses++
	return b.visibilityBackend.Press(item)
}

func TestInvokeMenuCanceledDuringResolution(t *testing.T) {
	backend := &cancelMenuBackend{}
	controller := desktop.New(backend)
	t.Cleanup(controller.Close)
	status, err := controller.Status(false)
	if err != nil || status.Desktop == nil || status.Desktop.ID == "" {
		t.Fatalf("missing observation: %+v, %v", status, err)
	}
	service := mcp.NewServer(&mcp.Implementation{Name: "desktop-test", Version: "1"}, nil)
	registerDesktopTools(service, controller, true, false)
	timeout, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	callCtx, cancel := context.WithCancel(timeout)
	defer cancel()
	handled := make(chan error, 1)
	service.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != "tools/call" || callCtx.Err() != nil {
				return next(ctx, method, req)
			}
			// Cancel the client in Enabled, then hold resolution until the
			// cancellation notification reaches the server's request context.
			backend.onEnabled = func() {
				cancel()
				select {
				case <-ctx.Done():
				case <-timeout.Done():
					t.Error("server did not receive cancellation")
				}
			}
			result, err := next(ctx, method, req)
			backend.onEnabled = nil
			handled <- ctx.Err()
			return result, err
		}
	})
	conn := connect(t, service)
	input := InvokeInput{Path: []string{"Edit", literalTitle}, ObservationID: &status.Desktop.ID}
	params := &mcp.CallToolParams{Name: "audacity_invoke_menu", Arguments: input}
	if result, err := conn.CallTool(callCtx, params); result != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("client call = %+v, %v", result, err)
	}
	select {
	case err := <-handled:
		if !errors.Is(err, context.Canceled) || backend.presses != 0 {
			t.Fatalf("handler context = %v, presses = %d", err, backend.presses)
		}
	case <-timeout.Done():
		t.Fatal("canceled menu call did not finish")
	}
	result, err := conn.CallTool(timeout, params)
	if err != nil || result == nil || result.IsError || backend.presses != 1 {
		t.Fatalf("subsequent call = %+v, %v, presses = %d", result, err, backend.presses)
	}
}
