//go:build darwin && cgo

package desktop

import (
	"os"
	"testing"
)

func TestNativeAppKitAndAccessibilityBindings(t *testing.T) {
	native := Native{}
	if _, _, err := native.Metadata(); err != nil {
		t.Fatal(err)
	}
	if _, err := native.Trusted(false); err != nil {
		t.Fatal(err)
	}
	session, err := native.Open(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if session.Root() == 0 {
		t.Fatal("empty native Accessibility root")
	}
}

func TestNativeRetainedElementEquality(t *testing.T) {
	native := Native{}
	first, err := native.Open(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	root := first.Root()
	release := first.Retain(root)
	defer release()
	first.Close()

	second, err := native.Open(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if !second.Equal(root, second.Root()) || second.Equal(0, root) {
		t.Fatal("AX elements did not compare by identity")
	}
}
