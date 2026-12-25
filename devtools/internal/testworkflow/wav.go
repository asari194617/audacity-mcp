package testworkflow

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
)

// WritePCM16 writes a mono PCM16 test fixture.
func WritePCM16(path string, rate int, samples []int16) error {
	data := make([]byte, 44+2*len(samples))
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], uint32(rate))
	binary.LittleEndian.PutUint32(data[28:], uint32(rate*2))
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], uint32(len(data)-44))
	for i, sample := range samples {
		binary.LittleEndian.PutUint16(data[44+2*i:], uint16(sample))
	}
	return os.WriteFile(path, data, 0o600)
}

// ReadFloatMono verifies the RIFF layout and decodes an IEEE float32 WAV.
func ReadFloatMono(path string, rate int) ([]float32, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) < 12 || string(raw[:4]) != "RIFF" || string(raw[8:12]) != "WAVE" ||
		int(binary.LittleEndian.Uint32(raw[4:])) != len(raw)-8 {
		return nil, fmt.Errorf("%s: invalid RIFF header", path)
	}
	chunks := map[string][]byte{}
	for offset := 12; offset < len(raw); {
		if len(raw)-offset < 8 {
			return nil, fmt.Errorf("%s: truncated RIFF chunk at %d", path, offset)
		}
		tag := string(raw[offset : offset+4])
		size := int(binary.LittleEndian.Uint32(raw[offset+4:]))
		offset += 8
		if size+size%2 > len(raw)-offset {
			return nil, fmt.Errorf("%s: truncated %q chunk at %d", path, tag, offset)
		}
		chunks[tag] = raw[offset : offset+size]
		offset += size + size%2
	}
	format := chunks["fmt "]
	u16, u32 := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32
	if len(format) < 16 || u16(format) != 3 || u16(format[2:]) != 1 ||
		int(u32(format[4:])) != rate || int(u32(format[8:])) != 4*rate ||
		u16(format[12:]) != 4 || u16(format[14:]) != 32 {
		return nil, fmt.Errorf("%s: expected mono float32 WAV at %d Hz", path, rate)
	}
	data, ok := chunks["data"]
	if !ok || len(data)%4 != 0 {
		return nil, fmt.Errorf("%s: invalid data chunk", path)
	}
	samples := make([]float32, len(data)/4)
	for i := range samples {
		samples[i] = math.Float32frombits(u32(data[4*i:]))
	}
	return samples, nil
}
