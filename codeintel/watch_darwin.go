//go:build darwin

package codeintel

import (
	"errors"
	"fmt"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// watchRelay registers the relay's exit with kqueue (EVFILT_PROC,
// NOTE_EXIT), then reads its (pid, start) again, so a relay dead before
// the registration is seen; a backstop reads it every interval as well.
func watchRelay(pid int, start uint64, startOf func(int) (uint64, error), backstop time.Duration) (<-chan struct{}, func(), error) {
	kq, err := procExitQueue(pid)
	if errors.Is(err, unix.ESRCH) {
		return nil, nil, errRelayGone
	}
	if err != nil {
		return nil, nil, err
	}
	if s, err := startOf(pid); err != nil || s != start {
		unix.Close(kq)
		return nil, nil, errRelayGone
	}
	gone, quit := make(chan struct{}), make(chan struct{})
	go func() {
		defer unix.Close(kq)
		defer close(gone)
		ts := unix.NsecToTimespec(int64(backstop))
		ev := make([]unix.Kevent_t, 1)
		for {
			select {
			case <-quit:
				return
			default:
			}
			n, err := unix.Kevent(kq, nil, ev, &ts)
			if err != nil && !errors.Is(err, unix.EINTR) {
				return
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

// procExitQueue is a kqueue with pid's NOTE_EXIT registered.
func procExitQueue(pid int) (int, error) {
	kq, err := unix.Kqueue()
	if err != nil {
		return -1, fmt.Errorf("kqueue: %w", err)
	}
	ch := []unix.Kevent_t{{Ident: uint64(pid), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}}
	if _, err := unix.Kevent(kq, ch, nil, nil); err != nil {
		unix.Close(kq)
		return -1, err
	}
	return kq, nil
}

// exitNotice closes when pid has exited, before its reap: kqueue's
// NOTE_EXIT fires at the exit, the zombie keeps its group's number.
func exitNotice(pid int) <-chan struct{} {
	ch := make(chan struct{})
	go func() {
		defer close(ch)
		kq, err := procExitQueue(pid)
		if err != nil {
			return // gone already (ESRCH), or no queue: end now
		}
		defer unix.Close(kq)
		ev := make([]unix.Kevent_t, 1)
		for {
			if _, err := unix.Kevent(kq, nil, ev, nil); !errors.Is(err, unix.EINTR) {
				return
			}
		}
	}()
	return ch
}

// backendAttr: a new process group; macOS has no cgroups, so a cgroup is
// refused (the relay's mode is soft there).
func backendAttr(cgroup string) (*syscall.SysProcAttr, func(), error) {
	if cgroup != "" {
		return nil, nil, errors.New("no cgroups on macOS")
	}
	return &syscall.SysProcAttr{Setpgid: true}, func() {}, nil
}
