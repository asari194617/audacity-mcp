//go:build darwin

package plugins

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/asari194617/audacity-tools/internal/jobs"
)

const audioUnitOperationTimeout = audioUnitOperationTimeoutMS * time.Millisecond

type isolatedAudioUnit struct {
	ctx       context.Context
	command   *exec.Cmd
	input     *os.File
	output    *os.File
	timeout   time.Duration
	closeOnce sync.Once
}

func newIsolatedAudioUnit(ctx context.Context, manufacturer, subtype string, rate, channels int) (AudioUnit, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, jobs.WithCode(AudioUnitUnavailable, errors.New("cannot locate the Audio Unit worker executable"))
	}
	command := exec.Command(executable, AudioUnitWorkerCommand)
	return startAudioUnitWorker(ctx, command, audioUnitOperationTimeout, audioUnitWorkerRequest{
		Operation: "open", Manufacturer: manufacturer, Subtype: subtype, Rate: rate, Channels: channels,
	})
}

func startAudioUnitWorker(ctx context.Context, command *exec.Cmd, timeout time.Duration, request audioUnitWorkerRequest) (*isolatedAudioUnit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	workerIn, parentOut, err := os.Pipe()
	if err != nil {
		return nil, jobs.WithCode(AudioUnitUnavailable, errors.New("cannot create Audio Unit worker request pipe"))
	}
	defer workerIn.Close()
	parentIn, workerOut, err := os.Pipe()
	if err != nil {
		parentOut.Close()
		return nil, jobs.WithCode(AudioUnitUnavailable, errors.New("cannot create Audio Unit worker response pipe"))
	}
	defer workerOut.Close()
	command.ExtraFiles = []*os.File{workerIn, workerOut}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		parentOut.Close()
		parentIn.Close()
		return nil, jobs.WithCode(AudioUnitUnavailable, errors.New("cannot launch the isolated Audio Unit worker"))
	}
	// Release the parent's copies immediately; child failure must unblock reads.
	workerIn.Close()
	workerOut.Close()
	host := &isolatedAudioUnit{ctx: ctx, command: command, input: parentOut, output: parentIn, timeout: timeout}
	if _, err := host.exchange(request); err != nil {
		host.Close()
		return nil, err
	}
	return host, nil
}

func (host *isolatedAudioUnit) Close() {
	host.closeOnce.Do(func() {
		// Kill the process group: a plug-in may hang during initialization or
		// destruction, or spawn descendants that retain protocol descriptors.
		_ = syscall.Kill(-host.command.Process.Pid, syscall.SIGKILL)
		host.input.Close()
		host.output.Close()
		_ = host.command.Wait()
	})
}

func (host *isolatedAudioUnit) exchange(request audioUnitWorkerRequest) (audioUnitWorkerResponse, error) {
	ctx, cancel := context.WithTimeout(host.ctx, host.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		host.Close()
		return audioUnitWorkerResponse{}, err
	}
	type exchangeResult struct {
		response audioUnitWorkerResponse
		err      error
	}
	ready := make(chan exchangeResult, 1)
	go func() {
		var response audioUnitWorkerResponse
		err := writeAudioUnitFrame(host.input, request)
		if err == nil {
			err = readAudioUnitFrame(host.output, &response)
		}
		ready <- exchangeResult{response, err}
	}()
	select {
	case result := <-ready:
		if err := host.ctx.Err(); err != nil {
			host.Close()
			return audioUnitWorkerResponse{}, err
		}
		if result.err != nil {
			host.Close()
			return audioUnitWorkerResponse{}, jobs.WithCode(AudioUnitUnavailable, errors.New("the isolated Audio Unit worker exited or returned invalid data"))
		}
		if result.response.Code != "" {
			return audioUnitWorkerResponse{}, jobs.WithCode(result.response.Code, errors.New(result.response.Message))
		}
		return result.response, nil
	case <-ctx.Done():
		host.Close()
		if err := host.ctx.Err(); err != nil {
			return audioUnitWorkerResponse{}, err
		}
		return audioUnitWorkerResponse{}, jobs.WithCode(AudioUnitUnavailable, errors.New("the isolated Audio Unit worker timed out"))
	}
}

func (host *isolatedAudioUnit) parameters() ([]AudioUnitParameter, error) {
	response, err := host.exchange(audioUnitWorkerRequest{Operation: "parameters"})
	if response.Parameters == nil {
		response.Parameters = []AudioUnitParameter{}
	}
	return response.Parameters, err
}

func (host *isolatedAudioUnit) presets() ([]AudioUnitPreset, error) {
	response, err := host.exchange(audioUnitWorkerRequest{Operation: "presets"})
	if response.Presets == nil {
		response.Presets = []AudioUnitPreset{}
	}
	return response.Presets, err
}

func (host *isolatedAudioUnit) setParameter(id uint32, value float32) error {
	_, err := host.exchange(audioUnitWorkerRequest{Operation: "set_parameter", ParameterID: id, Value: value})
	return err
}

func (host *isolatedAudioUnit) setPreset(number int32) error {
	_, err := host.exchange(audioUnitWorkerRequest{Operation: "set_preset", Preset: number})
	return err
}

func (host *isolatedAudioUnit) Process(samples []float32) error {
	if len(samples) == 0 || len(samples) > maxAUBlockSamples {
		return jobs.WithCode(jobs.ProcessingFailed, errors.New("invalid Audio Unit worker render block"))
	}
	response, err := host.exchange(audioUnitWorkerRequest{Operation: "process", Samples: encodeAUSamples(samples)})
	if err != nil {
		return err
	}
	if err := decodeAUSamples(response.Samples, samples); err != nil {
		host.Close()
		return jobs.WithCode(jobs.ProcessingFailed, err)
	}
	return nil
}
