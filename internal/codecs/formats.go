// Package codecs uses an optional FFmpeg installation for independent audio
// formats outside the built-in WAV engine.
package codecs

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

// Format describes the codecs actually available in the local FFmpeg build.
type Format struct {
	Name             string   `json:"name"`
	Extensions       []string `json:"input_extensions"`
	OutputExtensions []string `json:"output_extensions"`
	Codec            string   `json:"codec"`
	Decode           bool     `json:"decode"`
	Encode           bool     `json:"encode"`
	Encoder          string   `json:"encoder,omitempty"`
	Reason           string   `json:"reason,omitempty"`
	SetupHint        string   `json:"setup_hint,omitempty"`
}

type specification struct {
	name, codec, demuxer, muxer string
	extensions                  []string
	decoders, encoders          []string
}

var supported = []specification{
	{"MP3", "mp3", "mp3", "mp3", []string{".mp3"}, []string{"mp3float", "mp3", "mp3_at"}, []string{"libmp3lame"}},
	{"FLAC", "flac", "flac", "flac", []string{".flac"}, []string{"flac"}, []string{"flac"}},
	{"Ogg Vorbis", "vorbis", "ogg", "ogg", []string{".ogg", ".oga"}, []string{"vorbis", "libvorbis"}, []string{"libvorbis", "vorbis"}},
	{"Ogg Opus", "opus", "ogg", "opus", []string{".opus", ".ogg", ".oga"}, []string{"opus", "libopus"}, []string{"libopus", "opus"}},
	{"ADTS AAC", "aac", "aac", "adts", []string{".aac"}, []string{"aac", "aac_fixed", "aac_at"}, []string{"aac"}},
	{"M4A AAC", "aac", "mov", "ipod", []string{".m4a"}, []string{"aac", "aac_fixed", "aac_at"}, []string{"aac"}},
}

type inventory struct {
	path                                 string
	decoders, encoders, demuxers, muxers map[string]bool
}

const setupHint = "Install FFmpeg (brew install ffmpeg on macOS) and ensure ffmpeg is on the CLI or MCP server PATH."

func scanInventory(ctx context.Context) inventory {
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return inventory{}
	}
	encoders, err := exec.CommandContext(probe, path, "-hide_banner", "-encoders").Output()
	if err != nil {
		return inventory{}
	}
	decoders, err := exec.CommandContext(probe, path, "-hide_banner", "-decoders").Output()
	if err != nil {
		return inventory{}
	}
	formats, err := exec.CommandContext(probe, path, "-hide_banner", "-formats").Output()
	if err != nil {
		return inventory{}
	}
	result := inventory{path: path, encoders: codecNames(string(encoders)), decoders: codecNames(string(decoders)), demuxers: map[string]bool{}, muxers: map[string]bool{}}
	for _, line := range strings.Split(string(formats), "\n") {
		if len(line) < 5 || line[0] != ' ' {
			continue
		}
		fields := strings.Fields(line[3:])
		if len(fields) < 2 {
			continue
		}
		for _, name := range strings.Split(fields[0], ",") {
			if line[1] == 'D' {
				result.demuxers[name] = true
			}
			if line[2] == 'E' {
				result.muxers[name] = true
			}
		}
	}
	return result
}

func codecNames(output string) map[string]bool {
	names := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 2 && len(fields[0]) >= 6 && fields[0][0] == 'A' {
			names[fields[1]] = true
		}
	}
	return names
}

func firstAvailable(names []string, available map[string]bool) string {
	for _, name := range names {
		if available[name] {
			return name
		}
	}
	return ""
}

func (s specification) available(i inventory) Format {
	result := Format{Name: s.name, Extensions: s.extensions, OutputExtensions: s.extensions, Codec: s.codec}
	if s.codec == "opus" {
		result.OutputExtensions = []string{".opus"}
	}
	result.Decode = i.demuxers[s.demuxer] && firstAvailable(s.decoders, i.decoders) != "" &&
		i.encoders["pcm_f32le"] && i.muxers["wav"]
	if i.muxers[s.muxer] && i.demuxers["wav"] && i.decoders["pcm_f32le"] && i.decoders["pcm_s16le"] {
		result.Encoder = firstAvailable(s.encoders, i.encoders)
		result.Encode = result.Encoder != ""
	}
	switch {
	case i.path == "":
		result.Reason, result.SetupHint = "ffmpeg_unavailable", setupHint
	case !result.Decode || !result.Encode:
		result.Reason = "codec_unavailable"
		result.SetupHint = "Use an FFmpeg build with the requested demuxer, decoder, encoder and muxer."
	}
	return result
}

// Discover reports each supported candidate, including unavailable codecs. An
// Ogg file may contain Vorbis or Opus. A .ogg or .oga output selects Vorbis;
// a .opus output selects Opus.
func Discover(ctx context.Context) []Format {
	i := scanInventory(ctx)
	formats := make([]Format, 0, len(supported))
	for _, spec := range supported {
		formats = append(formats, spec.available(i))
	}
	return formats
}

func inputSpecifications(filename string) []specification {
	extension := strings.ToLower(filepath.Ext(filename))
	var specs []specification
	for _, spec := range supported {
		for _, candidate := range spec.extensions {
			if candidate == extension {
				specs = append(specs, spec)
				break
			}
		}
	}
	return specs
}

// IsCompressedInput identifies input paths eligible for the optional decoder.
func IsCompressedInput(filename string) bool { return len(inputSpecifications(filename)) != 0 }

func outputSpecification(filename string) (specification, bool) {
	// The first Ogg candidate is the Vorbis output.
	specs := inputSpecifications(filename)
	if len(specs) > 0 {
		return specs[0], true
	}
	return specification{}, false
}

// IsCompressedOutput identifies the supported non-WAV output suffixes.
func IsCompressedOutput(filename string) bool {
	_, ok := outputSpecification(filename)
	return ok
}

func unavailable(format Format) error {
	return jobs.WithCode(jobs.Code("codec_unavailable"), fmt.Errorf("%s codec unavailable. %s", format.Name, format.SetupHint))
}

// ValidateOutput checks whether the requested output encoder and muxer exist.
// It performs no rendering and creates no files.
func ValidateOutput(ctx context.Context, path string) error {
	return ValidateOutputOptions(ctx, path, EncodeOptions{})
}

// OutputCodec identifies the selected compressed encoding.
func OutputCodec(path string) string {
	spec, ok := outputSpecification(path)
	if !ok {
		return ""
	}
	return spec.codec
}

// ValidateOutputDimensions validates rates and channel counts explicitly
// requested by callers. Zero means the default (codec negotiation permitted).
func ValidateOutputDimensions(path string, rate, channels int) error {
	spec, ok := outputSpecification(path)
	if !ok {
		return nil
	}
	var rates []int
	switch spec.codec {
	case "mp3":
		rates = []int{8000, 11025, 12000, 16000, 22050, 24000, 32000, 44100, 48000}
		if channels > 2 {
			return fmt.Errorf("MP3 output supports mono or stereo")
		}
	case "aac":
		rates = []int{7350, 8000, 11025, 12000, 16000, 22050, 24000, 32000, 44100, 48000, 64000, 88200, 96000}
	case "opus":
		rates = []int{8000, 12000, 16000, 24000, 48000}
	case "flac":
		if rate > 655350 {
			return fmt.Errorf("FLAC output sample rate exceeds 655350 Hz")
		}
	}
	if rate != 0 && len(rates) != 0 && !slices.Contains(rates, rate) {
		return fmt.Errorf("%s output does not support the requested sample rate", spec.name)
	}
	return nil
}
