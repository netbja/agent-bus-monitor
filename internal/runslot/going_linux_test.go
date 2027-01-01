package runslot

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Going counts what is held and the runs that wait, a slot kept by the command
// of a killed runner included.
func TestGoing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "slots")
	is := func(held, waiting int) func() bool {
		return func() bool {
			h, w, ok, err := Going(dir)
			if err != nil || !ok {
				t.Fatal(ok, err)
			}
			return h == held && w == waiting
		}
	}
	see := func(held, waiting int) {
		t.Helper()
		if !is(held, waiting)() {
			h, w, _, _ := Going(dir)
			t.Fatalf("%d held, %d waiting; want %d, %d", h, w, held, waiting)
		}
	}
	see(0, 0) // no folder yet
	a, err := Take(context.Background(), dir, 2, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	see(1, 0)
	b, err := Take(context.Background(), dir, 2, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan *Slot)
	for range 2 {
		go func() { s, _ := Take(context.Background(), dir, 2, time.Minute, nil); got <- s }()
	}
	eventually(t, "two wait", is(2, 2))
	a.Release()
	c := <-got
	eventually(t, "one waits", is(2, 1))
	b.Release()
	d := <-got
	if c == nil || d == nil {
		t.Fatal("a waiting run got no slot")
	}
	eventually(t, "none waits", is(2, 0))
	c.Release()
	d.Release()
	eventually(t, "all are free", is(0, 0))
}

// Counting never costs a run its slot: one free slot, runs that do not wait
// one after the other for a second, and readers that count all the time.
func TestGoingNeverRefusesARun(t *testing.T) {
	dir := t.TempDir()
	var stop atomic.Bool
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for !stop.Load() {
				if _, _, _, err := Going(dir); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		s, err := Take(context.Background(), dir, 1, 0, nil)
		if err != nil {
			t.Errorf("%v with no run going", err)
			break
		}
		s.Release()
		runtime.Gosched()
	}
	stop.Store(true)
	wg.Wait()
}

// The kernel's lines: another kind of lock, and another file with the same
// inode number on another device, anonymous ones (tmpfs, btrfs) too.
func TestFlocks(t *testing.T) {
	const list = `1: FLOCK  ADVISORY  WRITE 11 08:01:500 0 EOF
1: -> FLOCK  ADVISORY  WRITE 12 08:01:500 0 EOF
1: -> FLOCK  ADVISORY  WRITE 13 08:01:500 0 EOF
2: POSIX  ADVISORY  WRITE 14 08:01:500 0 EOF
3: FLOCK  ADVISORY  WRITE 15 08:02:500 0 EOF
4: FLOCK  ADVISORY  WRITE 16 00:2b:600 0 EOF
`
	for _, c := range []struct {
		dev           string
		ino           uint64
		held, blocked int
	}{{"08:01", 500, 1, 2}, {"08:02", 500, 1, 0}, {"08:03", 500, 0, 0}, {"08:01", 50, 0, 0}, {"00:2b", 600, 1, 0}, {"00:2a", 600, 0, 0}} {
		if h, b := flocks(list, c.dev, c.ino); h != c.held || b != c.blocked {
			t.Errorf("%s %d: %d held, %d blocked, want %d, %d", c.dev, c.ino, h, b, c.held, c.blocked)
		}
	}
}

// The device is the mount's own, in hex; a mount that is not listed is said,
// never guessed.
func TestMountDevice(t *testing.T) {
	const mounts = `29 1 0:43 /@home /home rw - btrfs /dev/sda2 rw,subvol=/@home
2 1 8:17 / / rw - xfs /dev/sdb1 rw
`
	for _, c := range []struct {
		fdinfo, want string
		ok           bool
	}{
		{"pos:\t0\nflags:\t0100000\nmnt_id:\t29\nino:\t600\n", "00:2b", true},
		{"mnt_id:\t2\n", "08:11", true},
		{"mnt_id:\t9\n", "", false},
		{"pos:\t0\n", "", false},
	} {
		if got, ok := mountDevice(c.fdinfo, mounts); got != c.want || ok != c.ok {
			t.Errorf("%q: %q %v, want %q %v", c.fdinfo, got, ok, c.want, c.ok)
		}
	}
}

// On a tmpfs, whose device is anonymous, a held slot is seen.
func TestGoingOnATmpfs(t *testing.T) {
	dir, err := os.MkdirTemp("/dev/shm", "runslot")
	if err != nil {
		t.Skip("no /dev/shm: ", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	s, err := Take(context.Background(), dir, 2, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Release()
	if h, w, ok, err := Going(dir); h != 1 || w != 0 || !ok || err != nil {
		t.Fatalf("%d held, %d waiting, %v, %v", h, w, ok, err)
	}
}

// A slot whose runner was killed still counts while its command runs.
func TestGoingSeesAKilledRunnersCommand(t *testing.T) {
	dir, work := t.TempDir(), t.TempDir()
	started, stop := filepath.Join(work, "started"), filepath.Join(work, "stop")
	r := exec.Command(os.Args[0], "runner", dir, "1", "touch "+started+"; while [ ! -e "+stop+" ]; do sleep 0.02; done")
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile(stop, nil, 0o600) })
	eventually(t, "the command starts", func() bool { _, err := os.Stat(started); return err == nil })
	_ = r.Process.Kill()
	_ = r.Wait()
	if h, _, _, err := Going(dir); err != nil || h != 1 {
		t.Fatalf("%d held, %v", h, err)
	}
}
