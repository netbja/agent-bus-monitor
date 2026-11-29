package holder

import "syscall"

// cgroupAttr is a pane's start in the cgroup fd names (CLONE_INTO_CGROUP),
// in its own session with the pty its controlling terminal, as
// pty.StartWithSize sets (tests replace it: a temp dir is no cgroup).
var cgroupAttr = func(fd int) *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true, Setctty: true, UseCgroupFD: true, CgroupFD: fd}
}
