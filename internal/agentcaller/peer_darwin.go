package agentcaller

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"

	"golang.org/x/sys/unix"
)

// look reads KERN_PROCARGS2: argc, the executable's path, its padding, argv, then
// the environment, each ended by a NUL. The kernel refuses another account's
// (EINVAL, or EPERM), and says the same of a process that is gone.
func look(pid int) (process, error) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EPERM) {
		return process{}, errNotOurs
	}
	if err != nil {
		return process{}, err
	}
	bad := errors.New("kern.procargs2 is cut short")
	if len(b) < 4 {
		return process{}, bad
	}
	argc := int(binary.LittleEndian.Uint32(b))
	exe, rest, ok := bytes.Cut(b[4:], []byte{0})
	if !ok {
		return process{}, bad
	}
	all := strings.Split(string(bytes.TrimLeft(rest, "\x00")), "\x00")
	if argc < 0 || argc > len(all) {
		return process{}, bad
	}
	return process{exe: string(exe), args: all[:argc], env: all[argc:]}, nil
}
