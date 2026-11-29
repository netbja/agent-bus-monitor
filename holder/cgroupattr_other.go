//go:build !linux

package holder

import "syscall"

// cgroupAttr outside Linux: no cgroup (cgroot is soft there), the pty's
// session only. A holder there never sets up a tree, so this is not reached.
var cgroupAttr = func(int) *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true, Setctty: true} }
