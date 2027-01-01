package runslot

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Going counts the slots of dir that are held, whatever their number is set to
// now, and the runs that wait for one; ok is false where the host cannot tell.
// It reads the kernel's list and takes no lock: a probe's own lock, even
// shared and for an instant, would refuse a slot to a run that does not wait.
func Going(dir string) (held, waiting int, ok bool, err error) {
	return going(dir, "/proc/locks")
}

func going(dir, locks string) (held, waiting int, ok bool, err error) {
	ents, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return 0, 0, true, nil // no run yet
	}
	if err != nil {
		return 0, 0, false, err
	}
	b, err := os.ReadFile(locks)
	if err != nil {
		return 0, 0, false, err
	}
	list := string(b)
	for _, e := range ents {
		_, notSlot := strconv.Atoi(e.Name())
		if notSlot != nil && e.Name() != "queue" {
			continue
		}
		var st syscall.Stat_t
		if err := syscall.Stat(filepath.Join(dir, e.Name()), &st); err != nil {
			return 0, 0, false, err
		}
		h, blocked := flocks(list, uint64(st.Dev), st.Ino)
		if notSlot == nil {
			held += min(h, 1)
		} else {
			waiting = h + blocked // the head of the queue holds it, the others block on it
		}
	}
	return held, waiting, true, nil
}

// flocks counts a file's flock(2) locks held and waited for in /proc/locks'
// text (proc_locks(5)):
//
//	1: FLOCK  ADVISORY  WRITE 1234 08:01:5678 0 EOF
//	1: -> FLOCK  ADVISORY  WRITE 1240 08:01:5678 0 EOF
//
// The device is the file system's. Where stat gives an anonymous one (major 0:
// btrfs has one for each subvolume), the two may differ and the inode decides.
func flocks(list string, dev, ino uint64) (held, blocked int) {
	major, minor := unix.Major(dev), unix.Minor(dev)
	id := fmt.Sprintf("%02x:%02x:%d", major, minor, ino)
	for l := range strings.Lines(list) {
		f := strings.Fields(l)
		wait := len(f) > 1 && f[1] == "->"
		if wait {
			f = f[1:]
		}
		if len(f) < 6 || f[1] != "FLOCK" || f[5] != id && (major != 0 || !strings.HasSuffix(f[5], ":"+strconv.FormatUint(ino, 10))) {
			continue
		}
		if wait {
			blocked++
		} else {
			held++
		}
	}
	return held, blocked
}
