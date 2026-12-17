package filters

import (
	"math"
	"testing"
)

func TestButterworthLifecycleAndInputValidation(t *testing.T) {
	for _, cutoff := range []float64{0, 8000, math.NaN(), math.Inf(1)} {
		if bank, err := New(1, 2, 16000, cutoff, false); err == nil {
			bank.Close()
			t.Fatal(cutoff)
		}
	}
	bank, err := New(1, 2, 16000, 1000, false)
	if err != nil {
		t.Fatal(err)
	}
	defer bank.Close()
	bank.Process(nil)
	response := []float32{1, 0, 0}
	bank.Process(response)
	if response[0] <= 0 || response[0] >= 1 || response[1] <= response[0] {
		t.Fatal(response)
	}
}
