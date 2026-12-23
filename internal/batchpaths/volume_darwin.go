package batchpaths

import (
	"syscall"

	"github.com/asari194617/audacity-tools/internal/filescope"
)

func volumeName(path, name string) (string, bool) {
	const pcCaseSensitive = 11 // _PC_CASE_SENSITIVE from <sys/unistd.h>
	sensitive, err := syscall.Pathconf(path, pcCaseSensitive)
	foldCase := err == nil && sensitive == 0

	var volume syscall.Statfs_t
	err = syscall.Statfs(path, &volume)
	return volumeKey(name, foldCase, err == nil && volume.Fstypename == [16]int8{'a', 'p', 'f', 's'})
}

func scopedVolumeName(root filescope.ComparisonRoot, path, name string) (string, bool) {
	dir, err := root.OpenRoot(path)
	if err != nil {
		return name, false
	}
	defer dir.Close()
	file, err := dir.Open(".")
	if err != nil {
		return name, false
	}
	defer file.Close()
	fd := int(file.Fd())
	const pcCaseSensitive = 11 // _PC_CASE_SENSITIVE from <sys/unistd.h>
	sensitive, err := syscall.Fpathconf(fd, pcCaseSensitive)
	foldCase := err == nil && sensitive == 0
	var volume syscall.Statfs_t
	err = syscall.Fstatfs(fd, &volume)
	return volumeKey(name, foldCase, err == nil && volume.Fstypename == [16]int8{'a', 'p', 'f', 's'})
}

func volumeKey(name string, foldCase, apfs bool) (string, bool) {
	if apfs {
		if normalized, ok := apfsName(name, foldCase); ok {
			return normalized, false
		}
	}
	return name, foldCase
}
