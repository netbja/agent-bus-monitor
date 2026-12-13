package holderdrain

import (
	"bytes"
	"encoding/binary"
	"errors"

	"golang.org/x/sys/unix"
)

// procConfigEnv is pid's CLAUDE_CONFIG_DIR, "" when unset, read from
// KERN_PROCARGS2 (argc, the executable path, argv, then the environment);
// nothing else of the block is kept, logged or published (holder-drain-auto
// §3.1 E).
func procConfigEnv(pid int) (string, error) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return "", err
	}
	if len(b) < 4 {
		return "", errors.New("short procargs2")
	}
	argc := int(binary.LittleEndian.Uint32(b[:4]))
	rest := b[4:]
	i := bytes.IndexByte(rest, 0) // the executable path
	if i < 0 {
		return "", errors.New("bad procargs2")
	}
	rest = rest[i:]
	for len(rest) > 0 && rest[0] == 0 { // its NUL padding
		rest = rest[1:]
	}
	for ; argc > 0; argc-- { // argv
		j := bytes.IndexByte(rest, 0)
		if j < 0 {
			return "", errors.New("bad procargs2")
		}
		rest = rest[j+1:]
	}
	return configEnvFrom(rest), nil
}
