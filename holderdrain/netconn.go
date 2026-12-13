package holderdrain

import (
	"encoding/hex"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// The network fact (holder-drain-auto §3.1 E, §7 fact 5): an established TCP
// connection from the proved process or any descendant, helpers included,
// to any peer, loopback included, holds the agent, under auto and auto-all;
// only a connection to the bus broker's own address is excepted. A list
// that cannot be read holds too. No name of any model endpoint is resolved,
// and nothing of the agent's environment is read for it.

// netHeldWhy is netHeld's text for a peer.
func netHeldWhy(p netip.AddrPort) string { return "an established network connection to " + p.String() }

// heldBy is the first peer of conns that is not the broker's.
func heldBy(conns []netip.AddrPort, broker []netip.AddrPort) (netip.AddrPort, bool) {
	for _, c := range conns {
		if !slices.Contains(broker, c) {
			return c, true
		}
	}
	return netip.AddrPort{}, false
}

// parseProcNet lists the established (st 01) remote peers of a
// /proc/<pid>/net/tcp or tcp6 table whose inode is one of the pid's own
// sockets. An IPv4-mapped IPv6 peer is given as its IPv4 address.
func parseProcNet(table string, inodes map[uint64]bool) []netip.AddrPort {
	var out []netip.AddrPort
	for _, line := range strings.Split(table, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 10 || f[3] != "01" {
			continue
		}
		ino, err := strconv.ParseUint(f[9], 10, 64)
		if err != nil || !inodes[ino] {
			continue
		}
		if p, ok := procAddr(f[2]); ok {
			out = append(out, p)
		}
	}
	return out
}

// procAddr decodes the kernel's hex address: each 32-bit word in host
// (little-endian) order.
func procAddr(s string) (netip.AddrPort, bool) {
	host, port, ok := strings.Cut(s, ":")
	if !ok {
		return netip.AddrPort{}, false
	}
	b, err := hex.DecodeString(host)
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(b); i += 4 {
		b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	pn, err := strconv.ParseUint(port, 16, 16)
	if err != nil {
		return netip.AddrPort{}, false
	}
	a, _ := netip.AddrFromSlice(b)
	return netip.AddrPortFrom(a.Unmap(), uint16(pn)), true
}

// descendants is pid and every process below it in ppid (child → parent),
// breadth first.
func descendants(pid int, ppid map[int]int) []int {
	kids := map[int][]int{}
	for c, p := range ppid {
		kids[p] = append(kids[p], c)
	}
	out := []int{pid}
	for i := 0; i < len(out); i++ {
		k := kids[out[i]]
		slices.Sort(k)
		out = append(out, k...)
	}
	return out
}
