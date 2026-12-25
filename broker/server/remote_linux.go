package server

import "golang.org/x/sys/unix"

// remote names the filesystem when it is a network's, or a Windows drive under
// WSL (9p): SQLite's log needs memory shared between its connections, and a
// flush that is one. "" is a disk of this machine.
func remote(fs *unix.Statfs_t) string {
	switch uint32(fs.Type) {
	case unix.NFS_SUPER_MAGIC:
		return "NFS"
	case unix.SMB_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC:
		return "a Windows share"
	case unix.V9FS_MAGIC:
		return "a drive shared by the host (9p, as WSL's /mnt/c)"
	case unix.CEPH_SUPER_MAGIC, unix.AFS_SUPER_MAGIC, unix.AFS_FS_MAGIC, unix.CODA_SUPER_MAGIC:
		return "a network filesystem"
	}
	return ""
}
