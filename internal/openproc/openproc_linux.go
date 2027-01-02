package openproc

import "golang.org/x/sys/unix"

// A desktop session gives CAP_WAKE_ALARM to all that it starts (pam_systemd), and the
// kernel then refuses /proc/<pid>/environ and exe to a process of the same account
// without it (cap_ptrace_access_check). Nothing here sets such an alarm.
//
// An init runs on the program's first thread, and /proc/<pid> tells of that one. A
// failure changes nothing: the broker refuses, and says why.
func init() { _ = drop(unix.CAP_WAKE_ALARM) }

// drop gives up the capability c, on this thread.
func drop(c uint) error {
	h := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var sets [2]unix.CapUserData
	if err := unix.Capget(&h, &sets[0]); err != nil {
		return err
	}
	s, bit := &sets[c/32], uint32(1)<<(c%32)
	if s.Permitted&bit == 0 {
		return nil
	}
	s.Permitted, s.Effective, s.Inheritable = s.Permitted&^bit, s.Effective&^bit, s.Inheritable&^bit
	return unix.Capset(&h, &sets[0])
}
