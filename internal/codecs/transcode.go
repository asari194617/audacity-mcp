package codecs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

// The WAV engine uses RIFF sizes with 32-bit length fields. Treat reaching the
// decoder's limit as an error, rather than publishing a truncated decode.
const maxDecodedBytes = int64(math.MaxUint32)

// Decode creates a private float32 WAV at destination. The caller owns the
// descriptor opened through filescope and the private destination directory.
// FFmpeg receives the descriptor, never an unchecked caller path or URL.
func Decode(ctx context.Context, input *os.File, filename, destination string) error {
	specs := inputSpecifications(filename)
	if len(specs) == 0 {
		return jobs.WithCode(jobs.InvalidJob, errors.New("unsupported compressed input extension"))
	}
	i := scanInventory(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	var decoders []string
	for _, spec := range specs {
		if spec.available(i).Decode {
			for _, decoder := range spec.decoders {
				if i.decoders[decoder] {
					decoders = append(decoders, decoder)
				}
			}
		}
	}
	if len(decoders) == 0 {
		return unavailable(specs[0].available(i))
	}
	args := inputArgs(specs[0].demuxer, strings.Join(decoders, ","))
	args = append(args, "-c:a", "pcm_f32le", "-fs", strconv.FormatInt(maxDecodedBytes, 10), "-f", "wav", destination)
	if err := runFFmpeg(ctx, i.path, input, args); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return jobs.WithCode(jobs.Code("invalid_audio"), fmt.Errorf("cannot decode %s audio; the input may be malformed or use an unsupported codec", specs[0].name))
	}
	info, err := os.Stat(destination)
	if err != nil || info.Size() <= 44 || info.Size() >= maxDecodedBytes {
		return jobs.WithCode(jobs.Code("invalid_audio"), errors.New("decoded audio is empty or exceeds the RIFF/WAVE size limit"))
	}
	return nil
}

// EncodeOptions contains codec-specific output choices. Zero values use the
// encoder's default settings. Quality is the codec's native quality scale.
type EncodeOptions struct {
	BitrateKbps int
	Quality     *float64
	Tags        map[string]string
}

func (o EncodeOptions) arguments(spec specification, encoder string) ([]string, error) {
	var args []string
	if o.BitrateKbps < 0 || o.BitrateKbps > 1024 || (o.Quality != nil && o.BitrateKbps != 0) {
		return nil, errors.New("set a bitrate of 1–1024 kbps or quality, but not both")
	}
	if spec.codec == "flac" && (o.BitrateKbps != 0 || o.Quality != nil) {
		return nil, errors.New("FLAC does not support bitrate or quality controls")
	}
	if o.BitrateKbps > 0 {
		args = append(args, "-b:a", strconv.Itoa(o.BitrateKbps)+"k")
	}
	if o.Quality != nil {
		q := *o.Quality
		valid := !math.IsNaN(q) && !math.IsInf(q, 0)
		switch spec.codec {
		case "mp3":
			valid = valid && q >= 0 && q <= 9
		case "vorbis":
			valid = valid && q >= -1 && q <= 10
		case "aac":
			valid = valid && q >= 0.1 && q <= 5
		default:
			valid = false
		}
		if !valid {
			return nil, errors.New("quality is unavailable for this codec or outside its supported range")
		}
		args = append(args, "-q:a", strconv.FormatFloat(q, 'g', -1, 64))
	}
	if encoder == "vorbis" || encoder == "opus" {
		args = append(args, "-strict", "experimental")
	}
	if spec.codec == "flac" {
		// Preserve integer audio to the extent FLAC supports it. Float32
		// intermediate samples are quantized by FFmpeg to signed PCM24.
		args = append(args, "-sample_fmt", "s32", "-bits_per_raw_sample", "24")
	}
	if len(o.Tags) != 0 && spec.muxer == "adts" {
		return nil, errors.New("ADTS AAC does not support metadata tags; use M4A")
	}
	if len(o.Tags) != 0 && spec.muxer == "ipod" {
		args = append(args, "-movflags", "use_metadata_tags")
	}
	keys := make([]string, 0, len(o.Tags))
	for key, value := range o.Tags {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, '\x00') {
			return nil, errors.New("metadata keys must be nonempty and contain no equals sign or NUL; values must not contain NUL")
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		args = append(args, "-metadata", key+"="+o.Tags[key])
	}
	return args, nil
}

