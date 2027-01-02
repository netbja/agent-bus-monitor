package dispatch

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestAncestorAmongFindsParent(t *testing.T) {
	parent := os.Getppid()
	got, ok := AncestorAmong([]int{999999999, parent}, os.Getpid())
	if !ok || got != parent {
		t.Fatalf("AncestorAmong = %d, %v; want parent %d", got, ok, parent)
	}
	if _, ok := AncestorAmong([]int{999999999}, os.Getpid()); ok {
		t.Fatal("AncestorAmong found an ancestor among non-ancestors")
	}
	if _, ok := AncestorAmong(nil, os.Getpid()); ok {
		t.Fatal("AncestorAmong found an ancestor among no candidates")
	}
	// Self is never its own ancestor: {self, parent} -> parent.
	got, ok = AncestorAmong([]int{os.Getpid(), parent}, os.Getpid())
	if !ok || got != parent {
		t.Fatalf("AncestorAmong({self, parent}) = %d, %v; want parent %d", got, ok, parent)
	}
	if _, ok := AncestorAmong([]int{os.Getpid()}, os.Getpid()); ok {
		t.Fatal("AncestorAmong counted self as an ancestor")
	}
}

// The agent is the outermost foreground ancestor, not a tool shell under it.
// Chain: 50 (agentbus) -> 40 (tool shell) -> 30 (agent) -> 20 (pane shell) -> 1.
func TestAncestorAmongPrefersOutermost(t *testing.T) {
	ppid := map[int]int{50: 40, 40: 30, 30: 20, 20: 1}
	lookup := func(pid int) (int, error) {
		p, ok := ppid[pid]
		if !ok {
			return 0, os.ErrNotExist
		}
		return p, nil
	}
	got, ok := ancestorAmong([]int{50, 40, 30}, 50, lookup)
	if !ok || got != 30 {
		t.Fatalf("ancestorAmong = %d, %v; want outermost 30", got, ok)
	}
	if got, ok := ancestorAmong([]int{40}, 50, lookup); !ok || got != 40 {
		t.Fatalf("single candidate: %d, %v; want 40", got, ok)
	}
	if _, ok := ancestorAmong([]int{99}, 50, lookup); ok {
		t.Fatal("found a non-ancestor")
	}
}

func TestProcStartStable(t *testing.T) {
	a, err := ProcStart(os.Getpid())
	if err != nil {
		t.Fatalf("ProcStart(self): %v", err)
	}
	b, err := ProcStart(os.Getpid())
	if err != nil || a != b || a == 0 {
		t.Fatalf("ProcStart not stable: %d then %d (%v)", a, b, err)
	}
	p, err := ProcStart(os.Getppid())
	if err != nil || p == 0 || p > a {
		t.Fatalf("parent start %d (%v) should be non-zero and not after self %d", p, err, a)
	}
	if _, err := ProcStart(999999999); err == nil {
		t.Fatal("ProcStart of a missing pid succeeded")
	}
}

// A comm with spaces and a closing paren must not shift the fields.
func TestParseStatOddComm(t *testing.T) {
	line := "4242 (we (ird) name) S 77 4242 4242 0 -1 4194560 1 0 0 0 0 0 0 0 20 0 1 0 123456 0 0"
	f, err := parseStat(line)
	if err != nil {
		t.Fatal(err)
	}
	if f.ppid != 77 || f.start != 123456 {
		t.Fatalf("parseStat = %+v; want ppid 77 start 123456", f)
	}
}

