package agentcaller

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/netbja/agent-bus-monitor/dispatch"
)

// look reads whose the process is from the process table, then KERN_PROCARGS2: argc,
// the executable's path, its padding, argv, then the environment, each ended by a NUL.
// The kernel may refuse that one (EINVAL, EPERM) for a process of this account too: it
// is then hidden, and says nothing.
func look(pid int) (process, error) {
	ks, err := unix.SysctlKinfoProcSlice("kern.proc.pid", pid)
	if err != nil {
		return process{}, err
	}
	if len(ks) == 0 {
		return process{}, fmt.Errorf("pid %d: %w", pid, dispatch.ErrNoProcess)
	}
	if int(ks[0].Eproc.Ucred.Uid) != os.Geteuid() {
		return process{}, errNotOurs
	}
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EPERM) {
		return process{hidden: true}, nil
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
