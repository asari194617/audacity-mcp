package testworkflow

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const requestTimeout = 10 * time.Second

type MCPClient struct {
	process   *exec.Cmd
	input     io.WriteCloser
	encoder   *json.Encoder
	responses <-chan responseLine
	stop      chan struct{}
	nextID    int
	timeout   time.Duration
}

type responseLine struct {
	data []byte
	err  error
}

type requestOptions struct {
	notification  bool
	errorCode     *int
	progressToken any
	onProgress    func(map[string]any)
	timeout       time.Duration
}

type RequestOption func(*requestOptions)

func Notify() RequestOption {
	return func(o *requestOptions) { o.notification = true }
}

func ExpectCode(code int) RequestOption {
	return func(o *requestOptions) { o.errorCode = &code }
}

func ProgressToken(token any) RequestOption {
	return func(o *requestOptions) { o.progressToken = token }
}

func OnProgress(callback func(map[string]any)) RequestOption {
	return func(o *requestOptions) { o.onProgress = callback }
}

func Timeout(timeout time.Duration) RequestOption {
	return func(o *requestOptions) { o.timeout = timeout }
}

func MCPCommand(cli string, flags ...string) *exec.Cmd {
	if filepath.Base(cli) == "audacity-cli" {
		return exec.Command(filepath.Join(filepath.Dir(cli), "audacity-mcp"), flags...)
	}
	return exec.Command(cli, append([]string{"serve"}, flags...)...)
}

func StartMCP(cli string, env []string, name string, flags ...string) (*MCPClient, error) {
	return StartMCPWithTimeout(cli, env, name, requestTimeout, flags...)
}

func StartMCPWithTimeout(cli string, env []string, name string, timeout time.Duration, flags ...string) (*MCPClient, error) {
	command := MCPCommand(cli, flags...)
	command.Env = env
	command.Stderr = os.Stderr
	input, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := command.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, err
	}
	if err := command.Start(); err != nil {
		input.Close()
		output.Close()
		return nil, fmt.Errorf("start MCP %v: %w", command.Args, err)
	}
	responses := make(chan responseLine, 8)
	client := &MCPClient{
		process: command, input: input, encoder: json.NewEncoder(input),
		responses: responses, stop: make(chan struct{}), timeout: timeout,
	}
	go readResponses(output, responses, client.stop)
	result, err := client.Send("initialize", map[string]any{
		"protocolVersion": "2025-11-25",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": name, "version": "1"},
	})
	if err == nil {
		capabilities, _ := result["capabilities"].(map[string]any)
		if _, ok := capabilities["tools"]; result["protocolVersion"] != "2025-11-25" || !ok {
			err = fmt.Errorf("unexpected MCP initialize response: %v", result)
		}
	}
	if err == nil {
		_, err = client.Send("notifications/initialized", nil, Notify())
	}
	if err != nil {
		return nil, errors.Join(err, client.Close())
	}
	return client, nil
}

func readResponses(output io.Reader, responses chan<- responseLine, stop <-chan struct{}) {
	defer close(responses)
	reader := bufio.NewReader(output)
	for {
		line, err := reader.ReadBytes('\n')
		select {
		case responses <- responseLine{line, err}:
		case <-stop:
			return
		}
		if err != nil {
			return
		}
	}
}

func (c *MCPClient) Close() error {
	c.input.Close()
	close(c.stop)
	wait := make(chan error, 1)
	go func() { wait <- c.process.Wait() }()
	timer := time.NewTimer(requestTimeout)
	defer timer.Stop()
	select {
	case err := <-wait:
		if err != nil {
			return fmt.Errorf("MCP process exit: %w", err)
		}
		return nil
	case <-timer.C:
		c.process.Process.Kill()
		<-wait
		return errors.New("timeout waiting for MCP process to exit")
	}
}

func (c *MCPClient) Send(method string, params any, options ...RequestOption) (map[string]any, error) {
	return c.send(method, params, c.applyOptions(options))
}

func (c *MCPClient) Call(name string, args any, options ...RequestOption) (map[string]any, error) {
	opts := c.applyOptions(options)
	if args == nil {
		args = map[string]any{}
	}
	params := map[string]any{"name": name, "arguments": args}
	if opts.progressToken != nil {
		params["_meta"] = map[string]any{"progressToken": opts.progressToken}
	}
	return c.send("tools/call", params, opts)
}

func (c *MCPClient) applyOptions(options []RequestOption) requestOptions {
	opts := requestOptions{timeout: c.timeout}
	for _, setOption := range options {
		setOption(&opts)
	}
	return opts
}

func (c *MCPClient) send(method string, params any, opts requestOptions) (map[string]any, error) {
	request := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		request["params"] = params
	}
	if !opts.notification {
		c.nextID++
		request["id"] = c.nextID
	}
	if err := c.encoder.Encode(request); err != nil {
		return nil, fmt.Errorf("write MCP request %q: %w", method, err)
	}
	if opts.notification {
		return nil, nil
	}

	timer := time.NewTimer(opts.timeout)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			return nil, fmt.Errorf("timeout waiting for MCP response to %v", request)
		case line, ok := <-c.responses:
			if !ok {
				return nil, fmt.Errorf("MCP closed stdout awaiting %v", request)
			}
			if line.err != nil {
				return nil, fmt.Errorf("read MCP response to %v: %w", request, line.err)
			}
			var response struct {
				JSONRPC string
				ID      int
				Method  string
				Params  map[string]any
				Result  map[string]any
				Error   map[string]any
			}
			if err := json.Unmarshal(line.data, &response); err != nil || response.JSONRPC != "2.0" {
				return nil, fmt.Errorf("invalid MCP response to %v: %q", request, line.data)
			}
			if response.Method == "notifications/progress" && opts.onProgress != nil {
				opts.onProgress(response.Params)
				continue
			}
			if response.Method != "" || response.ID != c.nextID {
				return nil, fmt.Errorf("unexpected MCP response to %v: %s", request, line.data)
			}
			if opts.errorCode != nil && response.Error["code"] == float64(*opts.errorCode) {
				return response.Error, nil
			}
			if opts.errorCode == nil && response.Error == nil && response.Result != nil {
				return response.Result, nil
			}
			return nil, fmt.Errorf("MCP response to %v did not match the expectation: %s", request, line.data)
		}
	}
}
