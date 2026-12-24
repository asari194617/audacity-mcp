package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

const (
	EncodingFloat32 = "float32"
	EncodingPCM16   = "pcm16"
	EncodingPCM24   = "pcm24"
	EncodingPCM32   = "pcm32"
)

// ExportSettings controls the final, rendered audio independently of effects.
// Zero values preserve the source rate and channels and the workflow's encoding.
type ExportSettings struct {
	SampleRate   int               `json:"sample_rate,omitempty" jsonschema:"Output sample rate in Hz. Omit to retain the rendered rate."`
	Channels     int               `json:"channels,omitempty" jsonschema:"Output channel count. Mono is an equal-weight downmix; mono can be duplicated to stereo."`
	ChannelMap   [][]float64       `json:"channel_map,omitempty" jsonschema:"Optional matrix of output rows by input channels, containing linear mixing weights."`
	ChannelMask  *uint32           `json:"channel_mask,omitempty" jsonschema:"Optional WAVE speaker position bitmask for the output channel order. Zero explicitly omits speaker positions."`
	Encoding     string            `json:"encoding,omitempty" jsonschema:"WAV encoding: float32, pcm16, pcm24 or pcm32. The default depends on the workflow."`
	Dither       bool              `json:"dither,omitempty" jsonschema:"Apply deterministic triangular dither before integer PCM quantization."`
	Tags         map[string]string `json:"tags,omitempty" jsonschema:"Caller-supplied metadata tags (the source tags are not copied)."`
	BitrateKbps  int               `json:"bitrate_kbps,omitempty" jsonschema:"Target bitrate for a compatible compressed encoder."`
	Quality      *float64          `json:"quality,omitempty" jsonschema:"Encoder-specific quality for compressed output."`
	StartSeconds *float64          `json:"start_seconds,omitempty" jsonschema:"Export interval start in seconds relative to the rendered selection."`
	EndSeconds   *float64          `json:"end_seconds,omitempty" jsonschema:"Exclusive export interval end in seconds relative to the rendered selection."`
}

type ExportInfo struct {
	Frames     int64  `json:"frames"`
	Channels   int    `json:"channels"`
	SampleRate int    `json:"sample_rate"`
	Encoding   string `json:"encoding"`
}

type ExportCapabilities struct {
	Encodings        []string `json:"wav_encodings"`
	Tags             []string `json:"wav_metadata_tags"`
	MaxChannels      int      `json:"max_channels"`
	MaxSampleRate    int      `json:"max_sample_rate_hz"`
	ChannelMapping   bool     `json:"channel_mapping"`
	ChannelMask      bool     `json:"channel_mask"`
	Dither           bool     `json:"pcm_dither"`
	RangeSelection   bool     `json:"range_selection"`
	MaxResampleRatio int      `json:"max_resample_ratio"`
}

const maxResampleRatio = 32

