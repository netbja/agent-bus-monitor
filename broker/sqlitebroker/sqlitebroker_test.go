package sqlitebroker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	. "github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/brokertest"
)

var ctx = context.Background()

// engine is a project as the common suite wants it. What it does behind the
// operations goes through the writer, as they do.
type engine struct{ *Store }

func (e engine) Project() string { return e.project }

func (e engine) behind(t *testing.T, f func(t *txn) error) {
	t.Helper()
	if err := e.do(ctx, &request{run: func(x *txn, _ bool) (bool, error) { return false, f(x) }}, 0); err != nil {
		t.Fatal(err)
	}
}

func (e engine) OpenReader(t *testing.T, journal Key, reader string) {
	t.Helper()
	e.behind(t, func(x *txn) error {
		r, err := x.find(journal, x.now)
		if err == nil {
			_, err = x.exec("INSERT INTO reader VALUES(?,?,0,0)", r.id, reader)
		}
		return err
	})
}

func (e engine) Pending(t *testing.T, journal Key, reader string) (out []brokertest.Pending) {
	t.Helper()
	e.behind(t, func(x *txn) error {
		r, err := x.find(journal, x.now)
		if err != nil {
			return err
		}
		return x.each("SELECT ms, n, consumer, attempt FROM pending WHERE record=? AND reader=? ORDER BY ms, n", []any{r.id, reader}, func(scan func(...any) error) error {
			var id entryID
			var p brokertest.Pending
			err := scan(&id.ms, &id.n, &p.Consumer, &p.Attempt)
			p.ID = id.String()
			out = append(out, p)
			return err
		})
	})
	return out
}

func (e engine) RemoveEntries(t *testing.T, journal Key, ids ...string) {
	t.Helper()
	e.behind(t, func(x *txn) error {
		r, err := x.find(journal, x.now)
		for _, s := range ids {
			id, _ := parseID(s)
			var n int64
			if err == nil {
				n, err = x.exec("DELETE FROM entry WHERE record=? AND ms=? AND n=?", r.id, id.ms, id.n)
			}
			if err == nil {
				_, err = x.exec("UPDATE record SET length=length-? WHERE id=?", n, r.id)
			}
		}
		if err == nil {
			err = x.changed(r)
		}
		return err
	})
}

func (e engine) AppendAt(t *testing.T, journal Key, id string, fields map[string]string) {
	t.Helper()
	e.behind(t, func(x *txn) error {
		r, err := x.ensure(journal, TypeJournal)
		if err != nil {
			return err
		}
		at, _ := parseID(id)
		return x.insert(r, at, fields)
	})
}

func (e engine) Left(t *testing.T, k Key) (left time.Duration) {
	t.Helper()
	e.behind(t, func(x *txn) error {
		r, err := x.find(k, x.now)
		if err == nil && r != nil && r.expires != nil {
			left = time.Duration(*r.expires-x.now) * time.Millisecond
		}
		return err
	})
	return left
}

func open(t *testing.T) engine {
	t.Helper()
	path := filepath.Join(t.TempDir(), "p?1%20.db") // a name a URL would read otherwise
	if err := Create(path, "demo"); err != nil {
		t.Fatal(err)
	}
	return reopen(t, path)
}

func reopen(t *testing.T, path string) engine {
	t.Helper()
	b, err := Open(path, "demo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := b.Close(); err != nil {
			t.Error(err)
		}
	})
	return engine{b}
}

// What every engine must do. The tests below are this one's own.
func TestBroker(t *testing.T) {
	brokertest.Run(t, func(t *testing.T) brokertest.Engine { return open(t) })
}

