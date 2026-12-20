package holderdrain

import "net/netip"

// netHeld on macOS: proc_pidfdinfo with PROC_PIDFDSOCKETINFO is not built
// yet, so the connections cannot be read and the fact holds (fail closed,
// holder-drain-auto §7 fact 5): auto moves no Claude agent on macOS until
// it is.
func netHeld(pid int, broker []netip.AddrPort) (bool, string) {
	return true, "network connections are not read on macOS yet"
}
