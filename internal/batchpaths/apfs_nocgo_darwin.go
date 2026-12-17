//go:build !cgo

package batchpaths

func apfsName(string, bool) (string, bool) { return "", false }
