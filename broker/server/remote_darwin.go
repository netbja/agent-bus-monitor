package server

import "golang.org/x/sys/unix"

// remote names the filesystem when it is not a disk of this machine.
func remote(fs *unix.Statfs_t) string {
	if fs.Flags&unix.MNT_LOCAL != 0 {
		return ""
	}
	return "a network filesystem (" + unix.ByteSliceToString(fs.Fstypename[:]) + ")"
}
