package main

import (
	"path/filepath"
	"syscall"
)

// inMemory is whether path, or the folder it will be made in, is on a tmpfs:
// what it holds then counts as memory, and is gone at a reboot.
func inMemory(path string) bool {
	var fs syscall.Statfs_t
	for path != "" {
		if syscall.Statfs(path, &fs) == nil {
			return fs.Type == 0x01021994 // TMPFS_MAGIC, statfs(2)
		}
		up := filepath.Dir(path)
		if up == path {
			break
		}
		path = up
	}
	return false
}
