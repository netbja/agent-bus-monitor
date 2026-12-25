//go:build !linux && !darwin

package server

import "golang.org/x/sys/unix"

func remote(*unix.Statfs_t) string { return "" }
