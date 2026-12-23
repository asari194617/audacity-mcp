package projects

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/asari194617/audacity-tools/internal/progress"
)

func TestExportProgressRecords(t *testing.T) {
	var updates []progress.Update
	ctx := progress.WithReporter(t.Context(), func(update progress.Update) {
		updates = append(updates, update)
	})
	writer := &exportProgress{ctx: progress.ForJob(ctx, 2)}
	for _, chunk := range []string{
		"unrelated worker output\naudacity-export-pro",
		"gress 25\naudacity-export-progress 25\naudacity-export-progress 24\n",
		"audacity-export-progress nope\naudacity-export-progress 101\n",
		strings.Repeat("x", 80),
		"audacity-export-progress 90\naudacity-export-progress 100\n",
	} {
		if n, err := fmt.Fprint(writer, chunk); n != len(chunk) || err != nil {
			t.Fatal(n, err)
		}
	}
	if want := []progress.Update{
		{Job: 2, Phase: progress.ExportingWAV, Percent: 25},
		{Job: 2, Phase: progress.ExportingWAV, Percent: 100},
	}; !slices.Equal(updates, want) {
		t.Fatalf("received %+v, want %+v", updates, want)
	}
}
