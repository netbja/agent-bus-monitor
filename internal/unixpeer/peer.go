// Package unixpeer names the process at the other end of a unix socket.
package unixpeer

import "net"

// Peer is that process as the kernel reports it (SO_PEERCRED on Linux;
// LOCAL_PEERPID and LOCAL_PEERCRED, the getpeereid data, on macOS).
type Peer struct {
	PID, UID int
}

// Of reads c's peer from the kernel.
func Of(c *net.UnixConn) (Peer, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return Peer{}, err
	}
	var p Peer
	var perr error
	if err := raw.Control(func(fd uintptr) { p, perr = ofFD(int(fd)) }); err != nil {
		return Peer{}, err
	}
	return p, perr
}