func apply(t *testing.T, b engine, writes ...Write) Applied {
	t.Helper()
	done, err := b.Apply(ctx, Change{Writes: writes})
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func all(t *testing.T, b engine, k Key) Found {
	t.Helper()
	s, err := b.Get(ctx, All(k))
	if err != nil {
		t.Fatal(err)
	}
	return s.Found[0]
}

var keep = AppendOptions{Keep: KeepActivity}

// The earlier versions have flaws fixed in 2026.
func TestSQLiteIsRecent(t *testing.T) {
	c, err := dial(open(t).path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	var v string
	if _, err := c.one("SELECT sqlite_version()", nil, &v); err != nil {
		t.Fatal(err)
	}
	var major, minor int
	if _, err := fmt.Sscanf(v, "%d.%d", &major, &minor); err != nil || major != 3 || minor < 54 {
		t.Fatalf("SQLite %s, want 3.54 or later", v)
	}
	for pragma, want := range map[string]int{"synchronous": 2, "fullfsync": 1, "checkpoint_fullfsync": 1, "secure_delete": 1, "trusted_schema": 0, "query_only": 1} {
		var got int
		if _, err := c.one("PRAGMA "+pragma, nil, &got); err != nil || got != want {
			t.Errorf("%s is %d, want %d: %v", pragma, got, want, err)
		}
	}
}

// Everything is there after the file was closed and opened again: the records,
// a reader's place, what is pending, and a Rev that no later change takes again.
func TestReopen(t *testing.T) {
	b := open(t)
	apply(t, b, Set("lease", T("tok"), time.Minute), Put("m", T("f"), T("v")), Append("cmd", keep, F("n", "1")), Append("cmd", keep, F("n", "2")))
	b.OpenReader(t, "cmd", "coder")
	req := TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "c", Lease: ValueIs("lease", "tok")}
	first, err := b.Take(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	rev := all(t, b, "m").Rev
	apply(t, b, Drop("m")) // the newest Rev goes with its record
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(ctx, Change{}); !errors.Is(err, ErrFailed) {
		t.Fatalf("closed: %v", err)
	}
	if _, err := b.Get(ctx, All("m")); !errors.Is(err, ErrFailed) {
		t.Fatalf("closed: %v", err)
	}
	b = reopen(t, b.path)
	apply(t, b, Put("m", T("f"), T("v")))
	count := func(r Rev) (life string, n int) {
		life, number, _ := strings.Cut(string(r), ".")
		n, err := strconv.Atoi(number)
		if err != nil {
			t.Fatal(err)
		}
		return life, n
	}
	life, was := count(rev)
	if same, is := count(all(t, b, "m").Rev); is <= was || same != life {
		t.Fatalf("Rev went from %s to %s.%d", rev, same, is)
	}
	again, err := b.Take(ctx, req)
	if err != nil || again == nil || again.ID != first.ID || again.Attempt != 2 {
		t.Fatalf("%+v %v, want %s again", again, err, first.ID)
	}
	if err := b.Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: first.ID}); err != nil {
		t.Fatal(err)
	}
	if next, err := b.Take(ctx, req); err != nil || next == nil || next.Fields["n"] != "2" || next.Again {
		t.Fatalf("%+v %v", next, err)
	}
}

// Only the owner reads a project's files, whatever the umask.
func TestFilesAreTheOwnersAlone(t *testing.T) {
	b := open(t)
	apply(t, b, Put("m", T("f"), T("v")))
	files, err := os.ReadDir(filepath.Dir(b.path))
	if err != nil || len(files) != 3 {
		t.Fatalf("%v %v, want the file, its -wal and its -shm", files, err)
	}
	for _, f := range files {
		if info, err := f.Info(); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v, %v", f.Name(), info.Mode(), err)
		}
	}
}

// A file is never made by opening it, nor taken over, nor misread.
func TestOpenRefuses(t *testing.T) {
	b := open(t)
	dir := t.TempDir()
	if err := Create(b.path, "demo"); !errors.Is(err, os.ErrExist) {
		t.Errorf("made over a project: %v", err)
	}
	none := filepath.Join(dir, "none.db")
	if _, err := Open(none, "demo"); err == nil {
		t.Error("opened a file that is not there")
	}
	if _, err := os.Stat(none); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("made by an open: %v", err)
	}
	b.Close()
	if _, err := Open(b.path, "other"); err == nil || !strings.Contains(err.Error(), `project "demo"`) {
		t.Errorf("another project's: %v", err)
	}
	for name, body := range map[string]string{"empty.db": "", "text.db": strings.Repeat("not a database ", 100)} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(p, "demo"); !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), p) {
			t.Errorf("%s: %v", name, err)
		}
		if got, _ := os.ReadFile(p); string(got) != body {
			t.Errorf("%s was changed", name)
		}
	}
	b = reopen(t, b.path)
	b.behind(t, func(x *txn) error { _, err := x.exec("PRAGMA user_version=2"); return err })
	b.Close()
	if _, err := Open(b.path, "demo"); err == nil || !strings.Contains(err.Error(), "newer agentbus") {
		t.Errorf("a newer format: %v", err)
	}
}

