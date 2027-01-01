package runslot

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Going counts the slots of dir that are held, whatever their number is set to
// now, and the runs that wait for one; ok is false where the host cannot tell.
// It reads the kernel's list and takes no lock: a probe's own lock, even
// shared and for an instant, would refuse a slot to a run that does not wait.
func Going(dir string) (held, waiting int, ok bool, err error) {
	ents, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return 0, 0, true, nil // no run yet
	}
	if err != nil {
		return 0, 0, false, err
	}
	dev, err := device(dir)
	if err != nil {
		return 0, 0, false, err
	}
	b, err := os.ReadFile("/proc/locks")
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
		h, blocked := flocks(list, dev, st.Ino)
		if notSlot == nil {
			held += min(h, 1)
		} else {
			waiting = h + blocked // the head of the queue holds it, the others block on it
		}
	}
	return held, waiting, true, nil
}

// device is the device of dir's file system as /proc/locks writes it, in hex.
// It is the mount's, from mountinfo, not stat's: btrfs gives stat another one
// for each subvolume, while both files print the superblock's own.
func device(dir string) (string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := os.ReadFile("/proc/self/fdinfo/" + strconv.Itoa(int(f.Fd())))
	if err != nil {
		return "", err
	}
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return "", err
	}
	dev, ok := mountDevice(string(info), string(mounts))
	if !ok {
		return "", fmt.Errorf("the file system of %s is not in /proc/self/mountinfo", dir)
	}
	return dev, nil
}

// mountDevice finds fdinfo's mount ("mnt_id:\t29") in mountinfo, whose lines
// start with the mount's id, its parent's and major:minor in decimal
// (proc_pid_mountinfo(5)).
func mountDevice(fdinfo, mountinfo string) (string, bool) {
	id := ""
	for l := range strings.Lines(fdinfo) {
		if v, ok := strings.CutPrefix(l, "mnt_id:"); ok {
			id = strings.TrimSpace(v)
		}
	}
	for l := range strings.Lines(mountinfo) {
		f := strings.Fields(l)
		if id == "" || len(f) < 3 || f[0] != id {
			continue
		}
		var major, minor uint32
		if _, err := fmt.Sscanf(f[2], "%d:%d", &major, &minor); err != nil {
			return "", false
		}
		return fmt.Sprintf("%02x:%02x", major, minor), true
	}
	return "", false
}

// flocks counts a file's flock(2) locks held and waited for in /proc/locks'
// text (proc_locks(5)), by its device and inode:
//
//	1: FLOCK  ADVISORY  WRITE 1234 08:01:5678 0 EOF
//	1: -> FLOCK  ADVISORY  WRITE 1240 08:01:5678 0 EOF
func flocks(list, dev string, ino uint64) (held, blocked int) {
	id := dev + ":" + strconv.FormatUint(ino, 10)
	for l := range strings.Lines(list) {
		f := strings.Fields(l)
		wait := len(f) > 1 && f[1] == "->"
		if wait {
			f = f[1:]
		}
		if len(f) < 6 || f[1] != "FLOCK" || f[5] != id {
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
