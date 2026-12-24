package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/asari194617/audacity-tools/internal/filescope"
	"github.com/asari194617/audacity-tools/internal/jobs"
)

func ptr[T any](v T) *T { return &v }

func makeWave(t *testing.T, path string, rate, channels int, samples []float32) {
	t.Helper()
	var file bytes.Buffer
	if err := writeWaveHeader(&file, wave{channels: channels, rate: rate}, int64(len(samples)/channels)); err != nil {
		t.Fatal(err)
	}
	if err := binary.Write(&file, le, samples); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, file.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func readSamples(t *testing.T, path string) (wave, []float32) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	w, err := readWave(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]float32, int(w.frames())*w.channels)
	if err := decodeSamples(data[w.dataOffset:w.dataOffset+w.dataSize], samples, w); err != nil {
		t.Fatal(err)
	}
	return w, samples
}

func TestBatchProcessesIndependentFilesAndKeepsOrder(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "source.wav")
	makeWave(t, input, 8000, 2, []float32{.25, -.25, .25, -.25, .5, -.5, .25, -.25})
	a, b := filepath.Join(dir, "a.wav"), filepath.Join(dir, "b.wav")
	result, err := NewEngine().Run(t.Context(), Batch{Workers: 2, Jobs: []Job{
		{Input: input, Output: a, StartSeconds: ptr(1. / 8000), EndSeconds: ptr(3. / 8000), Effects: []Effect{{Type: "amplify", DB: ptr(6.020599913)}}},
		{Input: input, Output: b, Effects: []Effect{{Type: "invert"}, {Type: "fade_out"}}},
		{Input: filepath.Join(dir, "missing.wav"), Output: filepath.Join(dir, "missing-out.wav")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Failed() || result.Jobs[0].Frames != 2 || result.Jobs[1].Frames != 4 || result.Jobs[2].Error == "" {
		t.Fatalf("%+v", result)
	}
	w, one := readSamples(t, a)
	_, two := readSamples(t, b)
	if w.channels != 2 || w.rate != 8000 || len(one) != 4 || math.Abs(float64(one[2]-1)) > 1e-5 || two[0] != -.25 || two[7] != 0 {
		t.Fatalf("wrong samples: %v %v", one, two)
	}
}

func TestBatchRejectsDependenciesBeforePublishing(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.wav")
	makeWave(t, source, 8000, 1, []float32{.25, -.25})
	intermediate := filepath.Join(dir, "intermediate.wav")
	output := filepath.Join(dir, "output.wav")
	alias := filepath.Join(dir, "future-input.wav")
	if err := os.Symlink(filepath.Base(intermediate), alias); err != nil {
		t.Fatal(err)
	}

	engine := NewEngine()
	for _, input := range []string{intermediate, alias} {
		for _, workers := range []int{1, 2} {
			result, err := engine.Run(t.Context(), Batch{Workers: workers, Jobs: []Job{
				{Input: source, Output: intermediate},
				{Input: input, Output: output},
			}})
			if err == nil || !strings.Contains(err.Error(), "job 1 output") ||
				!strings.Contains(err.Error(), "job 2 input") ||
				!strings.Contains(err.Error(), "sequential requests") || len(result.Jobs) != 0 {
				t.Fatalf("input %q, workers %d: got %+v, %v", input, workers, result, err)
			}
			for _, path := range []string{intermediate, output} {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("workers %d: a rejected batch published %q (lstat error %v)", workers, path, err)
				}
			}
		}
	}
}

func TestAudacityFilterUsesIndependentChannelStateAndPassbands(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "sines.wav")
	const rate = 16000
	samples := make([]float32, rate*2)
	for i := range rate {
		samples[2*i] = float32(.2*math.Sin(2*math.Pi*200*float64(i)/rate) + .2*math.Sin(2*math.Pi*4000*float64(i)/rate))
	}
	makeWave(t, input, rate, 2, samples)
	names := []string{"low_pass", "high_pass"}
	jobs := make([]Job, len(names))
	for i, name := range names {
		jobs[i] = Job{Input: input, Output: filepath.Join(dir, name+".wav"),
			Effects: []Effect{{Type: name, CutoffHz: ptr(1000.), Order: ptr(4)}}}
	}
	result, err := NewEngine().Run(t.Context(), Batch{Jobs: jobs, Workers: 2})
	if err != nil || result.Failed() {
		t.Fatalf("%v %+v", err, result)
	}
	for i, job := range jobs {
		_, output := readSamples(t, job.Output)
		low, high := tone(output, rate, 200), tone(output, rate, 4000)
		if (i == 0 && !(low > .18 && high < .01)) || (i == 1 && !(high > .18 && low < .01)) {
			t.Fatalf("%s low=%f high=%f", names[i], low, high)
		}
		for n := 1; n < len(output); n += 2 {
			if output[n] != 0 {
				t.Fatal("silent channel was affected")
			}
		}
	}
}

func tone(samples []float32, rate, freq int) float64 {
	var re, im float64
	for i := rate / 2; i < rate; i++ {
		angle := 2 * math.Pi * float64(freq*i) / float64(rate)
		re += float64(samples[2*i]) * math.Cos(angle)
		im += float64(samples[2*i]) * math.Sin(angle)
	}
	return 4 * math.Hypot(re, im) / float64(rate)
}

func TestWorkersOverlap(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	engine := &Engine{slots: make(chan struct{}, 2), jobTimeout: time.Minute, run: func(ctx context.Context, job Job) (JobResult, error) {
		started <- struct{}{}
		select {
		case <-release:
			return JobResult{Output: job.Output}, nil
		case <-ctx.Done():
			return JobResult{}, ctx.Err()
		}
	}}
	done := make(chan BatchResult, 1)
	go func() {
		result, _ := engine.Run(ctx, Batch{Jobs: []Job{{Output: "a.wav"}, {Output: "b.wav"}}, Workers: 2})
		done <- result
	}()
	for range 2 {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("jobs did not overlap")
		}
	}
	close(release)
	if result := <-done; result.Failed() || result.Jobs[1].Output != "b.wav" {
		t.Fatalf("%+v", result)
	}
}

func TestConcurrentOutputCollisionNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "input.wav"), filepath.Join(dir, "output.wav")
	makeWave(t, input, 8000, 1, []float32{.125, .125})
	batch := Batch{Jobs: []Job{{Input: input, Output: output}}}
	engine := NewEngine()
	var success atomic.Int32
	done := make(chan struct{}, 2)
	for range 2 {
		go func() {
			result, err := engine.Run(t.Context(), batch)
			if err == nil && !result.Failed() {
				success.Add(1)
			}
			done <- struct{}{}
		}()
	}
	for range 2 {
		<-done
	}
	if success.Load() != 1 {
		t.Fatalf("expected one writer, got %d", success.Load())
	}
	_, samples := readSamples(t, output)
	if samples[0] != .125 {
		t.Fatal(samples)
	}
	if names, err := filepath.Glob(filepath.Join(dir, ".audacity-mcp-*")); err != nil || len(names) != 0 {
		t.Fatal(err, names)
	}
}

func TestInvalidJobsAndCancellation(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "sample.wav")
	makeWave(t, input, 8000, 1, []float32{1, 2})
	out := filepath.Join(dir, "out.wav")
	engine := NewEngine()
	for _, job := range []Job{
		{Input: input, Output: out, StartSeconds: ptr(1.)},
		{Input: input, Output: out, Effects: []Effect{{Type: "unknown"}}},
		{Input: input, Output: out, Effects: []Effect{{Type: "low_pass", CutoffHz: ptr(5000.)}}},
		{Input: input, Output: out, Effects: []Effect{{Type: "amplify"}}},
		{Input: input, Output: out, Effects: []Effect{{Type: "invert", DB: ptr(1.)}}},
		{Input: input, Output: out, Effects: []Effect{{Type: "fade_in", Seconds: ptr(-1.)}}},
		{Input: dir, Output: out},
		{Input: input, Output: "other.ext"},
	} {
		result, err := engine.Run(t.Context(), Batch{Jobs: []Job{job}})
		if err != nil || !result.Failed() {
			t.Fatal(job, result, err)
		}
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, batch := range []Batch{
		{}, {Jobs: []Job{{Output: out}}, Workers: 17}, {Jobs: []Job{{Output: out}, {Output: out}}},
	} {
		if _, err := engine.Run(t.Context(), batch); err == nil {
			t.Fatal(batch)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, err := engine.Run(ctx, Batch{Jobs: []Job{{Input: input, Output: out}}})
	if err != nil || result.Status != jobs.Canceled || result.Jobs[0].ErrorCode != jobs.RequestCanceled ||
		result.Jobs[0].Published != (jobs.Artifacts{}) {
		t.Fatal(result, err)
	}
}

func TestWaveInputFormatsAndMalformedData(t *testing.T) {
	for _, tc := range []struct {
		format, bits int
		raw          []byte
		want         float32
	}{
		{1, 16, []byte{0, 0x80}, -1},
		{1, 24, []byte{0, 0, 0x80}, -1},
		{1, 32, []byte{0, 0, 0, 0x80}, -1},
		{3, 32, []byte{0, 0, 0, 0x3f}, .5},
	} {
		data := make([]byte, 44+len(tc.raw)+(len(tc.raw)&1))
		copy(data, "RIFF")
		le.PutUint32(data[4:], uint32(len(data)-8))
		copy(data[8:], "WAVEfmt ")
		le.PutUint32(data[16:], 16)
		le.PutUint16(data[20:], uint16(tc.format))
		le.PutUint16(data[22:], 1)
		le.PutUint32(data[24:], 8000)
		le.PutUint32(data[28:], uint32(8000*len(tc.raw)))
		le.PutUint16(data[32:], uint16(len(tc.raw)))
		le.PutUint16(data[34:], uint16(tc.bits))
		copy(data[36:], "data")
		le.PutUint32(data[40:], uint32(len(tc.raw)))
		copy(data[44:], tc.raw)
		w, err := readWave(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		dst := make([]float32, 1)
		if err := decodeSamples(tc.raw, dst, w); err != nil || dst[0] != tc.want {
			t.Fatal(dst, err)
		}
		for _, damaged := range [][]byte{data[:7], data[:len(data)-1], append([]byte("NOPE"), data[4:]...)} {
			if _, err := readWave(bytes.NewReader(damaged), int64(len(damaged))); err == nil {
				t.Fatal("damaged wave was accepted")
			}
		}
	}
	if err := decodeSamples([]byte{0, 0, 0x80, 0x7f}, make([]float32, 1), wave{format: 3, bits: 32}); err == nil {
		t.Fatal("infinity was accepted")
	}
}

func TestMixedBatchCanRetryOnlyAnUnpublishedJob(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.wav"), filepath.Join(dir, "second.wav")
	published, pending := filepath.Join(dir, "published.wav"), filepath.Join(dir, "pending.wav")
	makeWave(t, first, 8000, 1, []float32{.125})
	manifest := Batch{Jobs: []Job{
		{ID: "first", Input: first, Output: published},
		{ID: "second", Input: second, Output: pending},
	}}
	engine := NewEngine()
	result, err := engine.Run(t.Context(), manifest)
	if err != nil || result.Status != jobs.Partial {
		t.Fatalf("%+v, %v", result, err)
	}
	success, failed := result.Jobs[0], result.Jobs[1]
	if success.Index != 0 || success.ID != "first" || success.Status != jobs.Succeeded || success.Published.WAV != published {
		t.Fatalf("%+v", success)
	}
	if failed.Index != 1 || failed.ID != "second" || failed.Status != jobs.Failed || failed.ErrorCode != jobs.InputNotFound ||
		failed.Requested.WAV != pending || failed.Published != (jobs.Artifacts{}) || failed.Output != pending {
		t.Fatalf("%+v", failed)
	}

	makeWave(t, second, 8000, 1, []float32{.25})
	retry, err := engine.Run(t.Context(), Batch{Jobs: manifest.Jobs[1:]})
	if err != nil || retry.Status != jobs.Succeeded || retry.Jobs[0].Index != 0 || retry.Jobs[0].ID != failed.ID ||
		retry.Jobs[0].Published.WAV != pending {
		t.Fatalf("%+v, %v", retry, err)
	}

	conflict, err := engine.Run(t.Context(), Batch{Jobs: []Job{{ID: "first", Input: second, Output: published}}})
	if err != nil || conflict.Status != jobs.Failed || conflict.Jobs[0].ErrorCode != jobs.OutputExists ||
		conflict.Jobs[0].Published != (jobs.Artifacts{}) {
		t.Fatalf("%+v, %v", conflict, err)
	}
	_, samples := readSamples(t, published)
	if samples[0] != .125 {
		t.Fatal(samples)
	}
}

func TestScopedWAVBatch(t *testing.T) {
	read, output, outside := t.TempDir(), t.TempDir(), t.TempDir()
	source, existing := filepath.Join(read, "tone.wav"), filepath.Join(output, "existing.wav")
	makeWave(t, source, 8000, 1, []float32{.25, .25})
	makeWave(t, filepath.Join(outside, "outside.wav"), 8000, 1, []float32{.5, .5})
	makeWave(t, existing, 8000, 1, []float32{.75, .75})
	inside := filepath.Join(output, "inside")
	if err := os.Mkdir(inside, 0700); err != nil {
		t.Fatal(err)
	}
	for path, target := range map[string]string{
		filepath.Join(output, "alias"):             "inside",
		filepath.Join(output, "outside"):           outside,
		filepath.Join(output, "existing-link.wav"): "existing.wav",
	} {
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	policy, err := filescope.New([]string{read}, []string{output})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Close()

	result, err := NewEngineWithScope(policy).Run(t.Context(), Batch{Jobs: []Job{
		{Input: source, Output: filepath.Join(output, "alias", "allowed.wav")},
		{Input: filepath.Join(outside, "outside.wav"), Output: filepath.Join(output, "denied-read.wav")},
		{Input: source, Output: filepath.Join(read, "denied-write.wav")},
		{Input: source, Output: filepath.Join(output, "outside", "denied-link.wav")},
		{Input: source, Output: existing},
		{Input: source, Output: filepath.Join(output, "existing-link.wav")},
	}})
	if err != nil || result.Jobs[0].Error != "" {
		t.Fatal(result, err)
	}
	for index, expected := range []string{"outside configured roots", "outside configured roots", "filesystem scope", "already exists", "already exists"} {
		if !strings.Contains(result.Jobs[index+1].Error, expected) {
			t.Fatal(index, result)
		}
	}
	if result.Jobs[0].Published.WAV != filepath.Join(output, "alias", "allowed.wav") {
		t.Fatal(result.Jobs[0])
	}
	for _, collision := range result.Jobs[4:] {
		if collision.ErrorCode != jobs.OutputExists || collision.Published != (jobs.Artifacts{}) {
			t.Fatal(collision)
		}
	}
	_, samples := readSamples(t, existing)
	if samples[0] != .75 {
		t.Fatal(samples)
	}
	_, samples = readSamples(t, filepath.Join(inside, "allowed.wav"))
	if samples[0] != .25 {
		t.Fatal(samples)
	}
	for _, path := range []string{filepath.Join(output, "denied-read.wav"), filepath.Join(read, "denied-write.wav"), filepath.Join(outside, "denied-link.wav")} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(path, err)
		}
	}
}

func TestWaveExtensiblePCM(t *testing.T) {
	formatChunk := make([]byte, 8+40)
	copy(formatChunk, "fmt ")
	le.PutUint32(formatChunk[4:], 40)
	format := formatChunk[8:]
	le.PutUint16(format[0:], 0xfffe) // WAVE_FORMAT_EXTENSIBLE
	le.PutUint16(format[2:], 2)      // stereo
	le.PutUint32(format[4:], 48000)
	le.PutUint32(format[8:], 48000*4)
	le.PutUint16(format[12:], 4) // bytes per frame
	le.PutUint16(format[14:], 16)
	le.PutUint16(format[16:], 22)                                                         // extension size
	le.PutUint16(format[18:], 16)                                                         // valid bits per sample
	le.PutUint32(format[20:], 3)                                                          // front left and front right speakers
	copy(format[24:], "\x01\x00\x00\x00\x00\x00\x10\x00\x80\x00\x00\xaa\x00\x38\x9b\x71") // PCM subformat GUID
	dataChunk := []byte("data\x04\x00\x00\x00\x00\x80\x00\x40")

	read := func(chunks ...[]byte) (wave, error) {
		data := []byte("RIFF\x00\x00\x00\x00WAVE")
		for _, chunk := range chunks {
			data = append(data, chunk...)
		}
		le.PutUint32(data[4:], uint32(len(data)-8))
		return readWave(bytes.NewReader(data), int64(len(data)))
	}
	w, err := read(formatChunk, dataChunk)
	if err != nil {
		t.Fatal(err)
	}
	if w.format != 1 || w.channels != 2 || w.rate != 48000 || w.bits != 16 || w.frames() != 1 {
		t.Fatalf("unexpected WAVE format: %+v", w)
	}

	shortFormat := bytes.Clone(formatChunk[:8+16])
	le.PutUint32(shortFormat[4:], 16)
	badGUID := bytes.Clone(formatChunk)
	badGUID[len(badGUID)-1] ^= 1
	badAlignment := bytes.Clone(formatChunk)
	le.PutUint16(badAlignment[8+12:], 2)
	partialFrame := bytes.Clone(dataChunk[:8+2])
	le.PutUint32(partialFrame[4:], 2)

	for _, tc := range []struct {
		name   string
		chunks [][]byte
		want   string
	}{
		{"short extensible format", [][]byte{shortFormat, dataChunk}, "truncated WAVE extensible format"},
		{"invalid subformat GUID", [][]byte{badGUID, dataChunk}, "unsupported WAVE extensible format"},
		{"invalid block alignment", [][]byte{badAlignment, dataChunk}, "invalid WAVE block alignment"},
		{"duplicate format", [][]byte{formatChunk, formatChunk, dataChunk}, "multiple WAVE format chunks"},
		{"duplicate data", [][]byte{formatChunk, dataChunk, dataChunk}, "multiple WAVE data chunks"},
		{"missing data", [][]byte{formatChunk}, "no usable audio data"},
		{"truncated chunk header", [][]byte{formatChunk, dataChunk[:4]}, "truncated WAVE chunk header"},
		{"truncated data chunk", [][]byte{formatChunk, dataChunk[:8]}, "truncated WAVE chunk"},
		{"incomplete frame", [][]byte{formatChunk, partialFrame}, "incomplete frame"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := read(tc.chunks...); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("readWave error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestFrameRangeBoundaries(t *testing.T) {
	const rate = 8000
	const duration = 4.0 / rate
	// Four stereo float32 frames. Frame bounds count samples per channel.
	w := wave{channels: 2, rate: rate, bits: 32, dataSize: 4 * 2 * 4}
	for _, tc := range []struct {
		name               string
		start, end         *float64
		wantStart, wantEnd int64
		wantError          string
	}{
		{"explicit full duration", ptr(0.0), ptr(duration), 0, 4, ""},
		{"last frame", ptr(3.0 / rate), ptr(duration), 3, 4, ""},
		{"half-frame rounding", ptr(0.5 / rate), ptr(1.5 / rate), 1, 2, ""},
		{"bounds round to the same frame", ptr(0.6 / rate), ptr(1.4 / rate), 0, 0, "at least one frame"},
		{"start at duration", ptr(duration), nil, 0, 0, "at least one frame"},
		{"end at zero", nil, ptr(0.0), 0, 0, "at least one frame"},
		{"start after end", ptr(2.0 / rate), ptr(1.0 / rate), 0, 0, "at least one frame"},
		{"end just beyond duration", nil, ptr(math.Nextafter(duration, math.Inf(1))), 0, 0, "within the input"},
		{"start below zero", ptr(-1.0 / rate), nil, 0, 0, "within the input"},
		{"NaN start", ptr(math.NaN()), nil, 0, 0, "within the input"},
		{"infinite end", nil, ptr(math.Inf(1)), 0, 0, "within the input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, end, err := frameRange(w, Job{StartSeconds: tc.start, EndSeconds: tc.end})
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("frameRange error = %v, want %q", err, tc.wantError)
				}
				return
			}
			if err != nil || start != tc.wantStart || end != tc.wantEnd {
				t.Fatalf("frameRange = (%d, %d, %v), want (%d, %d, nil)", start, end, err, tc.wantStart, tc.wantEnd)
			}
		})
	}
}

func TestWriteWaveHeaderRIFFSizeLimit(t *testing.T) {
	const (
		channels      = 2
		bytesPerFrame = channels * 4
		// The RIFF size includes the 48 header bytes after its size field.
		maxFrames = (math.MaxUint32 - 48) / bytesPerFrame
	)
	var header bytes.Buffer
	if err := writeWaveHeader(&header, wave{channels: channels, rate: 48000}, maxFrames); err != nil {
		t.Fatal(err)
	}
	data := header.Bytes()
	if header.Len() != 56 {
		t.Fatalf("header size = %d, want 56", header.Len())
	}
	if got := le.Uint32(data[4:8]); got != maxFrames*bytesPerFrame+48 {
		t.Errorf("RIFF size = %d, want %d", got, maxFrames*bytesPerFrame+48)
	}
	if got := le.Uint32(data[44:48]); got != maxFrames {
		t.Errorf("fact sample count = %d, want %d", got, maxFrames)
	}
	if got := le.Uint32(data[52:56]); got != maxFrames*bytesPerFrame {
		t.Errorf("data size = %d, want %d", got, maxFrames*bytesPerFrame)
	}

	header.Reset()
	err := writeWaveHeader(&header, wave{channels: channels, rate: 48000}, maxFrames+1)
	if err == nil || !strings.Contains(err.Error(), "too large for a RIFF/WAVE file") || header.Len() != 0 {
		t.Fatalf("oversized header wrote %d bytes with error %v", header.Len(), err)
	}
}
