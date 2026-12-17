//go:build !darwin

package batchpaths

func volumeName(_ string, name string) (string, bool) { return name, false }
