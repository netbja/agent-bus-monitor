package runslot

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestMain makes the test binary a runner: it takes one of n slots, starts a
// command that holds it too, and waits for it.
func TestMain(m *testing.M) {
	if len(os.Args) == 5 && os.Args[1] == "runner" {
		n, _ := strconv.Atoi(os.Args[3])
		s, err := Take(context.Background(), os.Args[2], n, time.Minute, nil)
		if err != nil {
			os.Exit(3)
		}
		cmd := exec.Command("sh", "-c", os.Args[4])
		cmd.ExtraFiles = []*os.File{s.File()}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // as caprun: it outlives a killed runner
		if cmd.Run() != nil {
			os.Exit(4)
		}
		s.Release()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func free(t *testing.T, dir string, n int) bool {
	t.Helper()
	s, err := Take(context.Background(), dir, n, 0, nil)
	if err == nil {
		s.Release()
	} else if !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	return err == nil
}

// Many runs on few slots: never more than n commands at once, none lost.
func TestNeverMoreThanTheSlots(t *testing.T) {
	const n, runs = 3, 24
	dir := t.TempDir()
	var going, most, done atomic.Int32
	var wg sync.WaitGroup
	for range runs {
		wg.Go(func() {
			s, err := Take(context.Background(), dir, n, time.Minute, nil)
			if err != nil {
				t.Error(err)
				return
			}
			now := going.Add(1)
			for old := most.Load(); now > old && !most.CompareAndSwap(old, now); old = most.Load() {
			}
			time.Sleep(10 * time.Millisecond)
			going.Add(-1)
			done.Add(1)
			s.Release()
		})
	}
	wg.Wait()
	if most.Load() != n || done.Load() != runs {
		t.Fatalf("%d at once, %d ended", most.Load(), done.Load())
	}
}

// A runner killed with SIGKILL leaves its command running: the slot is held
// until the command ends, and is free then.
func TestAKilledRunnersCommandKeepsTheSlot(t *testing.T) {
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
	if free(t, dir, 1) {
		t.Fatal("the slot was handed on while the command runs")
	}
	if err := os.WriteFile(stop, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the slot is freed", func() bool { return free(t, dir, 1) })
}

// A normal end frees the slot although a process the command left behind
// still has the lock's file open.
func TestReleaseWithTheFileStillOpenElsewhere(t *testing.T) {
	dir := t.TempDir()
	s, err := Take(context.Background(), dir, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	left := exec.Command("sleep", "30")
	left.ExtraFiles = []*os.File{s.File()}
	if err := left.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = left.Process.Kill(); _ = left.Wait() }()
	if free(t, dir, 1) {
		t.Fatal("two holders of one slot")
	}
	s.Release()
	if !free(t, dir, 1) {
		t.Fatal("a process left behind keeps the slot")
	}
}

// A wait ends with ErrBusy, is told once, and what it leaves blocked takes
// nothing for good: the slot and the queue are free afterwards.
func TestTheWaitEnds(t *testing.T) {
	dir := t.TempDir()
	s, err := Take(context.Background(), dir, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	told := 0
	for range 2 {
		if _, err := Take(context.Background(), dir, 1, 30*time.Millisecond, func() { told++ }); !errors.Is(err, ErrBusy) {
			t.Fatalf("err %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Take(ctx, dir, 1, time.Minute, func() { told++ }); !errors.Is(err, ErrBusy) {
		t.Fatalf("a dead context: %v", err)
	}
	if told != 3 {
		t.Errorf("told %d times", told)
	}
	s.Release()
	next, err := Take(context.Background(), dir, 1, 10*time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	next.Release()
	eventually(t, "the slot is free", func() bool { return free(t, dir, 1) })
}

// Going counts what is held and sees a run that waits, and changes neither.
func TestGoing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "slots")
	see := func(held int, waiting bool) {
		t.Helper()
		if h, w, err := Going(dir); err != nil || h != held || w != waiting {
			t.Fatalf("%d held, waiting %v, %v; want %d, %v", h, w, err, held, waiting)
		}
	}
	see(0, false) // no folder yet
	a, err := Take(context.Background(), dir, 2, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	see(1, false)
	b, err := Take(context.Background(), dir, 2, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan *Slot)
	go func() { s, _ := Take(context.Background(), dir, 2, time.Minute, nil); got <- s }()
	eventually(t, "the third waits", func() bool { _, w, _ := Going(dir); return w })
	see(2, true)
	a.Release()
	c := <-got
	if c == nil {
		t.Fatal("the third run got no slot")
	}
	see(2, false)
	b.Release()
	c.Release()
	eventually(t, "all are free", func() bool { h, _, _ := Going(dir); return h == 0 })
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not seen: %s", what)
		}
	}
}
