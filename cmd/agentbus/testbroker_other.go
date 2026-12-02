//go:build !linux

package main

import "os/exec"

// setParentDeathSignal: no parent-death signal here; Stop ends the broker.
func setParentDeathSignal(cmd *exec.Cmd) {}
