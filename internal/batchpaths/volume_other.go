//go:build !darwin

package batchpaths

import "github.com/asari194617/audacity-mcp/internal/filescope"

func volumeName(_ string, name string) (string, bool) { return name, false }

func scopedVolumeName(_ filescope.ComparisonRoot, _, name string) (string, bool) { return name, false }
