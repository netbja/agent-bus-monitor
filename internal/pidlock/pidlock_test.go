package pidlock

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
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