// The SessionStart hook proves its client before it detaches (lifecycle
// spec, part D): its ancestors with their start times, self excluded, up to
// init or the first unreadable process.
func TestAncestorsListsTheChainWithStarts(t *testing.T) {
	stat := map[int]statFields{50: {40, 500}, 40: {30, 400}, 30: {20, 300}, 20: {1, 200}, 1: {0, 1}}
	lookup := func(pid int) (statFields, error) {
		f, ok := stat[pid]
		if !ok {
			return statFields{}, os.ErrNotExist
		}
		return f, nil
	}
	got := ancestors(50, lookup)
	want := []ProcID{{40, 400}, {30, 300}, {20, 200}, {1, 1}}
	if len(got) != len(want) {
		t.Fatalf("ancestors = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ancestors = %v, want %v", got, want)
		}
	}
	delete(stat, 30) // gone mid-walk: the chain stops before it
	if got := ancestors(50, lookup); len(got) != 1 || got[0] != (ProcID{40, 400}) {
		t.Fatalf("broken chain: %v", got)
	}
	if got := ancestors(99, lookup); len(got) != 0 {
		t.Fatalf("unknown self: %v", got)
	}

	live := Ancestors(os.Getpid())
	start, err := ProcStart(os.Getppid())
	if err != nil || len(live) == 0 || live[0] != (ProcID{os.Getppid(), start}) {
		t.Fatalf("Ancestors(self) = %v, want the parent %d (start %d, %v) first", live, os.Getppid(), start, err)
	}
}

// BootID is this host's boot id: one per kernel boot, the host's provenance
// of a pid and its start time (first-run-trust).
func TestBootID(t *testing.T) {
	if _, err := os.Stat("/proc/sys/kernel/random/boot_id"); err != nil {
		t.Skip("no boot id on this system")
	}
	a, err := BootID()
	if err != nil || len(a) != 36 || strings.TrimSpace(a) != a {
		t.Fatalf("BootID = %q, %v", a, err)
	}
	if b, _ := BootID(); b != a {
		t.Fatalf("two reads differ: %q %q", a, b)
	}
}

// Chain gives every ancestor or an error, never a part of them.
func TestChainIsWholeOrAnError(t *testing.T) {
	procs := map[int]statFields{50: {40, 500}, 40: {30, 400}, 30: {1, 300}, 1: {0, 1}}
	whole := []ProcID{{50, 500}, {40, 400}, {30, 300}, {1, 1}}
	stat := func(pid int) (statFields, error) {
		if f, ok := procs[pid]; ok {
			return f, nil
		}
		return statFields{}, ErrNoProcess
	}
	if got, err := chain(50, stat); err != nil || !slices.Equal(got, whole) {
		t.Errorf("%v %v", got, err)
	}
	for what, broken := range map[string]error{"gone": ErrNoProcess, "unreadable": os.ErrPermission} {
		for _, at := range []int{50, 40, 30, 1} {
			// For good: no answer.
			got, err := chain(50, func(pid int) (statFields, error) {
				if pid == at {
					return statFields{}, broken
				}
				return stat(pid)
			})
			if got != nil || !errors.Is(err, broken) {
				t.Errorf("%s at %d: %v %v", what, at, got, err)
			}
			// For a moment: the whole of it.
			for _, times := range []int{1, 2, 3} {
				left := times
				got, err = chain(50, func(pid int) (statFields, error) {
					if pid == at && left > 0 {
						left--
						return statFields{}, broken
					}
					return stat(pid)
				})
				if err != nil || !slices.Equal(got, whole) {
					t.Errorf("%s at %d, %d times: %v %v", what, at, times, got, err)
				}
			}
		}
	}
	// A parent that ends gives its child to another.
	moved, n := map[int]statFields{50: {1, 500}, 1: {0, 1}}, 0
	got, err := chain(50, func(pid int) (statFields, error) {
		if n++; n > 2 {
			f, ok := moved[pid]
			if !ok {
				return f, ErrNoProcess
			}
			return f, nil
		}
		return stat(pid)
	})
	if err != nil || !slices.Equal(got, []ProcID{{50, 500}, {1, 1}}) {
		t.Errorf("%v %v", got, err)
	}
	// Always another parent, a loop, and more than can be read.
	n = 0
	for what, stat := range map[string]func(int) (statFields, error){
		"changing": func(pid int) (statFields, error) { n++; return statFields{ppid: 0, start: uint64(n)}, nil },
		"a loop":   func(pid int) (statFields, error) { return statFields{ppid: pid ^ 1, start: 1}, nil },
		"too many": func(pid int) (statFields, error) { return statFields{ppid: pid + 1, start: 1}, nil },
	} {
		if got, err := chain(50, stat); err == nil || got != nil {
			t.Errorf("%s: %v", what, got)
		}
	}
}
