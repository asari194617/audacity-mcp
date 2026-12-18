package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
)

type wave struct {
	channels    int
	rate        int
	bits        int
	format      int
	channelMask uint32
	extensible  bool
	dataOffset  int64
	dataSize    int64
}

func (w wave) frameBytes() int { return w.channels * (w.bits / 8) }
func (w wave) frames() int64   { return w.dataSize / int64(w.frameBytes()) }

const (
	waveFormatFloat      = 3
	waveFormatExtensible = 0xfffe
	maxWaveChannels      = 8
	maxWaveSampleRate    = 768000
	waveSpeakerCount     = 18
)

func (w wave) hasValidChannelMask() bool {
	return w.channelMask>>waveSpeakerCount == 0 && bits.OnesCount32(w.channelMask) == w.channels
}

var le = binary.LittleEndian

var waveSubformatGUIDTail = [12]byte{0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71}

func readWave(file io.ReadSeeker, fileSize int64) (wave, error) {
	return readWaveContext(context.Background(), file, fileSize)
}

func readWaveContext(ctx context.Context, file io.ReadSeeker, fileSize int64) (wave, error) {
	if err := ctx.Err(); err != nil {
		return wave{}, err
	}
	var root [12]byte
	if _, err := io.ReadFull(file, root[:]); err != nil {
		return wave{}, err
	}
	if string(root[:4]) != "RIFF" || string(root[8:]) != "WAVE" {
		return wave{}, errors.New("expected a RIFF/WAVE audio file")
	}
	end := int64(le.Uint32(root[4:8])) + 8
	if end < 12 || end > fileSize {
		return wave{}, errors.New("invalid RIFF size")
	}
	var w wave
	haveFormat := false
	var chunk [8]byte
	for offset := int64(12); offset < end; {
		if err := ctx.Err(); err != nil {
			return wave{}, err
		}
		if end-offset < 8 {
			return wave{}, errors.New("truncated WAVE chunk header")
		}
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return wave{}, err
		}
		if _, err := io.ReadFull(file, chunk[:]); err != nil {
			return wave{}, err
		}
		id := string(chunk[:4])
		start := offset + 8
		size := int64(le.Uint32(chunk[4:8]))
		next := start + size
		// Python's wave writer can omit the pad byte after the final data chunk.
		finalData := id == "data" && next == end
		if size&1 != 0 && !finalData {
			next++
		}
		if next > end {
			return wave{}, errors.New("truncated WAVE chunk")
		}
		switch id {
		case "fmt ":
			if haveFormat {
				return wave{}, errors.New("multiple WAVE format chunks")
			}
			if err := readWaveFormat(file, size, &w); err != nil {
				return wave{}, err
			}
			haveFormat = true
		case "data":
			if w.dataOffset != 0 {
				return wave{}, errors.New("multiple WAVE data chunks")
			}
			w.dataOffset, w.dataSize = start, size
		}
		offset = next
	}
	if err := ctx.Err(); err != nil {
		return wave{}, err
	}
	if !haveFormat || w.dataOffset == 0 || w.dataSize == 0 {
		return wave{}, errors.New("WAVE file has no usable audio data")
	}
	if w.dataSize%int64(w.frameBytes()) != 0 {
		return wave{}, errors.New("WAVE data ends in an incomplete frame")
	}
	return w, nil
}

