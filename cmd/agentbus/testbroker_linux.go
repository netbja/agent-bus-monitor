package main

import (
	"os/exec"
	"syscall"
)

// setParentDeathSignal: the broker dies with agentbus, even a SIGKILLed one.
func setParentDeathSignal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
