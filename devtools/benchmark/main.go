// Command benchmark compares the startup time and idle memory of two MCP executables.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type measurement struct {
	startupMS float64
	idleMiB   float64
	listMiB   float64
}

func main() {
	previous := flag.String("python-exe", "", "path to the historical Python executable")
	current := flag.String("go-exe", "", "path to the Go executable")
	runs := flag.Int("runs", 15, "number of measured runs per executable")
	flag.Parse()
	if *previous == "" || *current == "" || *runs < 2 || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := compare(*previous, *current, *runs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func compare(previous, current string, runs int) error {
	names := []string{"Python", "Go"}
	executables := []string{previous, current}
	measurements := make([][]measurement, len(executables))
	for i, executable := range executables {
		if _, err := sample(executable); err != nil {
			return fmt.Errorf("%s warmup: %w", names[i], err)
		}
	}
	for run := 0; run < runs; run++ {
		for index := range executables {
			i := (index + run) % len(executables)
			result, err := sample(executables[i])
			if err != nil {
				return fmt.Errorf("%s run %d: %w", names[i], run+1, err)
			}
			measurements[i] = append(measurements[i], result)
		}
	}
	for i, samples := range measurements {
		startup, idle, list := make([]float64, runs), make([]float64, runs), make([]float64, runs)
		for index, result := range samples {
			startup[index], idle[index], list[index] = result.startupMS, result.idleMiB, result.listMiB
		}
		fmt.Printf("%s: %.1f ms startup, %.1f MiB idle RSS, %.1f MiB RSS after tools/list (%d runs)\n",
			names[i], median(startup), median(idle), median(list), runs)
	}
	return nil
}

func sample(executable string) (_ measurement, err error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var command *exec.Cmd
	if filepath.Base(executable) == "audacity-cli" {
		peer := filepath.Join(filepath.Dir(executable), "audacity-mcp")
		if strings.ContainsRune(executable, os.PathSeparator) {
			peer, err = filepath.Abs(peer)
			if err != nil {
				return measurement{}, err
			}
		}
		command = exec.CommandContext(ctx, peer)
	} else {
		command = exec.CommandContext(ctx, executable, "serve")
	}
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGTERM) }
	command.WaitDelay = 5 * time.Second
	var diagnostics bytes.Buffer
	command.Stderr = &diagnostics
	input, err := command.StdinPipe()
	if err != nil {
		return measurement{}, err
	}
	defer input.Close()
	output, writer, err := os.Pipe()
	if err != nil {
		return measurement{}, err
	}
	defer output.Close()
	defer writer.Close()
	command.Stdout = writer

	start := time.Now()
	if err := command.Start(); err != nil {
		return measurement{}, err
	}
	defer func() {
		cancel()
		_ = command.Wait()
		if err != nil && diagnostics.Len() > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(diagnostics.String()))
		}
	}()
	_ = writer.Close()

	encoder := json.NewEncoder(input)
	lines := bufio.NewReader(output)
	request := func(id int, method string, params any, result any) error {
		if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			return err
		}
		if err := output.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
			return err
		}
		for {
			line, err := lines.ReadBytes('\n')
			if err != nil {
				return fmt.Errorf("%s: %w", method, err)
			}
			var response struct {
				ID     int             `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if err := json.Unmarshal(line, &response); err != nil {
				return fmt.Errorf("%s: %w", method, err)
			}
			if response.ID != id {
				continue
			}
			if len(response.Error) != 0 {
				return fmt.Errorf("%s: %s", method, response.Error)
			}
			return json.Unmarshal(response.Result, result)
		}
	}
	if err := request(1, "initialize", map[string]any{
		"protocolVersion": "2025-11-25",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "startup-benchmark", "version": "1"},
	}, &struct{}{}); err != nil {
		return measurement{}, err
	}
	startup := float64(time.Since(start)) / float64(time.Millisecond)
	if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		return measurement{}, err
	}
	time.Sleep(100 * time.Millisecond)
	idle, err := rss(command.Process.Pid)
	if err != nil {
		return measurement{}, err
	}
	var listed struct{ Tools []json.RawMessage }
	if err := request(2, "tools/list", struct{}{}, &listed); err != nil {
		return measurement{}, err
	}
	if len(listed.Tools) == 0 {
		return measurement{}, fmt.Errorf("MCP server advertised no tools")
	}
	time.Sleep(100 * time.Millisecond)
	after, err := rss(command.Process.Pid)
	return measurement{startup, idle, after}, err
}

func rss(pid int) (float64, error) {
	output, err := exec.Command("/bin/ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0, err
	}
	kib, err := strconv.Atoi(strings.TrimSpace(string(output)))
	return float64(kib) / 1024, err
}

func median(values []float64) float64 {
	slices.Sort(values)
	middle := len(values) / 2
	if len(values)%2 == 0 {
		return (values[middle-1] + values[middle]) / 2
	}
	return values[middle]
}
