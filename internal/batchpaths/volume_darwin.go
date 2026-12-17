package batchpaths

import "syscall"

func volumeName(path, name string) (string, bool) {
	const pcCaseSensitive = 11 // _PC_CASE_SENSITIVE from <sys/unistd.h>
	sensitive, err := syscall.Pathconf(path, pcCaseSensitive)
	foldCase := err == nil && sensitive == 0

	var volume syscall.Statfs_t
	if err := syscall.Statfs(path, &volume); err == nil && volume.Fstypename == [16]int8{'a', 'p', 'f', 's'} {
		if normalized, ok := apfsName(name, foldCase); ok {
			return normalized, false
		}
	}
	return name, foldCase
}
