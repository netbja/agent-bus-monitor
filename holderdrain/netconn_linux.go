package holderdrain

import (
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// procRoot is /proc: a variable only so a test can lay out a tree that
// cannot be read.
var procRoot = "/proc"

// netHeld says whether pid's tree holds the agent by the network fact, and
// why. Each pid's own socket inodes (/proc/<pid>/fd) are matched in that
// pid's own tables (/proc/<pid>/net/tcp, tcp6: its network namespace's).
// Anything that cannot be read holds.
func netHeld(pid int, broker []netip.AddrPort) (bool, string) {
	ppid, err := procParents()
	if err != nil {
		return true, "the process tree cannot be read: " + err.Error()
	}
	for _, p := range descendants(pid, ppid) {
		conns, err := procConns(p)
		if err != nil {
			return true, fmt.Sprintf("the connections of process %d cannot be read", p)
		}
		if c, ok := heldBy(conns, broker); ok {
			return true, netHeldWhy(c)
		}
	}
	return false, ""
}

// procParents is every process's parent, from /proc/<pid>/stat.
func procParents() (map[int]int, error) {
	ents, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, err
	}
	out := map[int]int{}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(procRoot + "/" + e.Name() + "/stat")
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			continue // ended since the listing: not in the tree
		}
		if err != nil {
			return nil, fmt.Errorf("process %d: %w", pid, err) // a live process left out could hide its connections (reviewer-codex r1)
		}
		s := string(b)
		i := strings.LastIndexByte(s, ')') // the comm may hold spaces and parentheses
		var f []string
		if i >= 0 {
			f = strings.Fields(s[i+1:])
		}
		if len(f) < 2 {
			return nil, fmt.Errorf("process %d: its stat does not parse", pid)
		}
		pp, err := strconv.Atoi(f[1])
		if err != nil {
			return nil, fmt.Errorf("process %d: its stat does not parse", pid)
		}
		out[pid] = pp
	}
	return out, nil
}

// procConns is the established peers of pid's own sockets.
func procConns(pid int) ([]netip.AddrPort, error) {
	dir := procRoot + "/" + strconv.Itoa(pid)
	fds, err := os.ReadDir(dir + "/fd")
	if err != nil {
		return nil, err
	}
	inodes := map[uint64]bool{}
	for _, fd := range fds {
		l, err := os.Readlink(dir + "/fd/" + fd.Name())
		if errors.Is(err, fs.ErrNotExist) {
			continue // closed since the listing
		}
		if err != nil {
			return nil, err // a link denied or not a link hides what it is (reviewer-codex r2)
		}
		if s, ok := strings.CutPrefix(l, "socket:["); ok {
			if ino, err := strconv.ParseUint(strings.TrimSuffix(s, "]"), 10, 64); err == nil {
				inodes[ino] = true
			}
		}
	}
	var out []netip.AddrPort
	for _, t := range []string{"/net/tcp", "/net/tcp6"} {
		b, err := os.ReadFile(dir + t)
		if err != nil {
			return nil, err
		}
		out = append(out, parseProcNet(string(b), inodes)...)
	}
	return out, nil
}
