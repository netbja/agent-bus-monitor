package server

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

func admins(t *testing.T, cfg Config) *client.Admin {
	t.Helper()
	a := client.OpenAdmin(wire.Socket(cfg.Dir), "test")
	t.Cleanup(func() { a.Close() })
	return a
}

// reader opens demo's journal j for the reader r, which has had all of it.
func reader(t *testing.T, cfg Config, c *client.Client) {
	t.Helper()
	if _, err := c.Apply(ctx, Change{Writes: []Write{Append("j", AppendOptions{Keep: KeepAll}, F("a", "0"))}}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+ProjectFile(cfg.Dir, "demo")+"?mode=rw&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	engine{c, db}.OpenReader(t, "j", "r")
	x, err := c.Take(ctx, TakeRequest{Journal: "j", Reader: "r", Consumer: "c", Lease: ValueIs("lease", "tok")})
	if err == nil {
		err = c.Ack(ctx, AckRequest{Journal: "j", Reader: "r", ID: x.ID})
	}
	if err != nil {
		t.Fatal(err)
	}
}

func files(t *testing.T, cfg Config) string {
	t.Helper()
	list, err := os.ReadDir(cfg.Dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range list {
		if n := f.Name(); !strings.HasPrefix(n, "broker.") && n != ".gitignore" && !strings.HasSuffix(n, "-wal") && !strings.HasSuffix(n, "-shm") {
			out = append(out, n)
		}
	}
	return strings.Join(out, " ")
}

func TestCreateAndDelete(t *testing.T) {
	cfg := config(shortDir(t))
	start(t, cfg)
	a := admins(t, cfg)
	if err := a.Create(ctx, "demo", Set("project-id", T("x1"), 0)); err != nil {
		t.Fatal(err)
	}
	c := open(t, cfg, "demo")
	if s, err := c.Get(ctx, Value("project-id")); err != nil || s.Found[0].Value != "x1" {
		t.Errorf("%+v %v", s, err)
	}
	put(t, c, "kept")
	if err := a.Create(ctx, "demo"); !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), "there already") {
		t.Errorf("over a project: %v", err)
	}
	if got := field(t, c); got != "kept" {
		t.Errorf("m is %q", got)
	}
	if err := a.Create(ctx, "../x"); !errors.Is(err, ErrInvalid) {
		t.Errorf("an odd name: %v", err)
	}
	if err := a.Create(ctx, "bad", Add("n", "f", 1), Append("n", AppendOptions{Keep: KeepAll}, F("a", "1"))); err == nil {
		t.Error("a first change that fails made a project")
	}
	list, err := a.Projects(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "demo" || list[0].Bytes == 0 {
		t.Errorf("projects: %+v %v", list, err)
	}

	if _, err := c.Apply(ctx, Change{Writes: []Write{Set("lease", T("tok"), 0)}}); err != nil {
		t.Fatal(err)
	}
	reader(t, cfg, c)
	// One who waits there is told that the project has gone, and its writes make
	// nothing.
	waited := make(chan error, 1)
	go func() {
		_, err := c.Take(ctx, TakeRequest{Journal: "j", Reader: "r", Consumer: "c", Lease: ValueIs("lease", "tok"), Wait: time.Minute})
		waited <- err
	}()
	time.Sleep(100 * time.Millisecond)
	if err := a.Delete(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-waited:
		if !errors.Is(err, ErrNoProject) {
			t.Errorf("a wait: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("a wait goes on in a deleted project")
	}
	if _, err := c.Apply(ctx, Change{Writes: []Write{Set("v", T("1"), 0)}}); !errors.Is(err, ErrNoProject) {
		t.Errorf("a late write: %v", err)
	}
	if err := a.Delete(ctx, "demo"); !errors.Is(err, ErrNoProject) {
		t.Errorf("deleted twice: %v", err)
	}
	if got := files(t, cfg); got != "" {
		t.Errorf("left: %s", got)
	}
}

// An empty project alone is deleted by DeleteEmpty, its expired records counting for
// none; another goes on as it was.
func TestDeleteEmpty(t *testing.T) {
	cfg, _ := demo(t)
	a, c := admins(t, cfg), open(t, cfg, "demo")
	put(t, c, "kept")
	if err := a.DeleteEmpty(ctx, "demo"); !errors.Is(err, ErrConflict) {
		t.Errorf("%v", err)
	}
	if got := field(t, c); got != "kept" {
		t.Errorf("m is %q", got)
	}
	rs, err := c.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	change := Change{Writes: []Write{Set("soon", T("1"), 50*time.Millisecond)}}
	for _, r := range rs {
		change.Writes = append(change.Writes, Drop(r.Key))
	}
	if _, err := c.Apply(ctx, change); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := a.DeleteEmpty(ctx, "demo"); err != nil {
		t.Error(err)
	}
	if got := files(t, cfg); got != "" {
		t.Errorf("left: %s", got)
	}
	if err := a.DeleteEmpty(ctx, "demo"); !errors.Is(err, ErrNoProject) {
		t.Errorf("deleted twice: %v", err)
	}
	if err := a.DeleteEmpty(ctx, "../x"); !errors.Is(err, ErrInvalid) {
		t.Errorf("an odd name: %v", err)
	}
}

// Of two who delete a project at once, the second is told that there is none.
func TestDeleteTogether(t *testing.T) {
	cfg := config(shortDir(t))
	start(t, cfg)
	a, b := admins(t, cfg), admins(t, cfg)
	for range 50 {
		if err := a.Create(ctx, "demo"); err != nil {
			t.Fatal(err)
		}
		other := make(chan error, 1)
		go func() { other <- b.DeleteEmpty(ctx, "demo") }()
		mine, others := a.DeleteEmpty(ctx, "demo"), <-other
		if mine != nil {
			mine, others = others, mine
		}
		if mine != nil || !errors.Is(others, ErrNoProject) {
			t.Fatalf("%v and %v", mine, others)
		}
	}
}

// A copy taken while others write is of one instant, and a restore changes the
// project under those who use it.
func TestSaveAndRestore(t *testing.T) {
	cfg, _ := demo(t)
	a, c := admins(t, cfg), open(t, cfg, "demo")
	put(t, c, "one")
	// More than one part.
	if _, err := c.Apply(ctx, Change{Writes: []Write{Set("big", T(strings.Repeat("x", 3<<20)), 0)}}); err != nil {
		t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := c.Apply(ctx, Change{Writes: []Write{Append("j", AppendOptions{Keep: KeepAll}, F("a", "1")), Add("m", "n", 1)}}); err != nil {
				t.Errorf("a write beside a copy or a restore: %v", err)
				return
			}
		}
	}()
	time.Sleep(50 * time.Millisecond)
	var out bytes.Buffer
	if err := c.SaveTo(ctx, &out); err != nil {
		t.Fatal(err)
	}
	put(t, c, "two")

	restore := func(b []byte, project string, replace bool) error {
		return a.Restore(ctx, project, bytes.NewReader(b), replace)
	}
	if err := restore(out.Bytes(), "demo", false); err == nil || !strings.Contains(err.Error(), "there already") {
		t.Errorf("over a project, not asked: %v", err)
	}
	if err := restore(out.Bytes(), "other", false); err == nil || !strings.Contains(err.Error(), `it is project "demo"`) {
		t.Errorf("another project's file: %v", err)
	}
	if err := restore(out.Bytes()[:out.Len()-5000], "demo", true); err == nil {
		t.Error("a file cut short was accepted")
	}
	if err := restore(nil, "demo", true); !errors.Is(err, ErrInvalid) {
		t.Errorf("no file: %v", err)
	}
	broken := errors.New("broken")
	if err := a.Restore(ctx, "demo", io.MultiReader(bytes.NewReader(out.Bytes()[:2<<20]), failing{broken}), true); !errors.Is(err, broken) {
		t.Errorf("a file that does not read: %v", err)
	}
	if got := field(t, c); got != "two" {
		t.Errorf("a refused restore changed the project: m is %q", got)
	}
	if err := restore(out.Bytes(), "demo", true); err != nil {
		t.Fatal(err)
	}
	close(stop)
	<-done
	if got := field(t, c); got != "one" {
		t.Errorf("m is %q", got)
	}
	s, err := c.Get(ctx, All("m"))
	if err != nil {
		t.Fatal(err)
	}
	es, err := c.Read(ctx, ReadRequest{Range: &Range{Journal: "j"}})
	if err != nil || fmt.Sprint(len(es)) != s.Found[0].Fields["n"] {
		t.Errorf("%d entries for n=%s, %v", len(es), s.Found[0].Fields["n"], err)
	}
	if list, err := a.Projects(ctx); err != nil || list[0].Kept < 3<<20 {
		t.Errorf("the one replaced is not counted: %+v %v", list, err)
	}
	if got := files(t, cfg); got != "demo.db demo.db.replaced" {
		t.Errorf("left: %s", got)
	}
	// On a project that is not there.
	if err := a.Delete(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if err := restore(out.Bytes(), "demo", false); err != nil {
		t.Fatal(err)
	}
	if got := field(t, c); got != "one" {
		t.Errorf("m is %q", got)
	}
	if got := files(t, cfg); got != "demo.db" {
		t.Errorf("left: %s", got)
	}
}

type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

// One who waits for an entry goes on waiting in the project restored, no longer
// than asked.
func TestAWaitGoesThroughARestore(t *testing.T) {
	cfg, _ := demo(t)
	a, c := admins(t, cfg), open(t, cfg, "demo")
	if _, err := c.Apply(ctx, Change{Writes: []Write{Set("lease", T("tok"), 0)}}); err != nil {
		t.Fatal(err)
	}
	reader(t, cfg, c)
	var out bytes.Buffer
	if err := c.SaveTo(ctx, &out); err != nil {
		t.Fatal(err)
	}
	type taken struct {
		t    *Taken
		es   []Entry
		err  error
		took time.Duration
	}
	served, over := make(chan taken, 1), make(chan taken, 1)
	began := time.Now()
	go func() {
		x, err := c.Take(ctx, TakeRequest{Journal: "j", Reader: "r", Consumer: "c", Lease: ValueIs("lease", "tok"), Wait: time.Minute})
		served <- taken{t: x, err: err}
	}()
	go func() {
		es, err := c.Read(ctx, ReadRequest{After: []From{{Journal: "none"}}, Wait: 1500 * time.Millisecond})
		over <- taken{es: es, err: err, took: time.Since(began)}
	}()
	time.Sleep(time.Second)
	if err := a.Restore(ctx, "demo", &out, true); err != nil {
		t.Fatal(err)
	}
	if _, err := open(t, cfg, "demo").Apply(ctx, Change{Writes: []Write{Append("j", AppendOptions{Keep: KeepAll}, F("a", "after"))}}); err != nil {
		t.Fatal(err)
	}
	if x := <-served; x.err != nil || x.t == nil || x.t.Fields["a"] != "after" {
		t.Errorf("%+v %v", x.t, x.err)
	}
	if x := <-over; x.err != nil || len(x.es) != 0 || x.took < 1400*time.Millisecond || x.took > 2300*time.Millisecond {
		t.Errorf("a wait of 1.5 s: %+v", x)
	}
}

func TestInspect(t *testing.T) {
	cfg, _ := demo(t)
	a := admins(t, cfg)
	put(t, open(t, cfg, "demo"), strings.Repeat("x", 5000))
	got, err := a.Inspect(ctx, "demo")
	if err != nil || got.Damage != "" || got.Bytes == 0 || len(got.Largest) != 1 || got.Largest[0] != (wire.Sized{Key: "m", Bytes: 5001}) {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := a.Inspect(ctx, "none"); !errors.Is(err, ErrNoProject) {
		t.Errorf("no project: %v", err)
	}
}

func TestWatch(t *testing.T) {
	cfg, stop := demo(t)
	a := admins(t, cfg)
	if err := a.Create(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	c, o := open(t, cfg, "demo"), open(t, cfg, "other")
	watch := func(since int64, wait time.Duration, want ...string) int64 {
		t.Helper()
		got, err := a.Watch(ctx, since, wait)
		if err != nil || !slices.Equal(got.Projects, want) {
			t.Errorf("%v %v, want %v", got.Projects, err, want)
		}
		return got.Until
	}
	at := watch(0, 0, "demo", "other")
	if again := watch(at, 0); again != at {
		t.Errorf("nothing changed, and the count went from %d to %d", at, again)
	}
	if _, err := c.Get(ctx, All("m")); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	watch(at, 1200*time.Millisecond)
	if d := time.Since(began); d < 1100*time.Millisecond || d > 3*time.Second {
		t.Errorf("a wait of 1.2 s took %v", d)
	}
	time.AfterFunc(1200*time.Millisecond, func() { put(t, c, "1") })
	at = watch(at, 20*time.Second, "demo")
	// What comes within a second is told once.
	began = time.Now()
	var wg sync.WaitGroup
	for _, c := range []*client.Client{c, o} {
		wg.Add(1)
		go func() { defer wg.Done(); put(t, c, "2"); time.Sleep(200 * time.Millisecond); put(t, c, "3") }()
	}
	at = watch(at, 20*time.Second, "demo", "other")
	if d := time.Since(began); d > 5*time.Second {
		t.Errorf("told after %v", d)
	}
	wg.Wait()
	if err := a.Delete(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	at = watch(at, 20*time.Second, "other")
	// What was refused changed nothing, and one who begins hears of no project that
	// has gone.
	if err := a.Create(ctx, "demo"); err == nil {
		t.Error("made twice")
	}
	if err := a.Restore(ctx, "demo", strings.NewReader("not a project"), true); err == nil {
		t.Error("a file that is none was restored")
	}
	var copied bytes.Buffer
	if err := c.SaveTo(ctx, &copied); err != nil {
		t.Fatal(err)
	}
	if err := a.Restore(ctx, "demo", &copied, false); err == nil {
		t.Error("restored over a project, not asked")
	}
	watch(at, 0)
	watch(0, 0, "demo")
	// The next broker does not know what changed before it.
	stop()
	start(t, cfg)
	watch(at, 20*time.Second, "demo")
}

// What a broker killed at work leaves: its next one removes the temporary files,
// and ends a restore by giving back the file it had moved.
func TestTidy(t *testing.T) {
	cfg, stop := demo(t)
	put(t, open(t, cfg, "demo"), "one")
	stop()
	path := ProjectFile(cfg.Dir, "demo")
	if err := os.Rename(path, sqlitebroker.ReplacedPath(path)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.Dir, sqlitebroker.TemporaryPrefix+"1"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	gone := ProjectFile(cfg.Dir, "gone") // its deletion was cut short
	for _, f := range []string{gone + "-wal", gone + "-shm"} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	start(t, cfg)
	if err := admins(t, cfg).Create(ctx, "gone"); err != nil {
		t.Error(err)
	} else if err := admins(t, cfg).Delete(ctx, "gone"); err != nil {
		t.Error(err)
	}
	if got := field(t, open(t, cfg, "demo")); got != "one" {
		t.Errorf("m is %q", got)
	}
	if got := files(t, cfg); got != "demo.db" {
		t.Errorf("left: %s", got)
	}
}

// A directory is a name, not a pattern: a broker touches no other's.
func TestADirectoryWithAPattern(t *testing.T) {
	root := filepath.Dir(shortDir(t))
	cfg, other := config(filepath.Join(root, "b[1]")), filepath.Join(root, "b1")
	kept := filepath.Join(other, sqlitebroker.TemporaryPrefix+"1")
	for _, d := range []string{cfg.Dir, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, sqlitebroker.TemporaryPrefix+"1"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	start(t, cfg)
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("another directory's file: %v", err)
	}
	if got := files(t, cfg); got != "" {
		t.Errorf("left: %s", got)
	}
	a := admins(t, cfg)
	if err := a.Create(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if list, err := a.Projects(ctx); err != nil || len(list) != 1 {
		t.Errorf("projects: %+v %v", list, err)
	}
}

// A wait is no longer for the time its project's file took to be opened.
func TestAWaitCountsTheOpening(t *testing.T) {
	cfg := config(shortDir(t))
	s, err := Listen(cfg)
	if err != nil {
		t.Fatal(err)
	}
	serve, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- s.Serve(serve) }()
	defer func() { cancel(); <-done }()
	if err := admins(t, cfg).Create(ctx, "demo", Append("j", AppendOptions{Keep: KeepAll}, F("a", "1"))); err != nil {
		t.Fatal(err)
	}
	c := open(t, cfg, "demo")
	if _, err := c.List(ctx, ""); err != nil {
		t.Fatal(err)
	}
	for journal, want := range map[Key]int{"none": 0, "j": 1} {
		p := s.hold("demo")
		p.mu.Lock()
		time.AfterFunc(1300*time.Millisecond, p.mu.Unlock)
		began := time.Now()
		es, err := c.Read(ctx, ReadRequest{After: []From{{Journal: journal}}, Wait: time.Second})
		if took := time.Since(began); err != nil || len(es) != want || took > 1800*time.Millisecond {
			t.Errorf("%s: %d entries after %v, %v", journal, len(es), took, err)
		}
		s.leave("demo", p)
	}
}

// A project whose file does not open is said damaged; the others are not touched.
func TestInspectAFileThatDoesNotOpen(t *testing.T) {
	cfg, _ := demo(t)
	if err := os.WriteFile(ProjectFile(cfg.Dir, "hurt"), []byte("no project"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := admins(t, cfg)
	if got, err := a.Inspect(ctx, "hurt"); err != nil || !strings.Contains(got.Damage, "does not open") || got.Bytes == 0 {
		t.Errorf("%+v %v", got, err)
	}
	if got, err := a.Inspect(ctx, "demo"); err != nil || got.Damage != "" {
		t.Errorf("%+v %v", got, err)
	}
}

// An upload whose client leaves is worth nothing.
func TestAnUploadLeft(t *testing.T) {
	cfg, _ := demo(t)
	r := dial(t, cfg)
	r.ask(t, `{"op":"hello","hello":{"protocol":1,"project":"","build":"t"}}`)
	if a := r.ask(t, `{"op":"part","part":"AAAA"}`); a != "{}\n" && a != "{}" {
		t.Errorf("a part: %q", a)
	}
	if got := files(t, cfg); !strings.Contains(got, sqlitebroker.TemporaryPrefix) {
		t.Errorf("no file is received: %s", got)
	}
	if a := r.ask(t, `{"op":"restore","restore":{"project":"demo","bytes":4,"replace":true}}`); !strings.Contains(a, "3 bytes of 4") {
		t.Errorf("a byte is missing: %s", a)
	}
	r.ask(t, `{"op":"part","part":"AAAA"}`)
	r.Close()
	for end := time.Now().Add(5 * time.Second); files(t, cfg) != "demo.db"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("left: %s", files(t, cfg))
		}
	}
}

// One who stops reading a copy is let go, and the project is not held.
func TestACopyNotRead(t *testing.T) {
	cfg := config(shortDir(t))
	cfg.Slow = 300 * time.Millisecond
	start(t, cfg)
	a := admins(t, cfg)
	if err := a.Create(ctx, "demo", Set("big", T(strings.Repeat("x", 8<<20)), 0)); err != nil {
		t.Fatal(err)
	}
	r := dial(t, cfg)
	r.ask(t, hello)
	if _, err := r.Write([]byte(`{"op":"save"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	// The copy is there while it is sent, and goes once the server gives up.
	for _, sending := range []bool{true, false} {
		for end := time.Now().Add(20 * time.Second); strings.Contains(files(t, cfg), sqlitebroker.TemporaryPrefix) != sending; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("sending %v: %s", !sending, files(t, cfg))
			}
		}
	}
	if b, err := io.ReadAll(r.r); bytes.Contains(b, []byte("closing")) || bytes.Contains(b, []byte("saved")) {
		t.Errorf("a cut copy goes on, or reads as whole: %d bytes, %v", len(b), err)
	}
	if got := files(t, cfg); got != "demo.db" {
		t.Errorf("left: %s", got)
	}
	put(t, open(t, cfg, "demo"), "1")
}

// Any page overwritten is said damaged, whether the file opens or not, and what
// is damaged can be deleted.
func TestInspectAnyPageDamaged(t *testing.T) {
	cfg, _ := demo(t)
	c := open(t, cfg, "demo")
	var fs []Pair
	for i := range 200 {
		fs = append(fs, F(fmt.Sprint("name", i), strings.Repeat("v", 100)))
	}
	if _, err := c.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T("v")), Append("j", AppendOptions{Keep: KeepAll}, fs...)}}); err != nil {
		t.Fatal(err)
	}
	var whole bytes.Buffer
	if err := c.SaveTo(ctx, &whole); err != nil {
		t.Fatal(err)
	}
	a := admins(t, cfg)
	pages := whole.Len() / 4096
	if pages < 10 {
		t.Fatalf("%d pages", pages)
	}
	for page := range pages {
		if err := a.Delete(ctx, "demo"); err != nil {
			t.Fatal(err)
		}
		hurt := bytes.Clone(whole.Bytes())
		copy(hurt[page*4096:], bytes.Repeat([]byte{0xff}, 4096))
		if err := os.WriteFile(ProjectFile(cfg.Dir, "demo"), hurt, 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := a.Inspect(ctx, "demo"); err != nil || got.Damage == "" {
			t.Errorf("page %d: %+v %v", page+1, got, err)
		}
	}
}

// An inspection that finds the file closed by a restore looks at the new one.
func TestInspectBesideRestores(t *testing.T) {
	cfg, _ := demo(t)
	a, c := admins(t, cfg), open(t, cfg, "demo")
	put(t, c, "one")
	var whole bytes.Buffer
	if err := c.SaveTo(ctx, &whole); err != nil {
		t.Fatal(err)
	}
	over := make(chan struct{})
	var looking sync.WaitGroup
	for range 4 {
		b := admins(t, cfg)
		looking.Go(func() {
			for {
				select {
				case <-over:
					return
				default:
				}
				if got, err := b.Inspect(ctx, "demo"); err != nil || got.Damage != "" {
					t.Errorf("%+v %v", got, err)
					return
				}
			}
		})
	}
	for range 30 {
		if err := a.Restore(ctx, "demo", bytes.NewReader(whole.Bytes()), true); err != nil {
			t.Error(err)
			break
		}
	}
	close(over)
	looking.Wait()
}

// A restore whose client has gone changes nothing: it may have looked already, and
// told the person that nothing was done.
func TestARestoreNobodyWaitsFor(t *testing.T) {
	cfg := config(shortDir(t))
	s, err := Listen(cfg)
	if err != nil {
		t.Fatal(err)
	}
	serve, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- s.Serve(serve) }()
	defer func() { stop(); <-done }()
	if err := admins(t, cfg).Create(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	c := open(t, cfg, "demo")
	put(t, c, "before")
	path := filepath.Join(cfg.Dir, sqlitebroker.TemporaryPrefix+"copy")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SaveTo(ctx, f); err != nil {
		t.Fatal(err)
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		t.Fatal(err)
	}
	put(t, c, "after")
	here, gone := context.WithCancel(ctx)
	gone()
	if err := s.restore(here, &wire.Restore{Project: "demo", Bytes: size, Replace: true}, f); err == nil {
		t.Error("restored")
	}
	if got := field(t, c); got != "after" {
		t.Errorf("m is %q", got)
	}
}
