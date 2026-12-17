package projects

import (
	"bytes"
	"fmt"
	"os"
)

const workerLogLimit = 8 << 10

type cappedBuffer struct {
	buffer    bytes.Buffer
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	available := min(len(p), workerLogLimit-b.buffer.Len())
	_, _ = b.buffer.Write(p[:available])
	b.truncated = b.truncated || available < len(p)
	return len(p), nil
}

// Write only to an operator-supplied directory. Logs are diagnostic data and
// may include private paths, project names, and terminal control sequences.
func writeWorkerLog(dir, operation string, cause error, stdout, stderr *cappedBuffer) {
	if dir == "" {
		return
	}
	file, err := os.CreateTemp(dir, "audacity-project-worker-*.log")
	if err != nil {
		return
	}
	defer file.Close()
	detail := cause.Error()
	if len(detail) > workerLogLimit {
		detail = detail[:workerLogLimit] + " [truncated]"
	}
	fmt.Fprintf(file, "%s: %q\n", operation, detail)
	for _, stream := range []struct {
		name string
		log  *cappedBuffer
	}{{"stdout", stdout}, {"stderr", stderr}} {
		fmt.Fprintf(file, "\n--- %s ---\n", stream.name)
		_, _ = file.Write(stream.log.buffer.Bytes())
		if stream.log.truncated {
			fmt.Fprintln(file, "\n[truncated]")
		}
	}
}
