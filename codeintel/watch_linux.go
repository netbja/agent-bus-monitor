//go:build linux

package codeintel

import (
	"errors"
	"fmt"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// watchRelay pins the relay with a pidfd, then reads its (pid, start)
// again: a relay that died before the pin, its pid since recycled, is seen
// (foureyes r5). gone closes when the pidfd says it exited, or when the
// backstop finds it gone; stop ends the watch.
func watchRelay(pid int, start uint64, startOf func(int) (uint64, error), backstop time.Duration) (<-chan struct{}, func(), error) {
	fd, err := unix.PidfdOpen(pid, 0)
	if errors.Is(err, unix.ESRCH) {
		return nil, nil, errRelayGone
	}
	if err != nil {
		return nil, nil, fmt.Errorf("pidfd_open: %w (Linux 5.3 or later is needed)", err)
	}
	if s, err := startOf(pid); err != nil || s != start {
		unix.Close(fd)
		return nil, nil, errRelayGone
	}
	gone, quit := make(chan struct{}), make(chan struct{})
	go func() {
		defer unix.Close(fd)
		defer close(gone)
		ms := int(backstop / time.Millisecond)
		for {
			select {
			case <-quit:
				return
			default:
			}
			fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
			n, err := unix.Poll(fds, ms)
			if err != nil && !errors.Is(err, unix.EINTR) {
				return // the pin is lost: count the relay gone
			}
			if n > 0 || !relayAlive(pid, start, startOf) {
				return
			}
		}
	}()
	var once bool
	return gone, func() {
		if !once {
			once = true
			close(quit)
		}
	}, nil
}

// exitNotice closes when pid has exited, without reaping it
// (waitid WNOWAIT): the zombie keeps its group's number from reuse until
// cmd.Wait.
func exitNotice(pid int) <-chan struct{} {
	ch := make(chan struct{})
	go func() {
		defer close(ch)
		var info unix.Siginfo
		for {
			err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
			if !errors.Is(err, unix.EINTR) {
				return
			}
		}
	}()
	return ch
}

// backendAttr: a new process group, and in a hard mode the backend born in
// its cgroup (CLONE_INTO_CGROUP); closeFD closes the cgroup's fd after the
// start.
func backendAttr(cgroup string) (*syscall.SysProcAttr, func(), error) {
	attr := &syscall.SysProcAttr{Setpgid: true}
	if cgroup == "" {
		return attr, func() {}, nil
	}
	fd, err := unix.Open(cgroup, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open cgroup %s: %w", cgroup, err)
	}
	attr.UseCgroupFD, attr.CgroupFD = true, fd
	return attr, func() { unix.Close(fd) }, nil
}
