//go:build !linux

package main

import "golang.org/x/sys/unix"

// flushInput drops what was typed on the terminal fd and not read yet.
func flushInput(fd int) { _ = unix.IoctlSetPointerInt(fd, unix.TIOCFLUSH, unix.TCIFLUSH) }
