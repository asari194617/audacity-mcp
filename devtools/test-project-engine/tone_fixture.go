package main

import (
	"encoding/binary"
	"math"
)

// writeTone writes the quarter-second PCM16 fixture used by the import checks.
func writeTone(path string, rate, channels int) {
	blockAlign := 2 * channels
	frames := rate / 4
	dataSize := frames * blockAlign
	wav := make([]byte, 44+dataSize)
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(len(wav)-8))
	copy(wav[8:16], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1)
	binary.LittleEndian.PutUint16(wav[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(wav[24:28], uint32(rate))
	binary.LittleEndian.PutUint32(wav[28:32], uint32(rate*blockAlign))
	binary.LittleEndian.PutUint16(wav[32:34], uint16(blockAlign))
	binary.LittleEndian.PutUint16(wav[34:36], 16)
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(dataSize))
	for frame := range frames {
		sample := int16(8000 * math.Sin(2*math.Pi*440*float64(frame)/float64(rate)))
		for channel := range channels {
			offset := 44 + frame*blockAlign + channel*2
			binary.LittleEndian.PutUint16(wav[offset:offset+2], uint16(sample))
		}
	}
	writeFile(path, wav)
}
