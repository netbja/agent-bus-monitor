package backup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/service"
)

// fakeNative is a native broker that has the projects of files, by their content.
type fakeNative struct {
	t     *testing.T
	files map[string]string
	fails error // Restore's answer
	does  bool  // Restore replaces the file, though it fails
	mute  error // Done's
	hurt  string
	dirs  []string
	steps []string // the life's
}

func (f *fakeNative) Projects() ([]string, error) {
	var out []string
	for p := range f.files {
		out = append(out, p)
	}
	return out, nil
}

func (f *fakeNative) Dir() (string, error) {
	dir, err := os.MkdirTemp(f.t.TempDir(), "copies-")
	f.dirs = append(f.dirs, dir)
	return dir, err
}

func (f *fakeNative) Prepare(_ context.Context, path, project string, _ bool) (bus.RestoredCopy, error) {
	b, err := os.ReadFile(path)
	return bus.RestoredCopy{Kept: []string{project + ":" + string(b)}, Dropped: map[string]bus.KeyClass{project + ":quota": bus.KeyRuntime},
		ID: demoID, Restore: "this"}, err
}

func (f *fakeNative) Keys(context.Context, string) ([]string, string, error) {
	if f.hurt != "" {
		return nil, f.hurt, nil
	}
	return []string{"a", "b"}, "", nil
}

func (f *fakeNative) Restore(_ context.Context, project, path string, replace bool) error {
	if _, there := f.files[project]; there != replace {
		f.t.Errorf("replace %v, there %v", replace, there)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		f.t.Error(err)
	}
	if f.fails == nil || f.does {
		f.files[project] = string(b)
	}
	return f.fails
}

func (f *fakeNative) Done(context.Context, string, string) (bool, error) { return f.does, f.mute }

func (f *fakeNative) Live(context.Context, string) (string, error) { return "", nil }

func (f *fakeNative) Life(_ context.Context, _, id string, _ bool) (LifeStep, error) {
	if id != demoID {
		f.t.Errorf("the life of %q", id)
	}
	return nativeLife{f}, nil
}

type nativeLife struct{ f *fakeNative }

func (l nativeLife) step(s string)               { l.f.steps = append(l.f.steps, s) }
func (l nativeLife) Says() string                { return "" }
func (l nativeLife) Begin(context.Context) error { l.step("begin"); return nil }
func (l nativeLife) Undo() error                 { l.step("undo"); return nil }
func (l nativeLife) Taken(context.Context) (func(string) (string, error), error) {
	l.step("taken")
	return nil, nil
}

const demoID = "0123456789abcdef0123456789abcdef"