// JSON would change such a text silently.
func TestTextIsUTF8(t *testing.T) {
	b := open(t)
	bad := "a\xff"
	for _, w := range []Write{Set("v", T(bad), 0), Put("m", T(bad), T("v")), Put("m", T("f"), Join(Now(), T(bad))), Append("j", keep, F("a", bad)), Append("j", keep, F(bad, "a"))} {
		if _, err := b.Apply(ctx, Change{Writes: []Write{w}}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", w, err)
		}
	}
}

// slow makes the next commit wait for the returned func, so that what is asked
// meanwhile is one batch. commits counts them all.
func slow(b engine, commits *atomic.Int64) (free func()) {
	real, gate, first := b.commit, make(chan struct{}), sync.Once{}
	b.commit = func(c *conn) error {
		first.Do(func() { <-gate })
		commits.Add(1)
		return real(c)
	}
	return func() { close(gate) }
}

// queued waits for n requests to be in the writer's queue.
func queued(t *testing.T, b engine, n int) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); len(b.work) != n; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d queued, want %d", len(b.work), n)
		}
	}
}

// Requests that come together share one commit, and one that fails half way
// undoes itself alone.
func TestABatchIsOneCommit(t *testing.T) {
	b := open(t)
	apply(t, b, Set("v", T("x"), 0))
	var commits atomic.Int64
	free := slow(b, &commits)
	var wg sync.WaitGroup
	errs := make([]error, 21)
	ask := func(i int) {
		w := []Write{Put("m", T(strconv.Itoa(i)), T("1"))}
		if i%2 == 1 {
			w = append(w, Put("v", T("f"), T("1"))) // the wrong type, after a write
		}
		_, errs[i] = b.Apply(ctx, Change{Writes: w})
	}
	wg.Go(func() { ask(20) })
	for end := time.Now().Add(5 * time.Second); len(b.work) != 0 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // the first one is in its commit
	for i := range 20 {
		wg.Go(func() { ask(i) })
	}
	queued(t, b, 20)
	free()
	wg.Wait()
	if n := commits.Load(); n != 2 {
		t.Errorf("%d commits, want 2", n)
	}
	got := all(t, b, "m").Fields
	for i, err := range errs {
		if _, wrote := got[strconv.Itoa(i)]; wrote != (i%2 == 0) || (err == nil) != wrote || err != nil && !errors.Is(err, ErrWrongType) {
			t.Errorf("%d: written %v, %v", i, wrote, err)
		}
	}
}

// A send and its hand-out to who waits are one commit, and the entry handed out
// is pending from then on.
func TestAWaitIsServedInTheSendersCommit(t *testing.T) {
	b := open(t)
	apply(t, b, Set("lease", T("tok"), time.Minute), Append("cmd", keep, F("n", "0")))
	b.OpenReader(t, "cmd", "coder")
	req := TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "c", Lease: ValueIs("lease", "tok")}
	first, _ := b.Take(ctx, req)
	if err := b.Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: first.ID}); err != nil {
		t.Fatal(err)
	}
	req.Wait = 5 * time.Second
	got := make(chan *Taken, 1)
	go func() {
		e, err := b.Take(ctx, req)
		if err != nil {
			t.Error(err)
		}
		got <- e
	}()
	waiting(t, b, 1)
	var commits atomic.Int64
	slow(b, &commits)()
	id := apply(t, b, Append("cmd", keep, F("n", "1"))).Results[0]
	if e := <-got; e == nil || e.ID != id || commits.Load() != 1 {
		t.Fatalf("%+v after %d commits, want %s after 1", e, commits.Load(), id)
	}
	if p := b.Pending(t, "cmd", "coder"); len(p) != 1 || p[0].ID != id {
		t.Fatalf("pending %+v", p)
	}
}

// waiting waits for n takes to be parked on cmd.
func waiting(t *testing.T, b engine, n int) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		b.mu.Lock()
		have := len(b.parked["cmd"])
		b.mu.Unlock()
		if have == n {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("%d takes wait, want %d", have, n)
		}
	}
}

