package projects

import (
	"bytes"
	"context"
	"strconv"
	"strings"

	"github.com/asari194617/audacity-tools/internal/progress"
)

// exportProgress consumes optional worker stdout records. Bound the buffer
// even if another worker or a library writes an oversized line.
type exportProgress struct {
	ctx  context.Context
	line [64]byte
	size int
	last int
	skip bool
}

func (writer *exportProgress) Write(data []byte) (int, error) {
	size := len(data)
	for len(data) > 0 {
		part, rest, newline := bytes.Cut(data, []byte("\n"))
		if !writer.skip {
			if writer.size+len(part) > len(writer.line) {
				writer.skip = true
			} else {
				writer.size += copy(writer.line[writer.size:], part)
			}
		}
		if newline {
			if !writer.skip {
				writer.report(string(writer.line[:writer.size]))
			}
			writer.size, writer.skip = 0, false
		}
		data = rest
	}
	return size, nil
}

func (writer *exportProgress) report(line string) {
	value, ok := strings.CutPrefix(line, "audacity-export-progress ")
	if !ok {
		return
	}
	percent, err := strconv.Atoi(value)
	if err == nil && percent > writer.last && percent <= 100 {
		writer.last = percent
		progress.Report(writer.ctx, progress.ExportingWAV, percent)
	}
}