func newNativeWorld(t *testing.T) *restoreWorld {
	t.Helper()
	w := newRestoreWorld(t)
	p := plan(t, "demo", "redis")
	p.Native = []string{"demo"}
	p.SaveNative = func(_ context.Context, project string, w io.Writer) (string, error) {
		_, err := io.WriteString(w, "the file")
		return demoID, err
	}
	p.Dump = func(_ context.Context, project string) (bus.ProjectDump, error) {
		if project == "demo" {
			t.Error("a native project was read from Redis")
		}
		return bus.ProjectDump{Keys: []bus.DumpedKey{{Key: project + ":board", Type: "hash", Class: bus.KeyRecord, Dump: []byte("x")}}}, nil
	}
	dir := t.TempDir()
	res, err := Run(context.Background(), dir, p)
	if err != nil {
		t.Fatal(err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Errorf("left in the backups: %v", es)
	}
	if _, ok := res.Keys["demo"]; ok || res.Native["demo"] != 8 || len(res.Native) != 1 {
		t.Errorf("%+v", res)
	}
	w.archive = res.Path
	w.native = fakeNative{files: map[string]string{}}
	return w
}

// An older agentbus reads formats up to 1: it must refuse this archive.
func TestNativeFormat(t *testing.T) {
	w := newNativeWorld(t)
	b, err := os.ReadFile(w.archive)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ReadCoverage(bytes.NewReader(b))
	if err != nil || c.Format != 2 || !slices.Equal(c.Native, []string{"demo"}) {
		t.Errorf("%+v %v", c, err)
	}
	if m, err := Verify(bytes.NewReader(b)); err != nil || m.Format != 2 {
		t.Errorf("%+v %v", m, err)
	}
	if err := readFormat(3); err == nil {
		t.Error("a later format is read")
	}
}

func TestRestoreNative(t *testing.T) {
	refused := &broker.Error{Kind: broker.ErrFailed, Text: "the disk is full"}
	unknown := &broker.Error{Kind: broker.ErrUnknown, Text: "the connection was lost"}
	for name, c := range map[string]struct {
		o     RestoreOptions
		set   func(w *restoreWorld)
		ok    bool
		file  string // demo's, afterwards
		steps string
		says  string
	}{
		"absent":             {ok: true, file: "the file", steps: "begin taken", says: "native demo:quota: skip (runtime)"},
		"a dry run":          {o: RestoreOptions{DryRun: true}, ok: true, says: "native demo:the file: write"},
		"there":              {set: func(w *restoreWorld) { w.native.files["demo"] = "old" }, file: "old", says: "--force replaces it"},
		"on Redis":           {set: func(w *restoreWorld) { w.broker.keys["demo"] = map[string]string{"demo:board": "x"} }, says: "it is on Redis here (1 key)"},
		"forced":             {o: RestoreOptions{Force: true}, set: func(w *restoreWorld) { w.native.files["demo"] = "old" }, ok: true, file: "the file", steps: "begin taken", says: "demo.db.replaced"},
		"forced, a dry run":  {o: RestoreOptions{Force: true, DryRun: true}, set: func(w *restoreWorld) { w.native.files["demo"] = "old" }, ok: true, file: "old", says: "would replace its file"},
		"forced, not agreed": {o: RestoreOptions{Force: true}, set: func(w *restoreWorld) { w.native.files["demo"] = "old"; w.confirm = false }, file: "old", says: "not confirmed"},
		"forced, damaged": {o: RestoreOptions{Force: true}, set: func(w *restoreWorld) { w.native.files["demo"], w.native.hurt = "old", "row 3 missing" },
			ok: true, file: "the file", steps: "begin taken", says: "nobody can read what the file here holds, nor who is at work on it: row 3 missing"},
		"the broker refuses": {set: func(w *restoreWorld) { w.native.fails = refused }, steps: "begin undo", says: "the disk is full"},
		"the answer is lost, and it was done": {set: func(w *restoreWorld) { w.native.fails, w.native.does = unknown, true }, ok: true, file: "the file",
			steps: "begin taken", says: "demo: 1 key restored"},
		"the answer is lost, and it was not": {set: func(w *restoreWorld) { w.native.fails = unknown }, steps: "begin undo", says: "the connection was lost"},
		"the answer is lost, and the broker with it": {set: func(w *restoreWorld) { w.native.fails, w.native.mute = unknown, errors.New("nobody") },
			steps: "begin", says: "nobody can tell whether it was restored"},
	} {
		w := newNativeWorld(t)
		if c.set != nil {
			c.set(w)
		}
		c.o.Projects = []string{"demo"}
		rep, out, err := w.run(c.o)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := len(rep.Restored) == 1 && rep.Refused == 0; got != c.ok {
			t.Errorf("%s: %+v\n%s", name, rep, out)
		}
		if got := strings.Join(w.native.steps, " "); got != c.steps {
			t.Errorf("%s: steps %q, want %q", name, got, c.steps)
		}
		if w.native.files["demo"] != c.file || !strings.Contains(out, c.says) {
			t.Errorf("%s: file %q\n%s", name, w.native.files["demo"], out)
		}
		for _, d := range w.native.dirs {
			if _, err := os.Stat(d); err == nil {
				t.Errorf("%s: %s is left", name, d)
			}
		}
	}
}

// Each project of one archive goes to its own broker; keys of a Redis one never
// go beside a native project's file.
func TestRestoreBothBrokers(t *testing.T) {
	w := newNativeWorld(t)
	rep, out, err := w.run(RestoreOptions{})
	if err != nil || rep.Refused != 0 || len(w.broker.restored["redis"]) == 0 || len(w.broker.restored["demo"]) != 0 || w.native.files["demo"] != "the file" {
		t.Errorf("%v %+v\n%s", err, rep, out)
	}
	w = newNativeWorld(t)
	w.native.files["redis"] = "native"
	rep, out, err = w.run(RestoreOptions{Projects: []string{"redis"}, Force: true})
	if err != nil || rep.Refused != 1 || len(w.broker.restored["redis"]) != 0 || !strings.Contains(out, "the archive is of a Redis one") {
		t.Errorf("%v %+v\n%s", err, rep, out)
	}
}

// Another restore made the project native while this one waited for its lock.
func TestRestoreWhereItBecameNative(t *testing.T) {
	w := newNativeWorld(t)
	w.atLock = func() { w.native.files["redis"] = "native" }
	rep, out, err := w.run(RestoreOptions{Projects: []string{"redis"}})
	if err != nil || rep.Refused != 1 || len(w.broker.restored["redis"]) != 0 || !strings.Contains(out, "the archive is of a Redis one") {
		t.Errorf("%v %+v\n%s", err, rep, out)
	}
}

// writes calls first at its first write.
type writes struct{ first func() }

func (w *writes) Write(b []byte) (int, error) {
	if w.first != nil {
		w.first()
		w.first = nil
	}
	return len(b), nil
}

// A project deleted and made again while it is copied has another id: its history
// would go with the wrong copy.
func TestSaveNativeOfAnother(t *testing.T) {
	home, err := os.MkdirTemp("", "ab") // short, for the socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	paths, err := service.PathsFrom(func(k string) string { return map[string]string{"HOME": home}[k] })
	if err != nil {
		t.Fatal(err)
	}
	s, err := server.Listen(server.Config{Dir: paths.BrokerDir(), Build: "test", ValidProject: bus.ValidName,
		ProcStart: func(int) (uint64, error) { return 1, nil }, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	a := client.OpenAdmin(wire.Socket(paths.BrokerDir()), "test")
	t.Cleanup(func() { a.Close() })
	create := func(id string) {
		if err := a.Create(ctx, "demo", broker.Set("project-id", broker.T(id), 0)); err != nil {
			t.Error(err)
		}
	}
	create(demoID)
	save := saveNative(paths)
	if id, err := save(ctx, "demo", &writes{}); id != demoID || err != nil {
		t.Errorf("%q %v", id, err)
	}
	_, err = save(ctx, "demo", &writes{first: func() {
		if err := a.Delete(ctx, "demo"); err != nil {
			t.Error(err)
		}
		create(strings.Repeat("d", 32))
	}})
	if !errors.Is(err, bus.ErrOtherProject) {
		t.Error(err)
	}
}

// A project nobody can copy costs the others nothing: the archive does not cover
// it, and says so.
func TestRunLeavesOutWhatCannotBeCopied(t *testing.T) {
	p := plan(t, "demo", "hurt", "redis")
	p.Native = []string{"demo", "hurt"}
	p.SaveNative = func(_ context.Context, project string, w io.Writer) (string, error) {
		io.WriteString(w, "part")
		if project == "hurt" {
			return "", errors.New("row 3 missing")
		}
		return demoID, nil
	}
	dir := t.TempDir()
	res, err := Run(context.Background(), dir, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Err(); err == nil || !strings.Contains(err.Error(), "nothing of hurt") {
		t.Error(err)
	}
	b, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ReadCoverage(bytes.NewReader(b))
	if err != nil || !slices.Equal(c.Projects, []string{"demo", "redis"}) || !slices.Equal(c.Native, []string{"demo"}) || !slices.Equal(c.Unread, []string{"hurt"}) {
		t.Errorf("%+v %v", c, err)
	}
	m, err := Verify(bytes.NewReader(b))
	if err != nil || !slices.ContainsFunc(m.LeftOut, func(l LeftOut) bool {
		return l.Path == "native/hurt.db" && strings.Contains(l.Why, "row 3 missing")
	}) {
		t.Errorf("%+v %v", m.LeftOut, err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Errorf("left in the backups: %v", es)
	}

	p.Projects = []string{"hurt"}
	dir = t.TempDir()
	if _, err := Run(context.Background(), dir, p); err == nil || !strings.Contains(err.Error(), "row 3 missing") {
		t.Errorf("alone: %v", err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Errorf("alone, left: %v", es)
	}
}

func TestSweepKilled(t *testing.T) {
	dir := t.TempDir()
	for name, age := range map[string]time.Duration{".restore-old": 25 * time.Hour, ".restore-new": time.Hour, "other": 48 * time.Hour} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Join(path, "in"), 0o700); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	SweepKilled(dir, ".restore-*")
	es, _ := os.ReadDir(dir)
	if len(es) != 2 || es[0].Name() != ".restore-new" || es[1].Name() != "other" {
		t.Errorf("%v", es)
	}
}
