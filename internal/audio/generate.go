package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"math/rand"

	"github.com/asari194617/audacity-tools/internal/codecs"
	"github.com/asari194617/audacity-tools/internal/jobs"
	"github.com/asari194617/audacity-tools/internal/progress"
)

const (
	MaxGeneratorChannels   = maxWaveChannels
	MaxGeneratorSampleRate = maxWaveSampleRate
	GenerateTone           = "tone"
	GenerateNoise          = "noise"
	GenerateSilence        = "silence"
)

// Generator describes a new source without requiring an input audio file.
type Generator struct {
	Type            string   `json:"type"`
	DurationSeconds float64  `json:"duration_seconds" jsonschema:"Positive duration, rounded to the nearest sample frame."`
	SampleRate      int      `json:"sample_rate" jsonschema:"Sample rate in Hz."`
	Channels        int      `json:"channels"`
	Amplitude       *float64 `json:"amplitude,omitempty" jsonschema:"Peak amplitude between zero and one, required for tone and noise."`
	FrequencyHz     *float64 `json:"frequency_hz,omitempty" jsonschema:"Tone frequency in Hz, strictly below half the sample rate."`
	Waveform        *string  `json:"waveform,omitempty" jsonschema:"Tone waveform: sine, square, triangle or sawtooth."`
	NoiseColor      *string  `json:"noise_color,omitempty" jsonschema:"Noise color: white, pink or brownian."`
	Seed            *int64   `json:"seed,omitempty" jsonschema:"Noise seed. Omit or use null for deterministic seed zero."`
}

func GeneratorTypes() []string {
	return []string{GenerateTone, GenerateNoise, GenerateSilence}
}

func (g Generator) validate() (wave, int64, error) {
	if g.Channels < 1 || g.Channels > maxWaveChannels || g.SampleRate < 1 || g.SampleRate > maxWaveSampleRate {
		return wave{}, 0, fmt.Errorf("generator requires 1–%d channels and a sample rate of 1–%d Hz", maxWaveChannels, maxWaveSampleRate)
	}
	frames := math.Round(g.DurationSeconds * float64(g.SampleRate))
	if !finite(frames) || frames < 1 || frames > float64(math.MaxUint32)/float64(g.Channels*4) {
		return wave{}, 0, errors.New("generator duration must round to at least one frame and fit in a RIFF/WAVE file")
	}

	if g.Type == GenerateTone || g.Type == GenerateNoise {
		if g.Amplitude == nil || !finite(*g.Amplitude) || *g.Amplitude < 0 || *g.Amplitude > 1 {
			return wave{}, 0, errors.New("tone and noise require amplitude between 0 and 1")
		}
	}
	switch g.Type {
	case GenerateTone:
		if g.FrequencyHz == nil || !finite(*g.FrequencyHz) || *g.FrequencyHz <= 0 || *g.FrequencyHz >= float64(g.SampleRate)/2 || g.Seed != nil || g.NoiseColor != nil {
			return wave{}, 0, errors.New("tone requires frequency_hz below Nyquist and accepts no noise parameters")
		}
		if g.Waveform == nil {
			return wave{}, 0, errors.New("tone requires waveform")
		}
		switch *g.Waveform {
		case "sine", "square", "triangle", "sawtooth":
		default:
			return wave{}, 0, errors.New("tone waveform must be sine, square, triangle or sawtooth")
		}
	case GenerateNoise:
		if g.NoiseColor == nil || g.FrequencyHz != nil || g.Waveform != nil {
			return wave{}, 0, errors.New("noise requires noise_color and accepts no tone parameters")
		}
		switch *g.NoiseColor {
		case "white", "pink", "brownian":
		default:
			return wave{}, 0, errors.New("noise_color must be white, pink or brownian")
		}
	case GenerateSilence:
		if g.Amplitude != nil || g.FrequencyHz != nil || g.Waveform != nil || g.NoiseColor != nil || g.Seed != nil {
			return wave{}, 0, errors.New("silence accepts only duration_seconds, sample_rate and channels")
		}
	default:
		return wave{}, 0, errors.New("generator type must be tone, noise or silence")
	}
	return wave{rate: g.SampleRate, channels: g.Channels, bits: 32, format: waveFormatFloat, dataSize: int64(frames) * int64(g.Channels*4)}, int64(frames), nil
}

