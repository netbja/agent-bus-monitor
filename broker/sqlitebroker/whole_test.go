package sqlitebroker

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	. "github.com/netbja/agent-bus-monitor/broker"
)

func value(t *testing.T, path, project string) string {
	t.Helper()
	b, err := Open(path, project)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	s, err := b.Get(ctx, Value("v"))
	if err != nil {
		t.Fatal(err)
	}
	return s.Found[0].Value
}

// made makes a project whose record v is value, closed.
func made(t *testing.T, path, project, value string) {
	t.Helper()
	if err := Create(path, project, Set("v", T(value), 0)); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, dir string) string {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range list {
		out = append(out, f.Name())
	}
	return strings.Join(out, " ")
}

func TestCreateIsWhole(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "demo.db")
	if err := Create(path, "demo", Append("j", AppendOptions{Keep: KeepAll}, F("a", "1")), Add("j", "n", 1)); err == nil {
		t.Error("a first change that fails made a project")
	}
	if got := names(t, dir); got != "" {
		t.Errorf("left: %s", got)
	}
	made(t, path, "demo", "one")
	if err := Create(path, "demo", Set("v", T("two"), 0)); !errors.Is(err, os.ErrExist) {
		t.Errorf("over a project: %v", err)
	}
	if got := value(t, path, "demo"); got != "one" {
		t.Errorf("v is %q", got)
	}
	if got := names(t, dir); got != "demo.db" {
		t.Errorf("left: %s", got)
	}
}

