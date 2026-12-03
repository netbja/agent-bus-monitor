package config

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// reviewer-codex on quota-table-build: a check of a write holds through the
// write. Every writer of config.toml takes its lock; the guarded writes run
// their guard under it, on the file as it is then and as the edit makes it,
// and write nothing when it refuses.
func TestGuardedWrite(t *testing.T) {
	path := writeConfig(t, "[dispatch]\nquota_warn = 80\n")
	var seen [2]float64
	guard := func(before, after *File) error {
		seen[0] = ProjectValue(before, nil, "", "dispatch.quota_hold").Value.(float64)
		seen[1] = ProjectValue(after, nil, "", "dispatch.quota_hold").Value.(float64)
		return nil
	}
	if err := SetAsPersonGuarded(path, "dispatch.quota_hold", 90.0, guard); err != nil {
		t.Fatal(err)
	}
	if seen != [2]float64{95, 90} {
		t.Fatalf("the guard saw %v", seen)
	}
	before, _ := os.ReadFile(path)
	no := errors.New("refused")
	if err := SetAsPersonGuarded(path, "dispatch.quota_hold", 70.0, func(_, _ *File) error { return no }); !errors.Is(err, no) {
		t.Fatalf("refusal: %v", err)
	}
	if err := UnsetAsPersonGuarded(path, "dispatch.quota_warn", func(_, after *File) error {
		if after.Has("dispatch.quota_warn") {
			t.Error("the unset's after still holds the key")
		}
		return no
	}); !errors.Is(err, no) {
		t.Fatalf("unset refusal: %v", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatalf("a refused write changed the file:\n%s", after)
	}
}

// Two writers: the second waits for the first's guard and write, then its
// guard reads the first's value (never a file the first is about to replace).
func TestGuardedWritersSerialize(t *testing.T) {
	path := writeConfig(t, "[dispatch]\nquota_warn = 80\n")
	inA, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := SetAsPersonGuarded(path, "dispatch.quota_hold", 90.0, func(_, _ *File) error {
			close(inA)
			<-release
			return nil
		}); err != nil {
			t.Error("A:", err)
		}
	}()
	<-inA
	bDone := make(chan float64, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := SetAsPersonGuarded(path, "dispatch.quota_drain", 85.0, func(before, _ *File) error {
			bDone <- ProjectValue(before, nil, "", "dispatch.quota_hold").Value.(float64)
			return nil
		}); err != nil {
			t.Error("B:", err)
		}
	}()
	select {
	case <-bDone:
		t.Fatal("the second writer ran while the first held the lock")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	wg.Wait() // both writes done
	if hold := <-bDone; hold != 90 {
		t.Fatalf("the second writer's guard read hold %v, not the first's 90", hold)
	}
	text, _ := os.ReadFile(path)
	if !strings.Contains(string(text), "quota_hold = 90") || !strings.Contains(string(text), "quota_drain = 85") {
		t.Fatalf("file:\n%s", text)
	}
}