// A take that waited gets nothing once its lease is gone; one that left, or
// whose project was closed, is forgotten.
func TestWaitsEnd(t *testing.T) {
	b := open(t)
	apply(t, b, Set("lease", T("tok"), time.Minute), Append("cmd", AppendOptions{Keep: KeepAll}, F("n", "0")))
	b.OpenReader(t, "cmd", "coder")
	b.behind(t, func(x *txn) error { _, err := x.exec("UPDATE reader SET ms=(SELECT max(ms) FROM entry)"); return err })
	take := func(ctx context.Context) chan error {
		out := make(chan error, 1)
		go func() {
			e, err := b.Take(ctx, TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "c", Lease: ValueIs("lease", "tok"), Wait: time.Minute})
			if e != nil {
				err = fmt.Errorf("got %+v", e)
			}
			out <- err
		}()
		return out
	}
	left, leave := context.WithCancel(ctx)
	gone := take(left)
	waiting(t, b, 1)
	leave()
	if err := <-gone; !errors.Is(err, context.Canceled) {
		t.Fatalf("left: %v", err)
	}
	waiting(t, b, 0)
	lost := take(ctx)
	waiting(t, b, 1)
	apply(t, b, Set("lease", T("other"), time.Minute), Append("cmd", keep, F("n", "1")))
	if err := <-lost; !errors.Is(err, ErrConflict) {
		t.Fatalf("lease lost: %v", err)
	}
	if p := b.Pending(t, "cmd", "coder"); len(p) != 0 {
		t.Fatalf("pending %+v", p)
	}
	b.behind(t, func(x *txn) error { _, err := x.exec("UPDATE reader SET ms=(SELECT max(ms)+1 FROM entry)"); return err })
	closed := take(ctx)
	waiting(t, b, 1)
	read := make(chan error, 1)
	go func() {
		_, err := b.Read(ctx, ReadRequest{After: []From{{Journal: "none"}}, Wait: time.Minute})
		read <- err
	}()
	time.Sleep(20 * time.Millisecond)
	b.Close()
	for name, c := range map[string]chan error{"take": closed, "read": read} {
		select {
		case err := <-c:
			if !errors.Is(err, ErrFailed) {
				t.Errorf("%s, closed: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s still waits on a closed project", name)
		}
	}
}

// A caller whose wait ends while the writer looks for it is answered when the
// writer finds nothing, not left waiting.
func TestAWaitThatEndsAsTheWriterLooks(t *testing.T) {
	b := open(t)
	r := &request{journal: "cmd", answered: make(chan error, 1)}
	if !r.begin() || r.leave() {
		t.Fatal("left a request the writer has")
	}
	b.park(r, false)
	select {
	case err := <-r.answered:
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("no answer")
	}
	waiting(t, b, 0)
	if r.begin() {
		t.Fatal("served after its answer")
	}
}