// ExportFormats reports the options supported without any external codec.
func ExportFormats() ExportCapabilities {
	tags := make([]string, 0, len(wavTagIDs))
	for tag := range wavTagIDs {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	return ExportCapabilities{
		Encodings: []string{EncodingFloat32, EncodingPCM16, EncodingPCM24, EncodingPCM32},
		Tags:      tags, MaxChannels: maxWaveChannels, MaxSampleRate: maxWaveSampleRate,
		ChannelMapping: true, ChannelMask: true, Dither: true, RangeSelection: true, MaxResampleRatio: maxResampleRatio,
	}
}

var wavTagIDs = map[string]string{
	"title": "INAM", "artist": "IART", "album": "IPRD", "comment": "ICMT",
	"date": "ICRD", "genre": "IGNR", "copyright": "ICOP", "track": "ITRK", "software": "ISFT",
}

// ValidateExport checks settings that do not depend on the rendered format.
// Compressed encoders validate their own bitrate, quality and tag combinations.
func ValidateExport(settings *ExportSettings, defaultEncoding string, compressed bool) error {
	if settings == nil {
		return nil
	}
	if settings.SampleRate < 0 || settings.SampleRate > maxWaveSampleRate ||
		settings.Channels < 0 || settings.Channels > maxWaveChannels {
		return errors.New("export sample_rate or channels are outside the supported range")
	}
	encoding := settings.Encoding
	if encoding == "" {
		encoding = defaultEncoding
	}
	switch encoding {
	case EncodingFloat32, EncodingPCM16, EncodingPCM24, EncodingPCM32:
	default:
		return errors.New("export encoding must be float32, pcm16, pcm24 or pcm32")
	}
	if compressed {
		if settings.Encoding != "" || settings.Dither {
			return errors.New("WAV encoding and dither are unavailable for compressed output")
		}
	} else {
		if settings.BitrateKbps != 0 || settings.Quality != nil {
			return errors.New("bitrate_kbps and quality require compressed output")
		}
		if settings.Dither && encoding == EncodingFloat32 {
			return errors.New("dither requires integer PCM encoding")
		}
	}
	for _, bound := range []*float64{settings.StartSeconds, settings.EndSeconds} {
		if bound != nil && (!finite(*bound) || *bound < 0) {
			return errors.New("export bounds must be finite and nonnegative")
		}
	}
	if settings.StartSeconds != nil && settings.EndSeconds != nil && *settings.StartSeconds >= *settings.EndSeconds {
		return errors.New("export start must precede end")
	}
	if settings.ChannelMask != nil {
		mask := *settings.ChannelMask
		count := settings.Channels
		if count == 0 {
			count = len(settings.ChannelMap)
		}
		if mask>>waveSpeakerCount != 0 || mask != 0 && count != 0 && bits.OnesCount32(mask) != count {
			return errors.New("channel_mask must assign each output channel to one WAVE speaker position")
		}
	}
	if settings.ChannelMap != nil {
		if len(settings.ChannelMap) < 1 || len(settings.ChannelMap) > maxWaveChannels ||
			settings.Channels != 0 && settings.Channels != len(settings.ChannelMap) {
			return errors.New("channel_map rows must match the requested output channels")
		}
		width := len(settings.ChannelMap[0])
		if width < 1 || width > maxWaveChannels {
			return errors.New("channel_map must contain between 1 and 8 input columns")
		}
		for _, row := range settings.ChannelMap {
			if len(row) != width {
				return errors.New("all channel_map rows must have the same number of input columns")
			}
			for _, weight := range row {
				if !finite(weight) || math.Abs(weight) > 8 {
					return errors.New("channel_map weights must be finite and between -8 and 8")
				}
			}
		}
	}
	for tag, value := range settings.Tags {
		if !compressed && wavTagIDs[tag] == "" {
			return errors.New("unsupported WAV metadata tag; see export capabilities")
		}
		if !utf8.ValidString(value) || strings.ContainsRune(value, 0) || len(value) > 4096 {
			return errors.New("metadata values must be NUL-free UTF-8 of at most 4096 bytes")
		}
	}
	return nil
}

type exportPlan struct {
	inputRate     int
	inputChannels int
	start, end    int64
	output        wave
	frames        int64
	encoding      string
	matrix        [][]float64
	tags          map[string]string
	dither        bool
}

func planExport(w wave, start, end int64, settings *ExportSettings, defaultEncoding string) (exportPlan, error) {
	p := exportPlan{inputRate: w.rate, inputChannels: w.channels, start: start, end: end, output: w, encoding: defaultEncoding}
	if settings == nil {
		settings = &ExportSettings{}
	}
	if err := ValidateExport(settings, defaultEncoding, false); err != nil {
		return p, err
	}
	if settings.StartSeconds != nil || settings.EndSeconds != nil {
		selection := w
		selection.dataSize = (end - start) * int64(w.frameBytes())
		first, last, err := frameRange(selection, Job{StartSeconds: settings.StartSeconds, EndSeconds: settings.EndSeconds})
		if err != nil {
			return p, fmt.Errorf("invalid export interval: %w", err)
		}
		p.start, p.end = start+first, start+last
	}
	if settings.SampleRate != 0 {
		p.output.rate = settings.SampleRate
	}
	if settings.Channels != 0 {
		p.output.channels = settings.Channels
	}
	if settings.ChannelMap != nil {
		if len(settings.ChannelMap[0]) != w.channels {
			return p, errors.New("channel_map columns must match the rendered input channels")
		}
		p.matrix = settings.ChannelMap
		p.output.channels = len(p.matrix)
	} else if p.output.channels != w.channels {
		switch {
		case p.output.channels == 1:
			row := make([]float64, w.channels)
			for i := range row {
				row[i] = 1 / float64(w.channels)
			}
			p.matrix = [][]float64{row}
		case w.channels == 1 && p.output.channels == 2:
			p.matrix = [][]float64{{1}, {1}}
		default:
			return p, errors.New("changing this channel count requires an explicit channel_map")
		}
	}
	if p.matrix != nil {
		p.output.channelMask = 0
		p.output.extensible = p.output.channels > 2
	}
	if settings.ChannelMask != nil {
		p.output.channelMask = *settings.ChannelMask
		if p.output.channelMask != 0 && !p.output.hasValidChannelMask() {
			return p, errors.New("channel_mask must assign each output channel to one WAVE speaker position")
		}
		p.output.extensible = p.output.channelMask != 0 || p.output.channels > 2
	}
	if settings.Encoding != "" {
		p.encoding = settings.Encoding
	}
	p.output.format = 1
	switch p.encoding {
	case EncodingFloat32:
		p.output.format, p.output.bits = waveFormatFloat, 32
	case EncodingPCM16:
		p.output.bits = 16
	case EncodingPCM24:
		p.output.bits = 24
	case EncodingPCM32:
		p.output.bits = 32
	}
	if max(p.inputRate, p.output.rate) > maxResampleRatio*min(p.inputRate, p.output.rate) {
		return p, fmt.Errorf("export resampling ratio exceeds %d:1", maxResampleRatio)
	}
	frames := math.Round(float64(p.end-p.start) * float64(p.output.rate) / float64(p.inputRate))
	if frames > math.MaxUint32/float64(p.output.frameBytes()) {
		return p, errors.New("output is too large for a RIFF/WAVE file")
	}
	p.frames = int64(frames)
	if p.frames < 1 {
		return p, errors.New("the resampled export interval is shorter than one output frame")
	}
	p.tags, p.dither = settings.Tags, settings.Dither
	if err := writeExportHeader(io.Discard, p); err != nil {
		return p, err
	}
	return p, nil
}

// PlanExport describes a render-independent WAV export plan from its
// source dimensions. Projects use it for dry-run validation.
func PlanExport(sampleRate, channels int, frames int64, settings *ExportSettings, defaultEncoding string) (ExportInfo, error) {
	if sampleRate < 1 || sampleRate > maxWaveSampleRate || channels < 1 || channels > maxWaveChannels || frames < 1 {
		return ExportInfo{}, errors.New("rendered audio has unsupported dimensions")
	}
	w := wave{rate: sampleRate, channels: channels, bits: 32, format: waveFormatFloat}
	if frames > math.MaxInt64/int64(w.frameBytes()) {
		return ExportInfo{}, errors.New("rendered audio exceeds supported dimensions")
	}
	w.dataSize = frames * int64(w.frameBytes())
	p, err := planExport(w, 0, frames, settings, defaultEncoding)
	return p.info(), err
}

// CodecOptions passes compressed-encoder controls without copying source tags.
func (s *ExportSettings) CodecOptions() codecs.EncodeOptions {
	if s == nil {
		return codecs.EncodeOptions{}
	}
	return codecs.EncodeOptions{BitrateKbps: s.BitrateKbps, Quality: s.Quality, Tags: s.Tags}
}

// For compressed outputs, the dimensions describe the audio submitted to the
// encoder. Lossy formats may add padding or store a rate mandated by the codec.
func (info ExportInfo) ForDestination(path string) ExportInfo {
	if codec := codecs.OutputCodec(path); codec != "" {
		info.Encoding = codec
	}
	return info
}

// ValidateCodecDimensions checks explicit requests rather than relying on
// FFmpeg's automatic resampling or channel downmix for unsupported parameters.
func ValidateCodecDimensions(info ExportInfo, settings *ExportSettings, path string) error {
	if settings == nil || !codecs.IsCompressedOutput(path) {
		return nil
	}
	rate, channels := settings.SampleRate, settings.Channels
	if settings.ChannelMap != nil {
		channels = info.Channels
	}
	return codecs.ValidateOutputDimensions(path, rate, channels)
}

func planJobExport(w wave, start, end int64, settings *ExportSettings, path string) (exportPlan, error) {
	requested := settings
	if codecs.IsCompressedOutput(path) {
		settings = IntermediateWAVSettings(settings)
	}
	p, err := planExport(w, start, end, settings, EncodingFloat32)
	if err != nil {
		return p, err
	}
	return p, ValidateCodecDimensions(p.info(), requested, path)
}

func (p exportPlan) info() ExportInfo {
	return ExportInfo{Frames: p.frames, Channels: p.output.channels, SampleRate: p.output.rate, Encoding: p.encoding}
}

// IntermediateWAVSettings projects compressed-output settings onto the float32
// WAV render prior to encoding. The caller validates the original settings
// and passes metadata, bitrate and quality to the compressed encoder.
func IntermediateWAVSettings(settings *ExportSettings) *ExportSettings {
	if settings == nil {
		return nil
	}
	intermediate := *settings
	intermediate.Encoding, intermediate.Dither = EncodingFloat32, false
	intermediate.Tags, intermediate.BitrateKbps, intermediate.Quality = nil, 0, nil
	return &intermediate
}

// TransformWAV converts a private, already-rendered WAV to an explicit export
// format. The caller owns the source file and the destination's publication.
func TransformWAV(ctx context.Context, source *os.File, out io.Writer, settings *ExportSettings, defaultEncoding string) (ExportInfo, error) {
	stat, err := source.Stat()
	if err != nil {
		return ExportInfo{}, err
	}
	w, err := readWaveContext(ctx, source, stat.Size())
	if err != nil {
		return ExportInfo{}, err
	}
	p, err := planExport(w, 0, w.frames(), settings, defaultEncoding)
	if err != nil {
		return ExportInfo{}, jobs.WithCode(jobs.InvalidJob, err)
	}
	writer, err := newExportWriter(out, p)
	if err != nil {
		return ExportInfo{}, err
	}
	w.dataOffset += p.start * int64(w.frameBytes())
	w.dataSize = (p.end - p.start) * int64(w.frameBytes())
	data := io.NewSectionReader(source, w.dataOffset, w.dataSize)
	err = scanSamples(ctx, data, w, func(_ wave, _ int64, block []float32) error {
		return writer.add(ctx, block)
	})
	if err == nil {
		err = writer.finish(ctx)
	}
	return p.info(), err
}
