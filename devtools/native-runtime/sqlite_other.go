//go:build !darwin || !cgo

package main

import "errors"

func sqliteLibraryInfo(string) (string, string, error) {
	return "", "", errors.New("auditing the loaded SQLite dylib requires a macOS build with cgo")
}