// Two Stores on one file would each count the project's revisions: a guard would
// then pass on a record the other had changed.
func TestAFileIsOpenOnce(t *testing.T) {
	b := open(t)
	apply(t, b, Put("m", T("f"), T("original")))
	link := filepath.Join(t.TempDir(), "link.db")
	if err := os.Symlink(b.path, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{b.path, link} {
		if second, err := Open(path, "demo"); err == nil || !strings.Contains(err.Error(), "already open") {
			if second != nil {
				second.Close()
			}
			t.Fatalf("opened twice: %v", err)
		}
	}
	// A refusal leaves the first one as it was, and a closed file opens again.
	rev := all(t, b, "m").Rev
	apply(t, b, Put("m", T("f"), T("changed")))
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(b.path, "other"); err == nil {
		t.Fatal("opened as another project")
	}
	b = reopen(t, b.path)
	apply(t, b, Put("m", T("f"), T("again")))
	var conflict *Conflict
	if _, err := b.Apply(ctx, Change{Guards: []Guard{Unchanged("m", rev)}, Writes: []Write{Put("out", T("stale"), T("yes"))}}); !errors.As(err, &conflict) {
		t.Fatalf("%v, want a conflict", err)
	}
}

// An audit's link that cannot be written is undone alone; the disk's failure
// still undoes the whole.
func TestALinkThatFails(t *testing.T) {
	audit := AppendOptions{Keep: KeepAll, Chain: true}
	act := []Write{Put("m", T("before"), T("1")), Append("audit", audit, F("act", "a")), Put("m", T("link"), Ref(1)), Append("j", AppendOptions{Keep: KeepAll}, F("a", "1"))}
	for name, trigger := range map[string]string{
		"its insert": "BEFORE INSERT ON entry WHEN (SELECT key FROM record WHERE id=NEW.record)='audit'",
		"its record": "BEFORE UPDATE OF last_ms ON record WHEN NEW.key='audit'", // after the insert, which is undone
	} {
		t.Run(name, func(t *testing.T) {
			b := open(t)
			b.behind(t, func(x *txn) error {
				_, err := x.exec("CREATE TRIGGER refuse " + trigger + " BEGIN SELECT RAISE(ABORT, 'refused'); END")
				return err
			})
			if done := apply(t, b, act...); done.Results[1] != "" || done.Results[3] == "" {
				t.Errorf("results %q", done.Results)
			}
			if f := all(t, b, "m").Fields; f["before"] != "1" || f["link"] != "" || len(f) != 2 {
				t.Errorf("m is %v", f)
			}
			if recs, err := b.List(ctx, "audit"); err != nil || recs != nil {
				t.Errorf("the trail is there: %v %v", recs, err)
			}
			if es, err := b.Read(ctx, ReadRequest{Newest: "j", Limit: 9}); err != nil || len(es) != 1 {
				t.Errorf("j: %v %v", es, err)
			}
			b.behind(t, func(x *txn) error { _, err := x.exec("DROP TRIGGER refuse"); return err })
			if done := apply(t, b, act...); done.Results[1] == "" {
				t.Error("the next link is left out too")
			}
		})
	}
	t.Run("the one before is damaged", func(t *testing.T) {
		b := open(t)
		apply(t, b, act...)
		b.behind(t, func(x *txn) error {
			_, err := x.exec("UPDATE entry SET fields='not JSON' WHERE record=(SELECT id FROM record WHERE key='audit')")
			return err
		})
		if done := apply(t, b, act...); done.Results[1] != "" || done.Results[3] == "" {
			t.Errorf("results %q", done.Results)
		}
	})
	t.Run("a full disk", func(t *testing.T) {
		b := open(t)
		b.behind(t, func(x *txn) error {
			return x.each("PRAGMA max_page_count=40", nil, func(func(...any) error) error { return nil })
		})
		_, err := b.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T("v")), Append("audit", audit, F("act", strings.Repeat("x", 1<<20)))}})
		if !errors.Is(err, ErrFailed) || len(all(t, b, "m").Fields) != 0 {
			t.Fatalf("%v, m is %v", err, all(t, b, "m").Fields)
		}
	})
}

// A commit that fails is told as unknown, nothing of it is seen, and the file is
// opened again for the next request.
func TestACommitThatFails(t *testing.T) {
	b := open(t)
	apply(t, b, Put("m", T("f"), T("before")))
	real := b.commit
	b.commit = func(*conn) error { b.commit = real; return errors.New("the disk is gone") }
	_, err := b.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T("lost"))}})
	if !errors.Is(err, ErrUnknown) || !strings.Contains(err.Error(), "the disk is gone") {
		t.Fatalf("%v", err)
	}
	if v := all(t, b, "m").Fields["f"]; v != "before" {
		t.Fatalf("m is %q", v)
	}
	apply(t, b, Put("m", T("f"), T("after")))
	if v := all(t, b, "m").Fields["f"]; v != "after" {
		t.Fatalf("m is %q", v)
	}
	tries := 0
	if err := Retry(ctx, func() error { tries++; return err }); !errors.Is(err, ErrUnknown) || tries != 1 {
		t.Fatalf("Retry tried %d times: %v", tries, err)
	}
}

