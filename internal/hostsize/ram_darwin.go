package hostsize

import "golang.org/x/sys/unix"

func memTotal() (int64, error) {
	n, err := unix.SysctlUint64("hw.memsize")
	return int64(n), err
}
