// Package filters binds to the Audacity Classic Filters biquad implementation.
package filters

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/compat
#include "bank.h"
*/
import "C"

import (
	"errors"
	"math"
	"unsafe"
)

type Bank struct {
	bank     *C.AudacityFilterBank
	channels int
}

func New(channels, order, rate int, cutoff float64, highpass bool) (*Bank, error) {
	if channels < 1 || channels > 8 || order < 1 || order > 10 || rate < 1 || cutoff <= 0 || cutoff >= float64(rate)/2 || math.IsNaN(cutoff) {
		return nil, errors.New("filter requires 1–8 channels, order 1–10, and a cutoff strictly between zero and Nyquist")
	}
	mode := C.int(0)
	if highpass {
		mode = 1
	}
	bank := C.audacity_filter_new(C.int(channels), C.int(order), C.double(rate), C.double(cutoff), mode)
	if bank == nil {
		return nil, errors.New("could not initialize Audacity's Butterworth filter")
	}
	return &Bank{bank: bank, channels: channels}, nil
}

func (b *Bank) Process(samples []float32) {
	if len(samples) == 0 {
		return
	}
	C.audacity_filter_process(b.bank, (*C.float)(unsafe.Pointer(&samples[0])), C.size_t(len(samples)/b.channels))
}

func (b *Bank) Close() {
	C.audacity_filter_free(b.bank)
	b.bank = nil
}
