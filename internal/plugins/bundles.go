package plugins

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/asari194617/audacity-tools/internal/filescope"
)

type bundleRoot struct {
	base, location, format, extension string
}

func (result *Inventory) scanBundleRoots(ctx context.Context, policy *filescope.Policy, roots []bundleRoot) {
	examined := 0
	for _, source := range roots {
		if ctx.Err() != nil {
			return
		}
		root, err := openBundleRoot(policy, source.base)
		status := SourceStatus{Status: "available"}
		if err != nil {
			status = inaccessible(err)
		} else {
			status = result.scanBundleDirectory(ctx, root, ".", source, 0, &examined)
			root.Close()
		}
		result.BundleSources = append(result.BundleSources, BundleSource{
			Location: source.location, Format: source.format, SourceStatus: status,
		})
	}
	slices.SortFunc(result.BundleCandidates, func(a, b Bundle) int {
		if cmp := strings.Compare(a.Format, b.Format); cmp != 0 {
			return cmp
		}
		if cmp := strings.Compare(a.Location, b.Location); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Name, b.Name)
	})
}

func openBundleRoot(policy *filescope.Policy, path string) (*os.Root, error) {
	if policy == nil {
		return os.OpenRoot(path)
	}
	root, relative, err := policy.PathForComparison(path, false)
	if err != nil {
		return nil, err
	}
	return root.OpenRoot(relative)
}

func (result *Inventory) scanBundleDirectory(ctx context.Context, root *os.Root, name string, source bundleRoot, depth int, examined *int) SourceStatus {
	directoryRoot, err := root.OpenRoot(name)
	if err != nil {
		return inaccessible(err)
	}
	defer directoryRoot.Close()
	directory, err := directoryRoot.Open(".")
	if err != nil {
		return inaccessible(err)
	}
	defer directory.Close()
	status := SourceStatus{Status: "available"}
	for ctx.Err() == nil {
		if *examined >= maxEntries || len(result.BundleCandidates) >= maxBundles {
			result.Truncated = true
			return SourceStatus{Status: "partial", Reason: "inventory_limit"}
		}
		entries, err := directory.ReadDir(min(128, maxEntries-*examined))
		*examined += len(entries)
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			child := filepath.Join(name, entry.Name())
			if strings.EqualFold(filepath.Ext(entry.Name()), source.extension) {
				if len(result.BundleCandidates) == maxBundles {
					result.Truncated = true
					return SourceStatus{Status: "partial", Reason: "inventory_limit"}
				}
				// A relative name preserves disambiguation without exposing host paths.
				result.BundleCandidates = append(result.BundleCandidates, Bundle{Name: child, Location: source.location, Format: source.format})
				continue
			}
			if depth == maxDepth {
				result.Truncated = true
				status = SourceStatus{Status: "partial", Reason: "inventory_limit"}
				continue
			}
			childStatus := result.scanBundleDirectory(ctx, root, child, source, depth+1, examined)
			if childStatus.Status != "available" {
				// Keep other candidates discoverable while reporting incomplete scans.
				result.Truncated = true
				status = SourceStatus{Status: "partial", Reason: childStatus.Reason}
			}
		}
		if err == io.EOF {
			return status
		}
		if err != nil {
			return SourceStatus{Status: "partial", Reason: "read_failed"}
		}
	}
	return SourceStatus{Status: "partial", Reason: "canceled"}
}
