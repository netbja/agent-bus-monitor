package pidlock

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestOneAtATime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l")
	if pid, err := Holder(path); pid != 0 || err != nil {
		t.Fatalf("no file: %d %v", pid, err)
	}
	f, err := Take(path)
	if err != nil {
		t.Fatal(err)
	}
	if pid, err := Holder(path); pid != os.Getpid() || err != nil {
		t.Errorf("held: %d %v", pid, err)
	}
	var h *Held
	if _, err := Take(path); !errors.As(err, &h) || h.PID != os.Getpid() {
		t.Errorf("a second: %v", err)
	}
	f.Close()
	if pid, err := Holder(path); pid != 0 || err != nil {
		t.Errorf("released, its name still written: %d %v", pid, err)
	}
	// Who only looks never keeps anyone from taking it.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					Holder(path)
				}
			}
		}()
	}
	for range 50 {
		f, err := Take(path)
		if err != nil {
			t.Error(err)
			break
		}
		f.Close()
	}
	close(stop)
	wg.Wait()
}

// A pipe at the path, which any process of the user can put there, does not
// hold the one who looks.
func TestHolderOfAPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() { pid, _ := Holder(path); done <- pid }()
	select {
	case pid := <-done:
		if pid != 0 {
			t.Errorf("pid %d", pid)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it waits on the pipe")
	}
}