func readWaveFormat(r io.Reader, size int64, w *wave) error {
	if size < 16 {
		return errors.New("truncated WAVE format")
	}
	var fmtBytes [40]byte
	if _, err := io.ReadFull(r, fmtBytes[:16]); err != nil {
		return err
	}
	w.format = int(le.Uint16(fmtBytes[:2]))
	w.channels = int(le.Uint16(fmtBytes[2:4]))
	w.rate = int(le.Uint32(fmtBytes[4:8]))
	w.bits = int(le.Uint16(fmtBytes[14:16]))
	if w.format == waveFormatExtensible {
		if size < 40 {
			return errors.New("truncated WAVE extensible format")
		}
		if _, err := io.ReadFull(r, fmtBytes[16:]); err != nil {
			return err
		}
		if le.Uint16(fmtBytes[16:18]) < 22 || int64(le.Uint16(fmtBytes[16:18])) > size-18 ||
			int(le.Uint16(fmtBytes[18:20])) != w.bits || string(fmtBytes[28:40]) != string(waveSubformatGUIDTail[:]) {
			return errors.New("unsupported WAVE extensible format")
		}
		w.extensible = true
		w.channelMask = le.Uint32(fmtBytes[20:24])
		w.format = int(le.Uint32(fmtBytes[24:28]))
	}
	if w.channels < 1 || w.channels > maxWaveChannels || w.rate < 1 || w.rate > maxWaveSampleRate {
		return fmt.Errorf("WAVE requires 1–%d channels and a sample rate up to %d Hz", maxWaveChannels, maxWaveSampleRate)
	}
	if !(w.format == 1 && (w.bits == 16 || w.bits == 24 || w.bits == 32)) && !(w.format == waveFormatFloat && w.bits == 32) {
		return fmt.Errorf("unsupported WAVE encoding (format %d, %d bits)", w.format, w.bits)
	}
	if int(le.Uint16(fmtBytes[12:14])) != w.frameBytes() ||
		int(le.Uint32(fmtBytes[8:12])) != w.rate*w.frameBytes() {
		return errors.New("invalid WAVE block alignment or byte rate")
	}
	return nil
}

// Inspection uses float64 to distinguish full scale from adjacent PCM32
// samples. Rendering continues to use float32 throughout the effect chain.
func decodeSamples[T float32 | float64](raw []byte, samples []T, w wave) error {
	width := w.bits / 8
	for index := range samples {
		data := raw[index*width:]
		var value T
		switch {
		case w.format == waveFormatFloat:
			value = T(math.Float32frombits(le.Uint32(data)))
		case w.bits == 16:
			value = T(int16(le.Uint16(data))) / 32768
		case w.bits == 24:
			// Sign-extend the 24-bit little-endian value.
			packed := int32(data[0]) | int32(data[1])<<8 | int32(data[2])<<16
			value = T((packed<<8)>>8) / 8388608
		default:
			value = T(int32(le.Uint32(data))) / 2147483648
		}
		if !finite(float64(value)) {
			return errors.New("WAVE audio contains a non-finite sample")
		}
		samples[index] = value
	}
	return nil
}

func writeWaveHeader(out io.Writer, w wave, frames int64) error {
	const (
		floatBits            = 32
		floatBytes           = floatBits / 8
		formatStart          = 20
		standardFormatSize   = 16
		extensibleFormatSize = 40
		trailerSize          = 20 // fact chunk and data chunk header
	)
	formatSize := standardFormatSize
	if w.extensible || w.channels > 2 {
		formatSize = extensibleFormatSize
	}
	headerSize := formatStart + formatSize + trailerSize
	blockAlign := w.channels * floatBytes
	dataBytes := frames * int64(blockAlign)
	if dataBytes > math.MaxUint32-int64(headerSize-8) {
		return errors.New("output is too large for a RIFF/WAVE file")
	}

	var header [formatStart + extensibleFormatSize + trailerSize]byte
	copy(header[:], "RIFF")
	le.PutUint32(header[4:8], uint32(dataBytes+int64(headerSize-8)))
	copy(header[8:], "WAVEfmt ")
	le.PutUint32(header[16:20], uint32(formatSize))
	le.PutUint16(header[20:22], waveFormatFloat)
	le.PutUint16(header[22:24], uint16(w.channels))
	le.PutUint32(header[24:28], uint32(w.rate))
	le.PutUint32(header[28:32], uint32(w.rate*blockAlign))
	le.PutUint16(header[32:34], uint16(blockAlign))
	le.PutUint16(header[34:36], floatBits)
	if formatSize == extensibleFormatSize {
		le.PutUint16(header[20:22], waveFormatExtensible)
		le.PutUint16(header[36:38], 22)
		le.PutUint16(header[38:40], floatBits)
		// Leave the mask at zero unless it assigns every channel to a defined speaker.
		if w.hasValidChannelMask() {
			le.PutUint32(header[40:44], w.channelMask)
		}
		le.PutUint32(header[44:48], waveFormatFloat)
		copy(header[48:60], waveSubformatGUIDTail[:])
	}

	trailer := header[formatStart+formatSize : headerSize]
	copy(trailer[:4], "fact")
	le.PutUint32(trailer[4:8], 4)
	le.PutUint32(trailer[8:12], uint32(frames))
	copy(trailer[12:16], "data")
	le.PutUint32(trailer[16:20], uint32(dataBytes))
	_, err := out.Write(header[:headerSize])
	return err
}