func TestSaveAndReplace(t *testing.T) {
	dir := t.TempDir()
	path, copied := filepath.Join(dir, "demo.db"), filepath.Join(dir, "copy")
	made(t, path, "demo", "one")
	b, err := Open(path, "demo")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := b.SaveTo(ctx, &out); err != nil {
		t.Fatal(err)
	}
	for range 2 * readConns { // the connections that made it still only read
		if err := b.borrow(ctx, func(c *conn) error { _, err := c.exec("DELETE FROM record"); return err }); err == nil {
			t.Error("a reading connection wrote")
		}
	}
	if _, err := b.Apply(ctx, Change{Writes: []Write{Set("v", T("two"), 0)}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	put := func(b []byte) {
		t.Helper()
		if err := os.WriteFile(copied, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(out.Bytes())
	if err := Accept(copied, "demo"); err != nil {
		t.Fatal(err)
	}
	if err := Accept(copied, "other"); err == nil {
		t.Error("another project's file was accepted")
	}
	damaged := bytes.Clone(out.Bytes())
	for i := 2 * 4096; i < 3*4096; i++ {
		damaged[i] = 0xff
	}
	put(damaged)
	if err := Accept(copied, "demo"); err == nil {
		t.Error("a damaged file was accepted")
	}
	put(out.Bytes())
	if err := Replace(path, copied); err != nil {
		t.Fatal(err)
	}
	if got := value(t, path, "demo") + " " + value(t, ReplacedPath(path), "demo"); got != "one two" {
		t.Errorf("the project and the one replaced: %s", got)
	}
	// One that would not open is refused before it takes the place, whatever
	// quick_check thinks of it.
	for what, change := range uncounted {
		put(out.Bytes())
		db, err := sql.Open("sqlite", "file:"+copied)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec(change)
		if err := errors.Join(err, db.Close()); err != nil {
			t.Fatal(err)
		}
		if err := Accept(copied, "demo"); err == nil {
			t.Errorf("accepted: %s", what)
		}
		for _, f := range []string{copied, copied + "-wal", copied + "-shm"} {
			_ = os.Remove(f)
		}
	}

	// The one kept goes after its time.
	put(out.Bytes())
	if err := Replace(path, copied); err != nil {
		t.Fatal(err)
	}
	if err := Forget(path); err != nil || names(t, dir) != "demo.db demo.db.replaced" {
		t.Errorf("too soon: %v, %s", err, names(t, dir))
	}
	old := time.Now().Add(-replacedKept - time.Hour)
	if err := os.Chtimes(ReplacedPath(path), old, old); err != nil {
		t.Fatal(err)
	}
	if err := Forget(path); err != nil || names(t, dir) != "demo.db" {
		t.Errorf("after its time: %v, %s", err, names(t, dir))
	}
}

// A restore cut short at each of its steps: the project's log goes with it.
func TestPutBack(t *testing.T) {
	for name, there := range map[string][]string{
		"the file moved, its log not": {".replaced", "-wal"},
		"both moved":                  {".replaced", ".replaced-wal"},
		"put back half way":           {".replaced", "-wal"},
		"nothing to do":               {"", "-wal"},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "demo.db")
		for i, suffix := range there {
			if err := os.WriteFile(path+suffix, []byte{'f', byte('0' + i)}, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := PutBack(path); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got := names(t, dir); got != "demo.db demo.db-wal" {
			t.Errorf("%s: %s", name, got)
		}
	}
	if err := PutBack(filepath.Join(t.TempDir(), "demo.db")); err != nil {
		t.Errorf("no project: %v", err)
	}
}

// Space given back at the opening, and only when it is worth it.
func TestCompact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "demo.db")
	made(t, path, "demo", "kept")
	fill := func(mib int) (freed int64) {
		t.Helper()
		b, err := Open(path, "demo")
		if err != nil {
			t.Fatal(err)
		}
		for range mib {
			if _, err := b.Apply(ctx, Change{Writes: []Write{Append("j", AppendOptions{Keep: KeepAll}, F("a", strings.Repeat("x", 1<<20)))}}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := b.Apply(ctx, Change{Writes: []Write{Drop("j")}}); err != nil {
			t.Fatal(err)
		}
		if err := b.Close(); err != nil {
			t.Fatal(err)
		}
		before, _ := Size(path)
		if got := value(t, path, "demo"); got != "kept" { // opens it
			t.Errorf("v is %q", got)
		}
		after, _ := Size(path)
		return before - after
	}
	if n := fill(10); n != 0 {
		t.Errorf("10 MiB free: %d bytes given back", n)
	}
	if n := fill(20); n < 20<<20 {
		t.Errorf("20 MiB free: %d bytes given back", n)
	}
	if got := names(t, filepath.Dir(path)); got != "demo.db" {
		t.Errorf("left: %s", got)
	}
}

func TestInspect(t *testing.T) {
	b := open(t)
	apply(t, b, Set("v", T(strings.Repeat("é", 500)), 0), Put("m", T("name"), T("value")), Append("j", AppendOptions{Keep: KeepAll}, F("a", strings.Repeat("x", 3000))))
	got, err := b.Inspect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Damage != "" || got.Bytes < 4096 || len(got.Largest) != 3 || got.Largest[0].Key != "j" || got.Largest[0].Bytes < 3000 ||
		got.Largest[1].Bytes != 1000 || got.Largest[2].Bytes != 9 {
		t.Errorf("%+v", got)
	}
}

// Who watches is told of what was written, and of nothing else.
func TestOnCommit(t *testing.T) {
	b := open(t)
	var n atomic.Int64
	b.OnCommit(func() { n.Add(1) })
	apply(t, b, Set("v", T("1"), 0), Append("j", AppendOptions{Keep: KeepAll}, F("a", "1")))
	b.OpenReader(t, "j", "r")
	idle := func() { b.behind(t, func(*txn) error { return nil }) } // the writer has told of all that came before
	idle()
	n.Store(0)
	take := TakeRequest{Journal: "j", Reader: "r", Consumer: "c", Lease: ValueIs("v", "1")}
	x, err := b.Take(ctx, take)
	if err != nil || x == nil {
		t.Fatal(x, err)
	}
	if err := b.Ack(ctx, AckRequest{Journal: "j", Reader: "r", ID: x.ID}); err != nil {
		t.Fatal(err)
	}
	apply(t, b, Set("v", T("1"), 0))
	if _, err := b.Apply(ctx, Change{Guards: []Guard{Absent("v")}, Writes: []Write{Set("v", T("2"), 0)}}); err == nil {
		t.Fatal("the guard passed")
	}
	if x, err := b.Take(ctx, take); err != nil || x != nil {
		t.Fatal(x, err)
	}
	idle()
	if n := n.Load(); n != 3 {
		t.Errorf("told %d times, want 3: handed out, acked, written", n)
	}
	// One whose commit is unknown may be there: it is told too.
	real := b.commit
	b.commit = func(*conn) error { b.commit = real; return errors.New("the disk is gone") }
	if _, err := b.Apply(ctx, Change{Writes: []Write{Set("v", T("3"), 0)}}); !errors.Is(err, ErrUnknown) {
		t.Fatal(err)
	}
	idle()
	if n := n.Load(); n != 4 {
		t.Errorf("told %d times, want 4: a commit that failed", n)
	}
}

// A Rev read before a restore, or before a project was made again, never passes
// for what is there after it, though the counter gives the same numbers.
func TestARevIsOfOneLife(t *testing.T) {
	dir := t.TempDir()
	path, copied := filepath.Join(dir, "demo.db"), filepath.Join(dir, "copy")
	made(t, path, "demo", "one")
	var out bytes.Buffer
	write := func(v string, save bool) (rev Rev) {
		t.Helper()
		b, err := Open(path, "demo")
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		if save {
			if err := b.SaveTo(ctx, &out); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := b.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T(v))}}); err != nil {
			t.Fatal(err)
		}
		s, err := b.Get(ctx, All("m"))
		if err != nil {
			t.Fatal(err)
		}
		return s.Found[0].Rev
	}
	stale := func(what string, rev Rev) {
		t.Helper()
		b, err := Open(path, "demo")
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		var conflict *Conflict
		if _, err := b.Apply(ctx, Change{Guards: []Guard{Unchanged("m", rev)}, Writes: []Write{Put("m", T("f"), T("over"))}}); !errors.As(err, &conflict) {
			t.Errorf("%s: a Rev of before passed: %v", what, err)
		}
	}
	rev := write("A", true)
	if err := os.WriteFile(copied, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(Accept(copied, "demo"), Replace(path, copied)); err != nil {
		t.Fatal(err)
	}
	write("B", false)
	stale("restored", rev)
	if err := Discard(path); err != nil {
		t.Fatal(err)
	}
	made(t, path, "demo", "one")
	write("C", false)
	stale("made again", rev)
}

// A file damaged where quick_check cannot even begin, or only where the records
// are read, is said damaged.
func TestInspectADamagedFile(t *testing.T) {
	for _, table := range []string{"field", "entry"} {
		path := filepath.Join(t.TempDir(), "demo.db")
		made(t, path, "demo", "one")
		c, err := dial(path, false)
		if err != nil {
			t.Fatal(err)
		}
		var page int64
		if _, err := c.one("SELECT rootpage FROM sqlite_schema WHERE name=?", []any{table}, &page); err != nil {
			t.Fatal(err)
		}
		if err := c.close(); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err == nil {
			_, err = f.WriteAt(bytes.Repeat([]byte{0xff}, 4096), (page-1)*4096)
			err = errors.Join(err, f.Close())
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := Open(path, "demo")
		if err != nil {
			t.Fatal(err)
		}
		got, err := b.Inspect(ctx)
		if err != nil || got.Damage == "" || got.Largest != nil || got.Bytes == 0 {
			t.Errorf("%s: %+v %v", table, got, err)
		}
		_ = b.Close()
	}
}

// Each of these is cut short by a directory that is in the way of one rename or
// removal, as a kill would at that instant.
func TestCutShort(t *testing.T) {
	put := func(paths ...string) {
		t.Helper()
		for _, p := range paths {
			if err := os.WriteFile(p, []byte(filepath.Ext(p)), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	block := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(p, "x"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	there := func(p string) bool { _, err := os.Lstat(p); return err == nil }

	path := filepath.Join(t.TempDir(), "demo.db")
	kept := ReplacedPath(path)
	put(kept, kept+"-wal", kept+"-shm")
	block(path + "-shm")
	if err := PutBack(path); err == nil || there(path) || !there(kept) {
		t.Errorf("put back before its log: %v", err)
	}
	if err := errors.Join(os.RemoveAll(path+"-shm"), PutBack(path)); err != nil || !there(path) || !there(path+"-wal") {
		t.Errorf("put back at last: %v", err)
	}

	path = filepath.Join(t.TempDir(), "demo.db")
	put(path)
	block(ReplacedPath(path))
	if err := Discard(path); err == nil || !there(path) {
		t.Errorf("deleted while the one kept would bring it back: %v", err)
	}
}

// The file replaced goes with its log, and is kept from that day on, however old.
func TestTheFileReplaced(t *testing.T) {
	dir := t.TempDir()
	path, with := filepath.Join(dir, "demo.db"), filepath.Join(dir, "with")
	for _, p := range []string{path, path + "-wal", with} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * replacedKept)
	if err := errors.Join(os.Chtimes(path, old, old), Replace(path, with), Forget(path)); err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); got != "demo.db demo.db.replaced demo.db.replaced-wal" {
		t.Errorf("there: %s", got)
	}
}

// uncounted are the ways a file may be with which numbers would be given again.
var uncounted = map[string]string{
	"a counter that is no number":      "UPDATE meta SET value='many' WHERE name='rev'",
	"no counter":                       "DELETE FROM meta WHERE name='rev'",
	"a counter behind its records":     "UPDATE meta SET value=value-1 WHERE name='rev'",
	"a counter below zero":             "UPDATE meta SET value=-1 WHERE name='rev'",
	"a counter at its end":             "UPDATE meta SET value=9223372036854775807 WHERE name='rev'",
	"a counter near its end":           "UPDATE meta SET value=9223372036854775806 WHERE name='rev'",
	"a counter past what it may":       "UPDATE meta SET value=4611686018427387904 WHERE name='rev'",
	"a counter and records below zero": "UPDATE record SET rev=-2; UPDATE meta SET value=-1 WHERE name='rev'",
	"no name for its life":             "DELETE FROM meta WHERE name='life'",
}

// Such a project is not served either, already in its place.
func TestOpenRefusesAFileUncounted(t *testing.T) {
	for what, change := range uncounted {
		path := filepath.Join(t.TempDir(), "demo.db")
		made(t, path, "demo", "one")
		b, err := Open(path, "demo")
		if err != nil {
			t.Fatal(err)
		}
		// The counter is to cover the last record too.
		_, err = b.Apply(ctx, Change{Writes: []Write{Put("other", T("f"), T("later"))}})
		if err := errors.Join(err, b.Close()); err != nil {
			t.Fatal(err)
		}
		c, err := dial(path, false)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.exec(change)
		if err := errors.Join(err, c.close()); err != nil {
			t.Fatal(err)
		}
		if b, err := Open(path, "demo"); err == nil {
			b.Close()
			t.Errorf("opened: %s", what)
		}
	}
}

// Nor one whose records cannot be read to compare, or that has none and no
// counter.
func TestOpenRefusesWhatItCannotCount(t *testing.T) {
	for what, change := range map[string]string{
		"no record, no counter":              "DELETE FROM meta WHERE name='rev'",
		"no record, a counter below zero":    "UPDATE meta SET value=-1 WHERE name='rev'",
		"records that cannot be read at all": "DROP TABLE record",
	} {
		path := filepath.Join(t.TempDir(), "demo.db")
		if err := Create(path, "demo"); err != nil {
			t.Fatal(err)
		}
		c, err := dial(path, false)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.exec(change)
		if err := errors.Join(err, c.close()); err != nil {
			t.Fatal(err)
		}
		if b, err := Open(path, "demo"); err == nil {
			b.Close()
			t.Errorf("opened: %s", what)
		}
	}
}

// At the last number a change is refused and undone, alone in its batch, and the
// file still opens.
func TestTheLastNumber(t *testing.T) {
	path := filepath.Join(t.TempDir(), "demo.db")
	made(t, path, "demo", "one")
	c, err := dial(path, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.exec("UPDATE meta SET value=? WHERE name='rev'", int64(maxCounter-1))
	if err := errors.Join(err, c.close()); err != nil {
		t.Fatal(err)
	}
	for _, last := range []string{"last", "past it"} {
		b, err := Open(path, "demo")
		if err != nil {
			t.Fatal(err)
		}
		// A record that is new takes more numbers than are left; a new value takes one.
		if _, err := b.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T("lost"))}}); !errors.Is(err, ErrFailed) {
			t.Errorf("past the last number: %v", err)
		}
		if _, err := b.Apply(ctx, Change{Writes: []Write{Set("v", T(last), 0)}}); (err == nil) != (last == "last") {
			t.Errorf("%s: %v", last, err)
		}
		// One refused for what it asks gives its numbers back too.
		if _, err := b.Apply(ctx, Change{Writes: []Write{Set("v", T("lost"), 0), Put("v", T("f"), T("lost"))}}); err == nil {
			t.Error("a value took a field")
		}
		if s, err := b.Get(ctx, All("m"), Value("v")); err != nil || len(s.Found[0].Fields) != 0 || s.Found[1].Value != "last" {
			t.Errorf("%+v %v", s, err)
		}
		if err := b.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// A request refused after another of its batch was done gives back its own
// numbers, not the other's.
func TestARefusalInABatch(t *testing.T) {
	b := open(t)
	apply(t, b, Set("v", T("1"), 0), Put("m", T("f"), T("0")))
	busy, let := make(chan struct{}), make(chan struct{})
	done := make(chan error, 3)
	go func() {
		done <- b.do(ctx, &request{run: func(*txn, bool) (bool, error) { close(busy); <-let; return false, nil }}, 0)
	}()
	<-busy
	go func() {
		_, err := b.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T("1"))}})
		done <- err
	}()
	time.Sleep(50 * time.Millisecond) // so that they are asked in this order
	go func() {
		if _, err := b.Apply(ctx, Change{Writes: []Write{Set("v", T("2"), 0), Put("v", T("f"), T("x"))}}); err == nil {
			done <- errors.New("a value took a field")
			return
		}
		done <- nil
	}()
	time.Sleep(50 * time.Millisecond)
	close(let)
	for range 3 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	was := all(t, b, "m").Rev
	apply(t, b, Put("m", T("f"), T("2")))
	if is := all(t, b, "m").Rev; is == was {
		t.Errorf("two states are %s", is)
	}
}
