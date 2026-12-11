package notify

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 3, 14, 0, 0, 0, time.UTC)

func TestLastMissingIsEmpty(t *testing.T) {
	l, err := ReadLast(filepath.Join(t.TempDir(), "notify-last.json"))
	if err != nil || len(l.Targets) != 0 {
		t.Fatalf("%+v %v", l, err)
	}
}

func TestLastKeepsTheLatest20AndTheHourApart(t *testing.T) {
	path := LastPath(t.TempDir())
	// Six counted sends, then twenty-five exempt ones (fail, stall) within the
	// hour: the recent list keeps 20, the hour still counts the six.
	for i := 0; i < 6; i++ {
		if err := UpdateLast(path, func(l *Last) error {
			l.Add("phone", Outcome{Project: "demo", At: t0.Add(time.Duration(i) * time.Minute), OK: true}, true)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 25; i++ {
		_ = UpdateLast(path, func(l *Last) error {
			l.Add("phone", Outcome{Project: "demo", At: t0.Add(10*time.Minute + time.Duration(i)*time.Second), OK: true}, false)
			return nil
		})
	}
	l, err := ReadLast(path)
	if err != nil {
		t.Fatal(err)
	}
	r := l.Targets["phone"]
	if len(r.Recent) != 20 || !r.Recent[19].At.Equal(t0.Add(10*time.Minute+24*time.Second)) {
		t.Fatalf("recent %d, last %v", len(r.Recent), r.Recent[len(r.Recent)-1].At)
	}
	if n := l.SentInHour("phone", t0.Add(30*time.Minute)); n != 6 {
		t.Fatalf("hour counts %d, want 6", n)
	}
	if n := l.SentInHour("phone", t0.Add(63*time.Minute)); n != 2 {
		t.Fatalf("an hour on, %d still counted, want 2 (14:04 and 14:05)", n)
	}
	if latest, ok := l.Latest("phone"); !ok || !latest.OK {
		t.Fatalf("latest %+v %v", latest, ok)
	}
}

func TestLastPrunesTheHourOnWrite(t *testing.T) {
	path := LastPath(t.TempDir())
	_ = UpdateLast(path, func(l *Last) error {
		l.Add("phone", Outcome{At: t0, OK: true}, true)
		return nil
	})
	_ = UpdateLast(path, func(l *Last) error {
		l.Add("phone", Outcome{At: t0.Add(2 * time.Hour), OK: true}, true)
		return nil
	})
	l, _ := ReadLast(path)
	if len(l.Targets["phone"].Hour) != 1 {
		t.Fatalf("hour %v", l.Targets["phone"].Hour)
	}
}

func TestLastFileIs0600(t *testing.T) {
	path := LastPath(t.TempDir())
	_ = UpdateLast(path, func(l *Last) error {
		l.Add("phone", Outcome{At: t0, Err: "phone: 401 unauthorized"}, true)
		return nil
	})
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
}

// Two services (two projects) writing at once: every outcome survives.
func TestLastConcurrentWritersLoseNothing(t *testing.T) {
	path := LastPath(t.TempDir())
	var wg sync.WaitGroup
	for _, target := range []string{"a", "b"} {
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				if err := UpdateLast(path, func(l *Last) error {
					l.Add(target, Outcome{At: t0.Add(time.Duration(i) * time.Second), OK: true}, true)
					return nil
				}); err != nil {
					t.Error(err)
				}
			}
		}(target)
	}
	wg.Wait()
	l, _ := ReadLast(path)
	if len(l.Targets["a"].Recent) != 15 || len(l.Targets["b"].Recent) != 15 {
		t.Fatalf("a %d b %d", len(l.Targets["a"].Recent), len(l.Targets["b"].Recent))
	}
}

func TestLastLockWaitedAtMost(t *testing.T) {
	dir := t.TempDir()
	path := LastPath(dir)
	f, err := os.OpenFile(filepath.Join(dir, "notify.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	old := lockWait
	lockWait = 150 * time.Millisecond
	defer func() { lockWait = old }()
	start := time.Now()
	err = UpdateLast(path, func(*Last) error { t.Fatal("ran without the lock"); return nil })
	if !errors.Is(err, ErrLockBusy) || time.Since(start) > 2*time.Second {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

func TestLastFnErrorWritesNothing(t *testing.T) {
	path := LastPath(t.TempDir())
	boom := errors.New("boom")
	if err := UpdateLast(path, func(l *Last) error {
		l.Add("phone", Outcome{At: t0}, true)
		return boom
	}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("written: %v", err)
	}
}

func TestLastSourceFailures(t *testing.T) {
	path := LastPath(t.TempDir())
	_ = UpdateLast(path, func(l *Last) error {
		l.SetSources("demo", map[string]time.Time{"asks": t0}, t0)
		return nil
	})
	// A later pass still failing keeps the first since; a source back drops.
	_ = UpdateLast(path, func(l *Last) error {
		l.SetSources("demo", map[string]time.Time{"asks": t0.Add(time.Minute), "plan": t0.Add(time.Minute)}, t0.Add(time.Minute))
		return nil
	})
	l, _ := ReadLast(path)
	if got := l.Sources["demo"]; !got["asks"].Equal(t0) || !got["plan"].Equal(t0.Add(time.Minute)) {
		t.Fatalf("sources %v", got)
	}
	_ = UpdateLast(path, func(l *Last) error {
		l.SetSources("demo", nil, t0.Add(2*time.Minute))
		return nil
	})
	l, _ = ReadLast(path)
	if _, ok := l.Sources["demo"]; ok {
		t.Fatalf("a project reading every source again keeps no failure: %v", l.Sources)
	}
}

func TestReserveAndUnreserve(t *testing.T) {
	var l Last
	l.Reserve("phone", t0)
	l.Reserve("phone", t0.Add(time.Second))
	if l.SentInHour("phone", t0.Add(time.Minute)) != 2 {
		t.Fatal("reserved")
	}
	l.Unreserve("phone", t0)
	l.Unreserve("other", t0)
	if l.SentInHour("phone", t0.Add(time.Minute)) != 1 {
		t.Fatal("unreserved")
	}
}

// notify-guided-setup §3: a rename moves the target's record, so its last
// test stays; an absent record or a taken name moves nothing.
func TestLastRename(t *testing.T) {
	now := time.Now()
	var l Last
	l.Add("phone", Outcome{At: now, OK: true, Test: true}, true)
	l.Add("team", Outcome{At: now, OK: false}, false)
	l.Rename("phone", "mobile")
	if _, ok := l.Latest("phone"); ok {
		t.Error("the old name keeps its record")
	}
	if o, ok := l.Latest("mobile"); !ok || !o.OK || !o.Test || l.SentInHour("mobile", now) != 1 {
		t.Errorf("mobile: %+v %v", o, ok)
	}
	l.Rename("nothing", "x")
	if _, ok := l.Latest("x"); ok {
		t.Error("an absent record made one")
	}
	l.Rename("mobile", "team") // team's record is a removed target's: stale, replaced
	if o, _ := l.Latest("team"); !o.OK || !o.Test {
		t.Error("a stale record under the new name was kept")
	}
	if _, ok := l.Latest("mobile"); ok {
		t.Error("the old name keeps its record")
	}
}

// notify-last-parse (spec config-closed-sets §2.1): a record that does not
// parse (empty after a crash between the rename and the data reaching the
// disk, or garbage) is set aside as .bad under the lock and replaced by a
// fresh record that carries the reset: a pass keeps sending.
func TestUpdateLastHealsACorruptRecord(t *testing.T) {
	for name, body := range map[string]string{"empty": "", "brace": "{"} {
		t.Run(name, func(t *testing.T) {
			path := LastPath(t.TempDir())
			os.WriteFile(path+".bad", []byte("older"), 0o600)
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			var seen Last
			if err := UpdateLast(path, func(l *Last) error {
				seen = *l
				l.Add("phone", Outcome{At: t0, OK: true}, false)
				return nil
			}); err != nil {
				t.Fatalf("a corrupt record failed the update: %v", err)
			}
			if len(seen.Targets) != 0 || seen.Reset == nil {
				t.Fatalf("fn saw %+v, want a fresh record with its reset", seen)
			}
			l, err := ReadLast(path)
			if o, ok := l.Latest("phone"); err != nil || !ok || !o.OK {
				t.Fatalf("not rewritten: %+v %v", l, err)
			}
			if l.Reset == nil || l.Reset.At.IsZero() || l.Reset.Why == "" {
				t.Fatalf("the written record lacks its reset: %+v", l.Reset)
			}
			bad, err := os.ReadFile(path + ".bad")
			if err != nil || string(bad) != body {
				t.Fatalf(".bad holds %q (%v), want the corrupt record", bad, err)
			}
		})
	}
}

// Two writers at once heal once: the second reads the healed record.
func TestUpdateLastTwoWritersHealOnce(t *testing.T) {
	path := LastPath(t.TempDir())
	os.WriteFile(path, nil, 0o600)
	var wg sync.WaitGroup
	for _, name := range []string{"phone", "watch"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := UpdateLast(path, func(l *Last) error { l.Add(name, Outcome{At: t0, OK: true}, false); return nil }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	l, err := ReadLast(path)
	if err != nil || len(l.Targets) != 2 {
		t.Fatalf("a writer was lost to a second heal: %+v %v", l, err)
	}
	if bad, _ := os.ReadFile(path + ".bad"); len(bad) != 0 {
		t.Fatalf(".bad holds %q: a good record was set aside", bad)
	}
}

// The reset shows for a target until its next outcome is recorded.
func TestLastResetFor(t *testing.T) {
	l := Last{Reset: &Reset{At: t0, Why: "x"}}
	if _, ok := l.ResetFor("phone"); !ok {
		t.Fatal("no reset for a target with no outcome since")
	}
	l.Add("phone", Outcome{At: t0.Add(-time.Minute), OK: true}, false) // a time read before the heal
	if _, ok := l.ResetFor("phone"); ok {
		t.Fatal("the reset still shows after the target's next outcome")
	}
	if _, ok := (Last{}).ResetFor("phone"); ok {
		t.Fatal("a reset without one")
	}
}

// A reader that only reads still says it cannot read, and writes nothing.
func TestReadLastCorruptIsAnError(t *testing.T) {
	path := LastPath(t.TempDir())
	os.WriteFile(path, nil, 0o600)
	if _, err := ReadLast(path); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err %v, want ErrCorrupt", err)
	}
	if b, err := os.ReadFile(path); err != nil || len(b) != 0 {
		t.Fatalf("a reader wrote: %q %v", b, err)
	}
	if _, err := os.Stat(path + ".bad"); !os.IsNotExist(err) {
		t.Fatalf("a reader set the record aside: %v", err)
	}
}

// A read that fails for another reason is not a corrupt record: nothing is
// replaced, the update fails.
func TestUpdateLastUnreadableIsNotRecovered(t *testing.T) {
	path := LastPath(t.TempDir())
	if err := os.Mkdir(path, 0o700); err != nil { // a folder: read fails, not a parse
		t.Fatal(err)
	}
	called := false
	if err := UpdateLast(path, func(*Last) error { called = true; return nil }); err == nil || called {
		t.Fatalf("err %v, fn called %v", err, called)
	}
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		t.Fatalf("the unreadable path was replaced: %v %v", st, err)
	}
}

// The record reaches the disk before it replaces the old one: the
// temporary is synced before the rename.
func TestWriteLastSyncsBeforeRename(t *testing.T) {
	path := LastPath(t.TempDir())
	var order []string
	oldSync, oldRename := syncFile, renameFile
	syncFile = func(f *os.File) error { order = append(order, "sync"); return oldSync(f) }
	renameFile = func(a, b string) error { order = append(order, "rename"); return oldRename(a, b) }
	defer func() { syncFile, renameFile = oldSync, oldRename }()
	if err := UpdateLast(path, func(l *Last) error { l.Add("phone", Outcome{At: t0}, false); return nil }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "sync,rename" {
		t.Fatalf("order %v, want sync then rename", order)
	}
}

// A failed sync replaces nothing.
func TestWriteLastSyncFailureKeepsTheOldRecord(t *testing.T) {
	path := LastPath(t.TempDir())
	_ = UpdateLast(path, func(l *Last) error { l.Add("phone", Outcome{At: t0, OK: true}, false); return nil })
	before, _ := os.ReadFile(path)
	old := syncFile
	syncFile = func(*os.File) error { return errors.New("eio") }
	defer func() { syncFile = old }()
	if err := UpdateLast(path, func(l *Last) error { l.Add("watch", Outcome{At: t0}, false); return nil }); err == nil {
		t.Fatal("a failed sync reported success")
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatalf("the record changed after a failed sync")
	}
}

// A refused set-aside (foureyes N3): the update fails, the damaged record
// stays where it is, nothing overwrites it unkept.
func TestUpdateLastRefusedSetAsideKeepsTheRecord(t *testing.T) {
	path := LastPath(t.TempDir())
	os.WriteFile(path, []byte("{"), 0o600)
	old := renameFile
	renameFile = func(string, string) error { return errors.New("read-only file system") }
	defer func() { renameFile = old }()
	called := false
	err := UpdateLast(path, func(*Last) error { called = true; return nil })
	if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "read-only") || called {
		t.Fatalf("err %v, fn called %v", err, called)
	}
	if b, _ := os.ReadFile(path); string(b) != "{" {
		t.Fatalf("the damaged record was overwritten: %q", b)
	}
	if _, err := os.Stat(BadPath(path)); !os.IsNotExist(err) {
		t.Fatalf(".bad: %v", err)
	}
}

// CanHeal: a writer can set the record aside only in a folder it may write.
func TestCanHeal(t *testing.T) {
	dir := t.TempDir()
	if err := CanHeal(LastPath(dir)); err != nil {
		t.Fatalf("a writable folder: %v", err)
	}
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	if err := CanHeal(LastPath(dir)); err == nil {
		t.Fatal("a read-only folder can heal")
	}
}

// reviewer-codex r2: a .bad that is a folder refuses the rename though the
// folder is writable; CanHeal says so, and the update keeps the record.
func TestCanHealBadIsAFolder(t *testing.T) {
	path := LastPath(t.TempDir())
	os.WriteFile(path, []byte("{"), 0o600)
	if err := os.Mkdir(BadPath(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CanHeal(path); err == nil {
		t.Fatal("CanHeal with .bad a folder")
	}
	if err := UpdateLast(path, func(*Last) error { return nil }); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{" {
		t.Fatalf("the damaged record was overwritten: %q", b)
	}
}