// A flush that fails leaves the change in the log, not in the index the readers
// go by. What a read says once the caller is answered is what is on the disk.
func TestAReadTellsAfterAFailedFlush(t *testing.T) {
	b := open(t)
	apply(t, b, Put("m", T("f"), T("before")))
	shm, err := os.OpenFile(b.path+"-shm", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { shm.Close() }) // at the end: closing it drops SQLite's locks
	real := b.commit
	b.commit = func(c *conn) error {
		b.commit = real
		index := make([]byte, 32<<10)
		if _, err := shm.ReadAt(index, 0); err != nil {
			return err
		}
		if err := real(c); err != nil {
			return err
		}
		if _, err := shm.WriteAt(index, 0); err != nil {
			return err
		}
		return errors.New("the flush failed")
	}
	if _, err := b.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T("after"))}}); !errors.Is(err, ErrUnknown) {
		t.Fatalf("%v", err)
	}
	told := all(t, b, "m").Fields["f"]
	// The files as a kill would leave them now.
	left := filepath.Join(t.TempDir(), "left.db")
	for _, suffix := range []string{"", "-wal"} {
		body, err := os.ReadFile(b.path + suffix)
		if err == nil {
			err = os.WriteFile(left+suffix, body, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if is := all(t, reopen(t, left), "m").Fields["f"]; is != told {
		t.Fatalf("a read said %q, and it is %q", told, is)
	}
}

// An entry whose commit is told as unknown, and that is there once the file is
// opened again, reaches a read that was waiting for it.
func TestAWaitSeesWhatWasRecovered(t *testing.T) {
	b := open(t)
	all := AppendOptions{Keep: KeepAll}
	first := apply(t, b, Append("j", all, F("a", "1"))).Results[0]
	real := b.commit
	b.commit = func(c *conn) error { b.commit = real; return errors.Join(real(c), errors.New("told as failed")) }
	got := make(chan string, 1)
	go func() {
		es, err := b.Read(ctx, ReadRequest{After: []From{{Journal: "j", ID: first}}, Wait: 5 * time.Second})
		got <- fmt.Sprint(len(es), err)
	}()
	for listening := false; !listening; time.Sleep(20 * time.Millisecond) { // its first look is over by then
		b.mu.Lock()
		listening = len(b.watches["j"]) == 1
		b.mu.Unlock()
	}
	if _, err := b.Apply(ctx, Change{Writes: []Write{Append("j", all, F("a", "2"))}}); !errors.Is(err, ErrUnknown) {
		t.Fatalf("%v", err)
	}
	if got := <-got; got != "1 <nil>" {
		t.Fatalf("the read that waited: %s, want the entry", got)
	}
}

// An answer given before the writer ended is told, never that the project is
// closed: the caller would do a change that is done again.
func TestAnAnswerOutlivesTheWriter(t *testing.T) {
	b := open(t)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		r := &request{answered: make(chan error, 1)}
		r.answered <- nil
		if err := b.answerTo(r); err != nil {
			t.Fatalf("done, and told %v", err)
		}
	}
	if err := b.answerTo(&request{answered: make(chan error, 1)}); !errors.Is(err, ErrFailed) {
		t.Fatalf("never answered, and told %v", err)
	}
}

// A disk found full by the commit itself undid the change: that is known.
func TestAFullDiskAtTheCommit(t *testing.T) {
	b := open(t)
	real := b.commit
	b.commit = func(c *conn) error {
		b.commit = real
		if err := c.each("PRAGMA max_page_count=1", nil, func(func(...any) error) error { return nil }); err != nil {
			return err
		}
		_, err := c.exec("INSERT INTO meta VALUES('big', zeroblob(1000000))")
		return err
	}
	if _, err := b.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T("v"))}}); !errors.Is(err, ErrFailed) || errors.Is(err, ErrUnknown) || !strings.Contains(err.Error(), "full") {
		t.Fatalf("%v", err)
	}
	if f := all(t, b, "m").Fields; len(f) != 0 {
		t.Fatalf("m is %v", f)
	}
}

// Opening the file again keeps SQLite's locks: without them another program that
// reads the file and leaves would delete the log that is in use.
func TestTheLocksAreKept(t *testing.T) {
	b := open(t)
	info, err := os.Stat(b.path)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	locks := func() bool {
		for range 20 { // it is read in parts: a line may be missed while other locks go
			all, err := os.ReadFile("/proc/locks")
			if err != nil || !ok {
				t.Skip("no /proc/locks here")
			}
			if strings.Contains(string(all), fmt.Sprintf(":%d ", st.Ino)) {
				return true
			}
		}
		return false
	}
	apply(t, b, Put("m", T("f"), T("v")))
	if !locks() {
		t.Skip("/proc/locks does not show this file")
	}
	real := b.commit
	b.commit = func(*conn) error { b.commit = real; return errors.New("the disk is gone") }
	_, _ = b.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T("lost"))}})
	apply(t, b, Put("m", T("f"), T("after")))
	if _, err := Open(b.path, "demo"); err == nil { // refused before it touches the file
		t.Fatal("opened twice")
	}
	if !locks() {
		t.Fatal("the locks are gone")
	}
}