func validateGeneratorJob(job Job) (wave, int64, error) {
	if job.Input != "" || !isWAVOutput(job.Output) && !codecs.IsCompressedOutput(job.Output) {
		return wave{}, 0, jobs.WithCode(jobs.InvalidJob, errors.New("generator jobs require a supported new audio output path and no input file"))
	}
	if job.StartSeconds != nil || job.EndSeconds != nil || job.Preview != nil || len(job.Effects) != 0 || len(job.RangeEdits) != 0 || job.Normalization != nil {
		return wave{}, 0, jobs.WithCode(jobs.InvalidJob, errors.New("generator jobs create the complete source; process its published WAV in a subsequent batch"))
	}
	if err := ValidateExport(job.Export, EncodingFloat32, codecs.IsCompressedOutput(job.Output)); err != nil {
		return wave{}, 0, jobs.WithCode(jobs.InvalidJob, err)
	}
	w, frames, err := job.Generator.validate()
	if err != nil {
		return wave{}, 0, jobs.WithCode(jobs.InvalidJob, err)
	}
	return w, frames, nil
}

func validateGeneratedSize(w wave, frames int64) error {
	if err := writeWaveHeader(io.Discard, w, frames); err != nil {
		return jobs.WithCode(jobs.InvalidJob, err)
	}
	return nil
}

func (e *Engine) validateGeneration(ctx context.Context, job Job) (JobResult, error) {
	var result JobResult
	var validation jobs.Validation
	w, frames, err := validateGeneratorJob(job)
	validation.Record("generator", err)
	if err == nil {
		result.Frames, result.SampleRate, result.Channels = frames, w.rate, w.channels
		if job.Export != nil {
			p, err := planJobExport(w, 0, frames, job.Export, job.Output)
			if err != nil {
				validation.Record("export", jobs.WithCode(jobs.InvalidJob, err))
				validation.Skip("wav_size", "prerequisite_failed")
			} else {
				info := p.info().ForDestination(job.Output)
				result.Export = &info
				result.Frames, result.SampleRate, result.Channels = info.Frames, info.SampleRate, info.Channels
				validation.Record("export", nil)
				validation.Record("wav_size", nil)
			}
		} else {
			validation.Record("wav_size", validateGeneratedSize(w, frames))
		}
	} else {
		validation.Skip("wav_size", "prerequisite_failed")
	}
	if job.Output != "" {
		validation.Destination("wav_destination", e.policy.CheckDestination(job.Output))
	}
	if codecs.IsCompressedOutput(job.Output) {
		validation.Record("codec_output", codecs.ValidateOutputOptions(ctx, job.Output, job.Export.CodecOptions()))
	}
	if err := ctx.Err(); err != nil {
		validation.Record("job", err)
	}
	validation.Skip("render", "execution_only")
	validation.Skip("publication", "execution_only")
	result.Checks = validation.Checks
	return result, validation.Err
}

func (e *Engine) generateWAV(ctx context.Context, job Job) (JobResult, error) {
	w, frames, err := validateGeneratorJob(job)
	if err != nil {
		return JobResult{}, err
	}
	if codecs.IsCompressedOutput(job.Output) {
		if err := codecs.ValidateOutputOptions(ctx, job.Output, job.Export.CodecOptions()); err != nil {
			return JobResult{}, err
		}
	}
	var export *exportPlan
	if job.Export != nil {
		p, err := planJobExport(w, 0, frames, job.Export, job.Output)
		if err != nil {
			return JobResult{}, jobs.WithCode(jobs.InvalidJob, err)
		}
		export = &p
	} else if err := validateGeneratedSize(w, frames); err != nil {
		return JobResult{}, err
	}
	build := func(out io.Writer) error {
		return wavReadWriteError(job.Generator.render(ctx, out, w, frames, export))
	}
	build = audioOutputBuilder(ctx, job.Output, job.Export, build)
	if e.policy == nil {
		err = publishWAV(ctx, job.Output, build)
	} else {
		output, openErr := e.policy.OpenOutput(job.Output)
		if openErr != nil {
			return JobResult{}, jobs.WithCode(jobs.PublicationFailed, openErr)
		}
		defer output.Close()
		err = publishScopedWAV(ctx, output, build)
	}
	if err != nil {
		return JobResult{}, err
	}
	result := JobResult{Output: job.Output, Frames: frames, SampleRate: w.rate, Channels: w.channels}
	if export != nil {
		info := export.info().ForDestination(job.Output)
		result.Frames, result.SampleRate, result.Channels = info.Frames, info.SampleRate, info.Channels
		result.Export = &info
	}
	return result, nil
}

