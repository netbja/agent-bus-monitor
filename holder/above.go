package holder

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// aboveDial bounds one connection to a holder's socket: the kernel takes it,
// the holder does nothing for it.
const aboveDial = 2 * time.Second

// Above is the holder, of any project of this host, among pids (a process's
// ancestors), 0 when none is: what runs in an agent's terminal runs under its
// holder, whatever its environment says and before the bus knows it
// (dev-review D.8). A holder's PID is its socket's peer, from the kernel, so
// one that answers nothing is found too. A connection refused, or a file gone,
// is no holder; any other failure is an error, never "none".
func Above(getenv func(string) string, pids []int) (int, error) {
	root, err := RunAgentbusDir(getenv)
	if err != nil {
		return 0, err
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return 0, fmt.Errorf("the holders' directory: %w", err)
	}
	for _, e := range ents {
		if !e.IsDir() || !bus.ValidName(e.Name()) {
			continue
		}
		files, err := socketFiles(filepath.Join(root, e.Name()))
		if err != nil {
			return 0, fmt.Errorf("the holders of %s: %w", e.Name(), err)
		}
		for _, f := range files {
			p, err := peerAt(f.path)
			switch {
			case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, fs.ErrNotExist):
			case err != nil:
				return 0, fmt.Errorf("which process is the holder at %s: %w", f.path, err)
			case slices.Contains(pids, p.PID):
				return p.PID, nil
			}
		}
	}
	return 0, nil
}

// peerAt is the process that listens at sock.
func peerAt(sock string) (Peer, error) {
	c, err := net.DialTimeout("unix", sock, aboveDial)
	if err != nil {
		return Peer{}, err
	}
	defer c.Close()
	p, err := PeerOf(c.(*net.UnixConn))
	if err == nil && p.PID <= 0 {
		err = errors.New("the kernel names no process")
	}
	return p, err
}
