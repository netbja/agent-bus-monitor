package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/backup"
	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/service"
)

const nativeID = "0123456789abcdef0123456789abcdef"

// nativeWorld is a restoreWorld whose home has a native broker too, with the
// project "nat".
type nativeWorld struct {
	*restoreWorld
	t     *testing.T
	admin *client.Admin
	c     *client.Client
	paths service.Paths
}

func newNativeWorld(t *testing.T) *nativeWorld {
	t.Helper()
	w := &nativeWorld{restoreWorld: newRestoreCmdWorld(t), t: t}
	for _, k := range []string{"XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(k, "")
	}
	t.Setenv("HOME", w.Home) // internal/life reads the process's
	var err error
	if w.paths, err = service.PathsFrom(w.D.Getenv); err != nil {
		t.Fatal(err)
	}
	s, err := server.Listen(server.Config{Dir: w.paths.BrokerDir(), Build: "test", ValidProject: bus.ValidName,
		ProcStart: func(int) (uint64, error) { return 1, nil }, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	w.admin = client.OpenAdmin(wire.Socket(w.paths.BrokerDir()), "test")
	w.c = client.Open(wire.Socket(w.paths.BrokerDir()), "nat", "test")
	t.Cleanup(func() {
		w.admin.Close()
		w.c.Close()
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	w.make(nativeID)
	return w
}

func (w *nativeWorld) make(id string) {
	w.t.Helper()
	set := func(k broker.Key, v string, expiry time.Duration) broker.Write {
		return broker.Set(k, broker.T(v), expiry)
	}
	keep := broker.AppendOptions{Keep: broker.KeepAll}
	if err := w.admin.Create(context.Background(), "nat", set("project-id", id, 0), set("project-copy", strings.Repeat("c", 32), 0),
		broker.Put("board", broker.T("t1"), broker.T("archived")), set("pause", "x", 0), set("health:daily", "x", time.Hour),
		broker.Append("cmd", keep, broker.F("a", "1")), broker.Append("cmd", keep, broker.F("a", "2"))); err != nil {
		w.t.Fatal(err)
	}
}

func (w *nativeWorld) backup() {
	w.t.Helper()
	code, out, errw := runBackupWorld(w.backupWorld, "--project", "nat", "--project", w.B.Project())
	if code != 0 || !strings.Contains(out, "nat: its file on the native broker") {
		w.t.Fatalf("backup: %d %s %s", code, out, errw)
	}
	list, err := backup.List(w.Dir(), "h1")
	if err != nil || !slices.Equal(list[0].Coverage.Native, []string{"nat"}) {
		w.t.Fatalf("%+v %v", list, err)
	}
	w.archive = list[0].Path
}

func (w *nativeWorld) change(ws ...broker.Write) {
	w.t.Helper()
	if _, err := w.c.Apply(context.Background(), broker.Change{Writes: ws}); err != nil {
		w.t.Fatal(err)
	}
}

func (w *nativeWorld) board() string {
	w.t.Helper()
	s, err := w.c.Get(context.Background(), broker.All("board"))
	if err != nil {
		return err.Error()
	}
	return s.Found[0].Fields["t1"]
}

// want restores with args and checks the answer, and the board afterwards.
func (w *nativeWorld) want(what string, code int, says, board string, args ...string) string {
	w.t.Helper()
	got, out := w.restore(append([]string{w.archive, "--project", "nat"}, args...)...)
	if got != code || !strings.Contains(out, says) {
		w.t.Fatalf("%s: %d\n%s", what, got, out)
	}
	if b := w.board(); !strings.Contains(b, board) {
		w.t.Fatalf("%s: the board has %q", what, b)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(w.paths.BrokerDir()), ".restore-*")); left != nil {
		w.t.Errorf("%s: left %v", what, left)
	}
	return out
}

func TestNativeBackupAndRestore(t *testing.T) {
	w, ctx := newNativeWorld(t), context.Background()
	hist := filepath.Join(w.paths.StateDir("nat"), "history", nativeID)
	if err := os.MkdirAll(hist, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, out, errw := runBackupWorld(w.backupWorld, "--project", "nat", "--dry-run"); code != 0 || !strings.Contains(out, "its file on the native broker (") {
		t.Fatalf("%d %s %s", code, out, errw)
	}
	w.backup()
	const old = "changed since"
	w.change(broker.Put("board", broker.T("t1"), broker.T(old)))
	w.want("there", 1, "--force replaces it", old)
	w.answer = "n\n"
	w.want("no", 1, "not confirmed", old, "--force")
	w.want("a dry run", 0, "would replace its file", old, "--force", "--dry-run")
	w.change(broker.Set("dispatch", broker.T("tok"), 0))
	w.want("a lease", 1, "nat:dispatch (a lease) is held", old, "--force", "--yes")
	w.change(broker.Drop("dispatch"))
	w.answer = "y\n"
	w.want("yes", 0, "nat.db.replaced", "archived", "--force")
	if _, err := os.Stat(w.paths.BrokerFile("nat") + ".replaced"); err != nil {
		t.Error(err)
	}

	if err := w.admin.Delete(ctx, "nat"); err != nil {
		t.Fatal(err)
	}
	c, _ := w.D.Dial()
	t.Cleanup(func() { bus.DeleteProject(context.Background(), c, "nat") })
	if err := c.Redis().Set(ctx, bus.BoardKey("nat"), "x", 0).Err(); err != nil {
		t.Fatal(err)
	}
	w.want("on Redis too", 1, "it is on Redis here (1 key)", "no project", "--force", "--yes")
	c.Redis().Del(ctx, bus.BoardKey("nat"))
	out := w.want("absent", 0, "native nat:pause: skip (runtime)", "archived")
	if !strings.Contains(out, "nat: 3 keys restored") { // the id, the board and cmd
		t.Errorf("%s", out)
	}
	s, err := w.c.Get(ctx, broker.Value("project-id"), broker.Value("project-copy"), broker.Value("pause"), broker.Value("health:daily"),
		broker.Tail("cmd"), broker.All("restored"))
	if err != nil {
		t.Fatal(err)
	}
	f := s.Found
	if f[0].Value != nativeID || !bus.ValidProjectID(f[1].Value) || f[1].Value == strings.Repeat("c", 32) || f[2].Exists || f[3].Exists ||
		f[4].Last.Fields["a"] != "2" || f[5].Fields["nat:cmd"] != f[4].Last.ID || f[5].Fields["at"] == "" {
		t.Errorf("%+v", f)
	}
	mark, err := os.ReadFile(filepath.Join(w.paths.StateDir("nat"), "life"))
	if err != nil || !strings.Contains(string(mark), f[1].Value) {
		t.Errorf("the mark: %s %v", mark, err)
	}
	w.want("with what runs", 0, "native nat:pause: write", "archived", "--with-runtime", "--force", "--yes")
}

// A restore is what a damaged project needs: neither its file nor what cannot be
// read of it stands in the way. Another life's files on this machine still do.
func TestRestoreOverADamagedFile(t *testing.T) {
	w, ctx := newNativeWorld(t), context.Background()
	w.backup()
	hurt := func() {
		t.Helper()
		if err := w.admin.Delete(ctx, "nat"); err != nil { // the broker lets go of it
			t.Fatal(err)
		}
		if err := os.WriteFile(w.paths.BrokerFile("nat"), []byte("no project"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w.want("a mark", 0, "restored", "archived", "--force", "--yes")
	hurt()
	w.want("not asked", 1, "--force replaces it", "")
	w.want("damaged", 0, "it does not open", "archived", "--force", "--yes")

	if err := w.admin.Delete(ctx, "nat"); err != nil {
		t.Fatal(err)
	}
	w.make(strings.Repeat("d", 32))
	w.backup() // of another life
	hurt()
	w.want("another life", 1, "refused", "", "--force", "--yes")
	if got, err := os.ReadFile(w.paths.BrokerFile("nat")); err != nil || string(got) != "no project" {
		t.Errorf("%q %v", got, err)
	}
}

// The host's scope has the native projects.
func TestHostProjectsNative(t *testing.T) {
	w := newNativeWorld(t)
	c, _ := w.D.Dial()
	w.D.Projects = nil
	got, err := w.D.HostProjects(context.Background(), c, filepath.Join(w.Home, ".config", "agentbus", "projects"))
	if err != nil || !slices.Contains(got, "nat") || !slices.Contains(got, w.B.Project()) {
		t.Errorf("%v %v", got, err)
	}
}

// A damaged project fails the run and is named; the healthy one has its archive.
func TestBackupBesideADamagedProject(t *testing.T) {
	w := newNativeWorld(t)
	if err := w.admin.Delete(context.Background(), "nat"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.paths.BrokerFile("nat"), []byte("no project"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--project", "nat", "--project", w.B.Project()}
	if code, out, errw := runBackupWorld(w.backupWorld, append(args, "--dry-run")...); code != 1 || !strings.Contains(errw, "nat would be left out") || !strings.Contains(out, w.B.Project()+": ") {
		t.Errorf("dry run: %d %s %s", code, out, errw)
	}
	code, out, errw := runBackupWorld(w.backupWorld, args...)
	if code != 1 || !strings.Contains(errw, "holds nothing of nat") || !strings.Contains(out, "left out: native/nat.db") {
		t.Errorf("%d %s %s", code, out, errw)
	}
	list, err := backup.List(w.Dir(), "h1")
	if err != nil || !slices.Equal(list[0].Coverage.Projects, []string{w.B.Project()}) || !slices.Equal(list[0].Coverage.Unread, []string{"nat"}) {
		t.Errorf("%+v %v", list, err)
	}
}

// A backup of native projects alone needs no Redis; one of any other does.
func TestNativeBackupWithoutRedis(t *testing.T) {
	w := newNativeWorld(t)
	redis := w.B.Project()
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1?max_retries=-1")
	w.D.Dial = func() (*bus.Conn, error) { return bus.Connect("") }
	if code, out, errw := runBackupWorld(w.backupWorld, "--project", "nat", "--project", redis); code != 1 || !strings.Contains(errw, "the broker:") {
		t.Errorf("%d %s %s", code, out, errw)
	}
	if code, out, errw := runBackupWorld(w.backupWorld, "--project", "nat"); code != 0 {
		t.Fatalf("%d %s %s", code, out, errw)
	}
	list, err := backup.List(w.Dir(), "h1")
	if err != nil || !slices.Equal(list[0].Coverage.Native, []string{"nat"}) {
		t.Fatalf("%+v %v", list, err)
	}
	w.archive = list[0].Path
	w.change(broker.Put("board", broker.T("t1"), broker.T("changed since")))
	w.answer = "y"
	w.want("restored without Redis", 0, "", "archived", "--force")
}