func (g Generator) render(ctx context.Context, out io.Writer, w wave, frames int64, export *exportPlan) error {
	var writer *exportWriter
	if export != nil {
		var err error
		writer, err = newExportWriter(out, *export)
		if err != nil {
			return err
		}
		frames = export.end
	} else if err := writeWaveHeader(out, w, frames); err != nil {
		return err
	}
	var tone func(float64) float64
	var noise *noiseGenerator
	if g.Type == GenerateTone {
		tone = toneWaveform(*g.Waveform)
	} else if g.Type == GenerateNoise {
		noise = newNoiseGenerator(g)
	}
	raw := make([]byte, scanBlockFrames*w.channels*4)
	generated := make([]float32, scanBlockFrames*w.channels)
	lastPercent := 0
	for offset := int64(0); offset < frames; {
		if err := ctx.Err(); err != nil {
			return err
		}
		count := min(int64(scanBlockFrames), frames-offset)
		for frame := range count {
			var value float64
			if tone != nil {
				cycles := float64(offset+frame) * *g.FrequencyHz / float64(w.rate)
				value = *g.Amplitude * tone(cycles-math.Floor(cycles))
			}
			for ch := range w.channels {
				if noise != nil {
					value = *g.Amplitude * noise.sample(offset+frame, ch)
				}
				index := frame*int64(w.channels) + int64(ch)
				if writer != nil {
					generated[index] = float32(value)
				} else {
					le.PutUint32(raw[index*4:], math.Float32bits(float32(value)))
				}
			}
		}
		if writer != nil {
			skip := min(count, max(0, export.start-offset))
			if err := writer.add(ctx, generated[skip*int64(w.channels):count*int64(w.channels)]); err != nil {
				return err
			}
		} else if _, err := out.Write(raw[:count*int64(w.channels)*4]); err != nil {
			return err
		}
		offset += count
		percent := int(offset * 100 / frames)
		if percent > lastPercent {
			progress.Report(ctx, progress.RenderingWAV, percent)
			lastPercent = percent
		}
	}
	if writer != nil {
		return writer.finish(ctx)
	}
	return ctx.Err()
}

func toneWaveform(waveform string) func(float64) float64 {
	switch waveform {
	case "sine":
		return func(phase float64) float64 { return math.Sin(2 * math.Pi * phase) }
	case "square":
		return func(phase float64) float64 {
			if phase < .5 {
				return 1
			}
			return -1
		}
	case "triangle":
		return func(phase float64) float64 { return 4*math.Abs(phase-math.Floor(phase+.5)) - 1 }
	default: // validated sawtooth
		return func(phase float64) float64 { return 2*phase - 1 }
	}
}

const pinkOctaves = 16

type noiseGenerator struct {
	color   string
	random  *rand.Rand
	pink    [][pinkOctaves]float64
	pinkSum []float64
	brown   []float64
}

func newNoiseGenerator(g Generator) *noiseGenerator {
	var seed int64
	if g.Seed != nil {
		seed = *g.Seed
	}
	n := &noiseGenerator{color: *g.NoiseColor, random: rand.New(rand.NewSource(seed))}
	switch n.color {
	case "pink":
		n.pink, n.pinkSum = make([][pinkOctaves]float64, g.Channels), make([]float64, g.Channels)
		for ch := range n.pink {
			for octave := range n.pink[ch] {
				n.pink[ch][octave] = n.white()
				n.pinkSum[ch] += n.pink[ch][octave]
			}
		}
	case "brownian":
		n.brown = make([]float64, g.Channels)
	}
	return n
}

func (n *noiseGenerator) white() float64 { return 2*n.random.Float64() - 1 }

func (n *noiseGenerator) sample(frame int64, ch int) float64 {
	switch n.color {
	case "pink":
		// Voss-McCartney octave sum: update one row per frame and add
		// a fresh white component. Each row is held for a different
		// interval, approximating a 1/f power spectrum.
		octave := bits.TrailingZeros64(uint64(frame + 1))
		if octave < pinkOctaves {
			value := n.white()
			n.pinkSum[ch] += value - n.pink[ch][octave]
			n.pink[ch][octave] = value
		}
		return (n.pinkSum[ch] + n.white()) / (pinkOctaves + 1)
	case "brownian":
		// Reflect the integrated white-noise walk at full scale to
		// prevent unbounded drift without hard clipping.
		value := n.brown[ch] + .02*n.white()
		if value > 1 {
			value = 2 - value
		} else if value < -1 {
			value = -2 - value
		}
		n.brown[ch] = value
		return value
	default:
		return n.white()
	}
}
