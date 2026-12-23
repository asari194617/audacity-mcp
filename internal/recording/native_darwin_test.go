//go:build darwin && cgo

package recording

import "testing"

func TestNativeDeviceInventoryDecodesDefaultFlags(t *testing.T) {
	inventory := (Native{}).Discover()
	if inventory.Reason == "cannot decode CoreAudio input inventory" {
		t.Fatalf("native input inventory must decode: %s", inventory.Reason)
	}
	if len(inventory.Devices) == 0 {
		t.Skip("no CoreAudio input devices available to test")
	}
}