// While the disk is full reads still work, however many writes fail and even if
// the file could not be opened again.
func TestReadsOnAFullDisk(t *testing.T) {
	b := open(t)
	apply(t, b, Put("m", T("f"), T("v")))
	away := b.path + ".away"
	b.behind(t, func(x *txn) error {
		return errors.Join(os.Rename(b.path, away),
			x.each("PRAGMA max_page_count=40", nil, func(func(...any) error) error { return nil }))
	})
	for range 3 {
		if _, err := b.Apply(ctx, Change{Writes: []Write{Set("big", T(strings.Repeat("x", 1<<20)), 0)}}); !errors.Is(err, ErrFailed) {
			t.Fatalf("%v", err)
		}
		for range 2 * readConns {
			if v := all(t, b, "m").Fields["f"]; v != "v" {
				t.Fatalf("m is %q", v)
			}
		}
	}
	if err := os.Rename(away, b.path); err != nil {
		t.Fatal(err)
	}
	apply(t, b, Put("m", T("f"), T("w")))
	if v := all(t, b, "m").Fields["f"]; v != "w" {
		t.Fatalf("m is %q", v)
	}
}

// A file that cannot be opened again is an error to each caller, reads included,
// until it can.
func TestAFileThatDoesNotReopen(t *testing.T) {
	b := open(t)
	apply(t, b, Put("m", T("f"), T("v")))
	real, away := b.commit, b.path+".away"
	b.commit = func(*conn) error {
		b.commit = real
		return errors.Join(errors.New("the disk is gone"), os.Rename(b.path, away))
	}
	if _, err := b.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T("lost"))}}); !errors.Is(err, ErrUnknown) {
		t.Fatalf("%v", err)
	}
	for range 2 * readConns {
		if _, err := b.Get(ctx, All("m")); !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), b.path) {
			t.Fatalf("a read: %v", err)
		}
	}
	if err := os.Rename(away, b.path); err != nil {
		t.Fatal(err)
	}
	if v := all(t, b, "m").Fields["f"]; v != "v" {
		t.Fatalf("m is %q", v)
	}
	apply(t, b, Put("m", T("f"), T("w")))
}

// On a full disk a change is refused whole, what is there is still read, and
// writing goes on once there is room.
func TestAFullDisk(t *testing.T) {
	b := open(t)
	apply(t, b, Put("m", T("f"), T("v")))
	b.behind(t, func(x *txn) error {
		return x.each("PRAGMA max_page_count=40", nil, func(func(...any) error) error { return nil })
	})
	_, err := b.Apply(ctx, Change{Writes: []Write{Put("m", T("small"), T("1")), Set("big", T(strings.Repeat("x", 1<<20)), 0)}})
	if !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), "full") {
		t.Fatalf("%v", err)
	}
	if f := all(t, b, "m").Fields; len(f) != 1 || f["f"] != "v" {
		t.Fatalf("m is %v", f)
	}
	apply(t, b, Put("m", T("f"), T("w"))) // a new connection: no limit
	if f := all(t, b, "m").Fields; f["f"] != "w" {
		t.Fatalf("m is %v", f)
	}
}

// The log of one large change does not stay on the disk.
func TestTheLogIsCut(t *testing.T) {
	b := open(t)
	size := func() int64 {
		f, err := os.Stat(b.path + "-wal")
		if err != nil {
			t.Fatal(err)
		}
		return f.Size()
	}
	apply(t, b, Put("m", T("f"), T(strings.Repeat("x", 2*walKept))))
	if size() <= walKept {
		t.Fatalf("the log is %d bytes: this change was to pass %d", size(), walKept)
	}
	apply(t, b, Put("m", T("g"), T("small"))) // the log starts again
	if size() > walKept {
		t.Errorf("the log is still %d bytes, want %d at most", size(), walKept)
	}
}

// Records past their time are deleted, not only hidden.
func TestSweep(t *testing.T) {
	b := open(t)
	apply(t, b, Put("m", T("f"), T("v")), Expire("m", time.Millisecond), Put("kept", T("f"), T("v")), Expire("kept", time.Hour))
	time.Sleep(5 * time.Millisecond)
	b.behind(t, func(x *txn) error {
		if err := x.sweep(x.now); err != nil {
			return err
		}
		var records, fields int
		if _, err := x.one("SELECT (SELECT count(*) FROM record), (SELECT count(*) FROM field)", nil, &records, &fields); err != nil {
			return err
		}
		if records != 1 || fields != 1 {
			return fmt.Errorf("%d records and %d fields left", records, fields)
		}
		return nil
	})
}