// ValidateOutputOptions checks codec-specific choices and the installed encoder,
// without rendering or staging an output.
func ValidateOutputOptions(ctx context.Context, filename string, options EncodeOptions) error {
	spec, ok := outputSpecification(filename)
	if !ok {
		return jobs.WithCode(jobs.InvalidJob, errors.New("unsupported compressed output extension"))
	}
	format := spec.available(scanInventory(ctx))
	if err := ctx.Err(); err != nil {
		return err
	}
	if !format.Encode {
		return unavailable(format)
	}
	if _, err := options.arguments(spec, format.Encoder); err != nil {
		return jobs.WithCode(jobs.InvalidJob, err)
	}
	return nil
}

// Encode consumes a seekable private WAV and writes an encoded artifact to
// the caller's staging writer. No public destination is given to FFmpeg.
func Encode(ctx context.Context, input *os.File, filename string, out io.Writer, options EncodeOptions) error {
	spec, ok := outputSpecification(filename)
	if !ok {
		return jobs.WithCode(jobs.InvalidJob, errors.New("unsupported compressed output extension"))
	}
	i := scanInventory(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	format := spec.available(i)
	if !format.Encode {
		return unavailable(format)
	}
	codecArgs, err := options.arguments(spec, format.Encoder)
	if err != nil {
		return jobs.WithCode(jobs.InvalidJob, err)
	}
	scratch, err := os.MkdirTemp("", "audacity-codec-")
	if err != nil {
		return errors.New("cannot create private codec staging directory")
	}
	defer os.RemoveAll(scratch)
	target := filepath.Join(scratch, "encoded"+strings.ToLower(filepath.Ext(filename)))
	args := append(inputArgs("wav", "pcm_s16le,pcm_s24le,pcm_s32le,pcm_f32le"), "-c:a", format.Encoder)
	args = append(args, codecArgs...)
	args = append(args, "-f", spec.muxer, target)
	if err := runFFmpeg(ctx, i.path, input, args); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("cannot encode %s audio with the installed FFmpeg encoder (%s); check sample rate, channels and codec parameters", spec.name, format.Encoder)
	}
	file, err := os.Open(target)
	if err != nil {
		return errors.New("cannot open private encoded audio")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() == 0 {
		return errors.New("encoder did not produce an audio file")
	}
	return copyEncoded(ctx, out, file)
}

// Only specific audio demuxers and codecs can run; external protocols and
// QuickTime external track references are disabled. /dev/fd/3 is a seekable
// duplicate of the already-authorized descriptor on macOS and Linux.
func inputArgs(demuxer, decoders string) []string {
	args := []string{"-nostdin", "-hide_banner", "-v", "error", "-xerror", "-n",
		"-protocol_whitelist", "file", "-f", demuxer, "-codec_whitelist", decoders,
		"-err_detect", "explode", "-threads", "1"}
	if demuxer == "mov" {
		args = append(args, "-enable_drefs", "0", "-use_absolute_path", "0")
	}
	return append(args, "-i", "/dev/fd/3", "-map", "0:a:0", "-vn", "-sn", "-dn",
		"-map_metadata", "-1", "-map_chapters", "-1", "-threads", "1", "-filter_threads", "1")
}

func runFFmpeg(ctx context.Context, path string, input *os.File, args []string) error {
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.ExtraFiles = []*os.File{input}
	// Codec diagnostics can contain private filenames or untrusted tags.
	// Report our own structured diagnostics instead.
	return cmd.Run()
}

func copyEncoded(ctx context.Context, dst io.Writer, source io.Reader) error {
	buffer := make([]byte, 128*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := source.Read(buffer)
		if n > 0 {
			written, err := dst.Write(buffer[:n])
			if err != nil {
				return err
			}
			if written != n {
				return io.ErrShortWrite
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}
