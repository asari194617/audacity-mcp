package plugins

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

const (
	AudioUnitWorkerCommand = "__audio-unit-worker"
	maxAUWorkerFrame       = 1 << 20
	maxAUBlockSamples      = 4096 * 2
)

type audioUnitWorkerRequest struct {
	Operation    string  `json:"operation"`
	Manufacturer string  `json:"manufacturer,omitempty"`
	Subtype      string  `json:"subtype,omitempty"`
	Rate         int     `json:"rate,omitempty"`
	Channels     int     `json:"channels,omitempty"`
	ParameterID  uint32  `json:"parameter_id,omitempty"`
	Value        float32 `json:"value,omitempty"`
	Preset       int32   `json:"preset,omitempty"`
	Samples      []byte  `json:"samples,omitempty"`
}

type audioUnitWorkerResponse struct {
	Code       jobs.Code            `json:"error_code,omitempty"`
	Message    string               `json:"error,omitempty"`
	Parameters []AudioUnitParameter `json:"parameters,omitempty"`
	Presets    []AudioUnitPreset    `json:"presets,omitempty"`
	Samples    []byte               `json:"samples,omitempty"`
}

func writeAudioUnitFrame(w io.Writer, frame any) error {
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	if len(data) > maxAUWorkerFrame {
		return errors.New("Audio Unit worker request or response exceeds the frame limit")
	}
	var header [4]byte
	binary.LittleEndian.PutUint32(header[:], uint32(len(data)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func readAudioUnitFrame(r io.Reader, frame any) error {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	size := binary.LittleEndian.Uint32(header[:])
	if size == 0 || size > maxAUWorkerFrame {
		return errors.New("invalid Audio Unit worker frame size")
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return err
	}
	return json.Unmarshal(data, frame)
}

func encodeAUSamples(samples []float32) []byte {
	data := make([]byte, len(samples)*4)
	for i, sample := range samples {
		binary.LittleEndian.PutUint32(data[i*4:], math.Float32bits(sample))
	}
	return data
}

func decodeAUSamples(data []byte, samples []float32) error {
	if len(data) != len(samples)*4 || len(samples) == 0 || len(samples) > maxAUBlockSamples {
		return errors.New("invalid Audio Unit worker sample block size")
	}
	for i := range samples {
		value := math.Float32frombits(binary.LittleEndian.Uint32(data[i*4:]))
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return errors.New("Audio Unit worker sample block contains non-finite audio")
		}
		samples[i] = value
	}
	return nil
}

// RunAudioUnitWorker is the internal child entrypoint. Audio and typed settings
// travel on dedicated descriptors; arbitrary plug-in stdout cannot disrupt the
// protocol. The process never receives input or output file paths.
func RunAudioUnitWorker() int {
	in := os.NewFile(3, "audio-unit-request")
	out := os.NewFile(4, "audio-unit-response")
	if in == nil || out == nil {
		return 2
	}
	defer in.Close()
	defer out.Close()
	if err := serveAudioUnitWorker(in, out, openNativeAudioUnit); err != nil {
		return 1
	}
	return 0
}

type audioUnitFactory func(string, string, int, int) (AudioUnit, error)

func serveAudioUnitWorker(in io.Reader, out io.Writer, factory audioUnitFactory) error {
	var request audioUnitWorkerRequest
	if err := readAudioUnitFrame(in, &request); err != nil {
		return err
	}
	if request.Operation != "open" {
		return errors.New("Audio Unit worker expected an open request")
	}
	host, err := factory(request.Manufacturer, request.Subtype, request.Rate, request.Channels)
	if host == nil && err == nil {
		err = errors.New("Audio Unit worker did not initialize an effect")
	}
	if err := writeAudioUnitFrame(out, audioUnitReply(audioUnitWorkerResponse{}, err)); err != nil {
		if host != nil {
			host.Close()
		}
		return err
	}
	if err != nil {
		return err
	}
	defer host.Close()
	for {
		request = audioUnitWorkerRequest{}
		if err := readAudioUnitFrame(in, &request); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		response, err := handleAudioUnitRequest(host, request)
		if err := writeAudioUnitFrame(out, audioUnitReply(response, err)); err != nil {
			return err
		}
	}
}

func audioUnitReply(response audioUnitWorkerResponse, err error) audioUnitWorkerResponse {
	if err != nil {
		failure := jobs.NewOutcome(err)
		response.Code, response.Message = failure.ErrorCode, failure.Error
	}
	return response
}

func handleAudioUnitRequest(host AudioUnit, request audioUnitWorkerRequest) (audioUnitWorkerResponse, error) {
	var response audioUnitWorkerResponse
	switch request.Operation {
	case "parameters":
		parameters, err := host.parameters()
		response.Parameters = parameters
		return response, err
	case "presets":
		presets, err := host.presets()
		response.Presets = presets
		return response, err
	case "set_parameter":
		return response, host.setParameter(request.ParameterID, request.Value)
	case "set_preset":
		return response, host.setPreset(request.Preset)
	case "process":
		if len(request.Samples)%4 != 0 || len(request.Samples) > maxAUBlockSamples*4 {
			return response, errors.New("invalid Audio Unit worker block length")
		}
		samples := make([]float32, len(request.Samples)/4)
		if err := decodeAUSamples(request.Samples, samples); err != nil {
			return response, err
		}
		if err := host.Process(samples); err != nil {
			return response, err
		}
		response.Samples = encodeAUSamples(samples)
		return response, nil
	default:
		return response, errors.New("unknown Audio Unit worker operation")
	}
}
