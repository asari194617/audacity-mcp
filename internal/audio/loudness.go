package audio

import (
	"math"
	"slices"
)

// K weighting uses two cascaded biquads with independent state per channel.
type biquad struct {
	b0, b1, b2, a1, a2 float64
	z1, z2             float64
}

func (f *biquad) apply(x float64) float64 {
	y := f.b0*x + f.z1
	f.z1 = f.b1*x - f.a1*y + f.z2
	f.z2 = f.b2*x - f.a2*y
	return y
}

type weightedChannel struct {
	shelf, highPass biquad
	weight          float64
}

func (c *weightedChannel) power(x float64) float64 {
	y := c.highPass.apply(c.shelf.apply(x))
	return c.weight * y * y
}

// Frequencies, Q and gains derived from the 48 kHz coefficients in ITU-R
// BS.1770-5 Annex 1, Tables 1 and 2. Prewarp for the actual sample rate.
func kWeighting(rate int) weightedChannel {
	const highGain, midGain = 1.5848647011308554, 1.2587209302325613
	k := math.Tan(math.Pi * 1681.9744509555323 / float64(rate))
	d := k / 0.7071752369554193
	a := 1 + d + k*k
	shelf := biquad{
		b0: (highGain + midGain*d + k*k) / a,
		b1: 2 * (k*k - highGain) / a,
		b2: (highGain - midGain*d + k*k) / a,
		a1: 2 * (k*k - 1) / a,
		a2: (1 - d + k*k) / a,
	}
	k = math.Tan(math.Pi * 38.13547087611304 / float64(rate))
	d = k / 0.5003270373250421
	a = 1 + d + k*k
	highPass := biquad{
		b0: 1, b1: -2, b2: 1,
		a1: 2 * (k*k - 1) / a,
		a2: (1 - d + k*k) / a,
	}
	return weightedChannel{shelf: shelf, highPass: highPass, weight: 1}
}

// A 32-bit RIFF size, at least two bytes per frame and a minimum rate of
// 8 kHz bound the number of 100 ms steps to fewer than 2,684,355. Store
// one power per qualifying block in 8 KiB chunks without copying old data.
const powersPerChunk = 1024

type loudnessMeter struct {
	channels               []weightedChannel
	rate, nextFrame, steps int64
	quarters               [4]float64
	absolute               powerSum
	powers                 [][]float64
}

func newLoudnessMeter(w wave) *loudnessMeter {
	layout := w.speakerLayout()
	if w.rate < 8000 || (layout == nil && w.channels > 2) {
		return nil
	}
	m := &loudnessMeter{
		channels: make([]weightedChannel, w.channels),
		rate:     int64(w.rate), nextFrame: int64(w.rate+5) / 10,
	}
	filter := kWeighting(w.rate)
	for i := range m.channels {
		m.channels[i] = filter
	}
	for i, speaker := range layout {
		switch speaker {
		case "low_frequency":
			m.channels[i].weight = 0
		case "side_left", "side_right":
			m.channels[i].weight = 1.41
		case "back_left", "back_right":
			// A lone rear pair commonly represents the surrounds in 5.1.
			if !slices.Contains(layout, "side_left") && !slices.Contains(layout, "side_right") {
				m.channels[i].weight = 1.41
			}
		}
	}
	return m
}

type powerSum struct {
	total float64
	count int64
}

func (s *powerSum) add(value float64) {
	s.total += value
	s.count++
}

// Keep four 100 ms energy sums. Rounding absolute frame positions avoids
// accumulating drift at sample rates that are not divisible by ten.
func (m *loudnessMeter) addFrame(frame int64, power float64) {
	m.quarters[m.steps%4] += power
	if frame != m.nextFrame {
		return
	}
	m.steps++
	m.nextFrame = ((m.steps+1)*m.rate + 5) / 10
	if m.steps < 4 {
		return
	}
	var sum float64
	for _, q := range m.quarters {
		sum += q
	}
	m.quarters[m.steps%4] = 0
	start := ((m.steps-4)*m.rate + 5) / 10
	mean := sum / float64(frame-start)
	lufs := -0.691 + 10*math.Log10(mean)
	if lufs <= -70 {
		return
	}
	if m.absolute.count%powersPerChunk == 0 {
		m.powers = append(m.powers, make([]float64, 0, powersPerChunk))
	}
	last := len(m.powers) - 1
	m.powers[last] = append(m.powers[last], mean)
	m.absolute.add(mean)
}

func (m *loudnessMeter) integrated() *float64 {
	if m.absolute.count == 0 {
		return nil
	}
	// Ten LU below the absolute-gated result is one tenth the mean power.
	gate := m.absolute.total / float64(m.absolute.count) / 10
	var gated powerSum
	for _, chunk := range m.powers {
		for _, power := range chunk {
			if power > gate {
				gated.add(power)
			}
		}
	}
	lufs := -0.691 + 10*math.Log10(gated.total/float64(gated.count))
	return &lufs
}
