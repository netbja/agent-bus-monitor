package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/backup"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/history"
	"github.com/netbja/agent-bus-monitor/internal/cmdtest"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// project-lifecycle §2.5 on a broker, with the commands and the dispatcher.

const (
	leftoverWords = "leftover: a third project's words"
	afterWords    = "restored: the first words since"
)

// goOn is the restored project at work again: a message, and its dispatcher.
func goOn(t *testing.T, p *cmdtest.ReusedProject) {
	t.Helper()
	if _, err := p.B.TypedCmd(context.Background(), p.Person, "master", afterWords); err != nil {
		t.Fatal(err)
	}
	p.Dispatch(t)
	p.Roll(t)
}

// personEnv is the test's directories in a person's shell: a backup and a
// restore are the person's acts, and an agent may run this suite.
func personEnv(k string) string {
	switch {
	case k == "AGENTBUS_SERVICE_MANAGER":
		return "none"
	case k == "HOME" || strings.HasPrefix(k, "XDG_"):
		return os.Getenv(k)
	}
	return ""
}

func restoreReused(t *testing.T, p *cmdtest.ReusedProject, archive string, args ...string) string {
	t.Helper()
	out, code := restoreOver(t, p, p.R, archive, args...)
	if code != 0 {
		t.Fatalf("restore: exit %d\n%s", code, out)
	}
	return out
}

// restoreOver is a restore on the connection given.
func restoreOver(t *testing.T, p *cmdtest.ReusedProject, r *redis.Client, archive string, args ...string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	code := runRestore(context.Background(), append([]string{archive, "--project", p.Name}, args...), "", restoreDepsOn(p, r), &out, &out)
	return out.String(), code
}

func restoreDepsOn(p *cmdtest.ReusedProject, r *redis.Client) restoreDeps {
	return restoreDeps{
		Getenv:    personEnv,
		Dial:      func() (*bus.Conn, error) { return bus.OnRedis(r), nil },
		Terms:     func(string) ([]termhost.Term, error) { return nil, nil },
		ProcStart: func(pid int) (uint64, error) { return 0, fmt.Errorf("pid %d: %w", pid, dispatch.ErrNoProcess) },
		Lock:      func(string) (func(), error) { return func() {}, nil },
		Services:  func() (service.Manager, string) { return nil, "none" },
		Stdin:     strings.NewReader(""),
	}
}

// backUp is the project's backup by the command, on the connection given, and
// what it says.
func backUp(t *testing.T, p *cmdtest.ReusedProject, r *redis.Client) (archive, says string) {
	t.Helper()
	out := t.TempDir()
	var log bytes.Buffer
	d := backup.Deps{Getenv: personEnv, Now: time.Now, Host: "h1", Dial: func() (*bus.Conn, error) { return bus.OnRedis(r), nil }}
	if code := runBackup(context.Background(), []string{"--project", p.Name, "--dir", out}, "", d, &log, &log); code != 0 {
		t.Fatalf("backup: %d\n%s", code, log.String())
	}
	list, err := backup.List(out, "h1")
	if err != nil || len(list) != 1 {
		t.Fatalf("backups %v %v", list, err)
	}
	return list[0].Path, log.String()
}

// ownArchive is the project's archive on this host: its id and its directory.
func ownArchive(t *testing.T, p *cmdtest.ReusedProject) (id, dir string) {
	t.Helper()
	id, err := p.B.ProjectID(context.Background())
	if err != nil || id == "" {
		t.Fatalf("id %q %v", id, err)
	}
	return id, filepath.Join(historyDir(p.Name, os.Getenv), id)
}

// asOfBeforeIDs appends dir's archive to one kept as the builds before ids did.
func asOfBeforeIDs(t *testing.T, dir, older string) {
	t.Helper()
	days, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if len(days) == 0 {
		t.Fatalf("nothing archived in %s", dir)
	}
	for _, d := range days {
		b, err := os.ReadFile(d)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(filepath.Join(older, filepath.Base(d)), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		f.Write(b)
		f.Close()
	}
}

// olderBackup is a backup as the builds before ids made it: the files of older
// under history/, and no id.
func olderBackup(t *testing.T, p *cmdtest.ReusedProject, older string) string {
	t.Helper()
	ctx := context.Background()
	if err := p.R.Del(ctx, bus.ProjectIDKey(p.Name)).Err(); err != nil {
		t.Fatal(err)
	}
	b, _ := bus.Open(bus.OnRedis(p.R), p.Name)
	info, err := b.RedisInfo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	plan := backup.Plan{Projects: []string{p.Name}, Host: "h1", Now: time.Now(), RedisVersion: info.Version, Server: info.Product,
		Dump: func(ctx context.Context, name string) (bus.ProjectDump, error) {
			return bus.DumpProject(ctx, bus.OnRedis(p.R), name)
		}}
	files, _ := filepath.Glob(filepath.Join(older, "*.jsonl"))
	for _, f := range files {
		plan.Files = append(plan.Files, backup.Source{Member: "state/" + p.Name + "/history/" + filepath.Base(f), Path: f, Required: true})
	}
	res, err := backup.Run(ctx, t.TempDir(), plan)
	if err != nil {
		t.Fatal(err)
	}
	return res.Path
}

// leaveAnother empties the host's history and leaves a third project's of the
// name there, as a build before ids kept it.
func leaveAnother(t *testing.T, p *cmdtest.ReusedProject) string {
	t.Helper()
	root := historyDir(p.Name, os.Getenv)
	os.RemoveAll(root)
	os.MkdirAll(root, 0o700)
	at := time.Now()
	line, _ := json.Marshal(history.Entry{Stream: "cmd", ID: fmt.Sprintf("%d-0", at.UnixMilli()), F: map[string]string{"command": leftoverWords}})
	path := filepath.Join(root, at.UTC().Format("2006-01-02")+".jsonl")
	if err := os.WriteFile(path, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readsOnly(t *testing.T, p *cmdtest.ReusedProject, when string, want, never []string) {
	t.Helper()
	got := historyOut()(t, p)
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s: history lacks %q:\n%s", when, w, got)
		}
	}
	for _, w := range never {
		if strings.Contains(got, w) {
			t.Errorf("%s: history gives %q", when, w)
		}
	}
}

// SEC-T12: a restored project is the same project, with its history, before
// and after its dispatcher starts; what else is on the host is not its.
func TestARestoredProjectIsTheSameProject(t *testing.T) {
	for name, args := range map[string][]string{"whole": nil, "keys, then files": {"--redis-only"}} {
		t.Run(name, func(t *testing.T) {
			p := cmdtest.NewReusedProject(t)
			p.Dispatch(t)
			p.Roll(t) // its history is in the archive alone
			id, dir := ownArchive(t, p)
			archive, _ := backUp(t, p, p.R)
			deleteReused(t, p)
			left := leaveAnother(t, p)
			before, _ := os.ReadFile(left)
			if out := restoreReused(t, p, archive, args...); strings.Contains(out, "warning:") {
				t.Errorf("restore says:\n%s", out)
			}
			if args != nil {
				restoreReused(t, p, archive, "--files-only")
			}
			if got, gotDir := ownArchive(t, p); got != id || gotDir != dir {
				t.Fatalf("id %s, was %s", got, id)
			}
			readsOnly(t, p, "restored", []string{cmdtest.OldDirective}, []string{leftoverWords})
			goOn(t, p)
			if got, _ := ownArchive(t, p); got != id {
				t.Fatalf("the dispatcher gave it id %s, was %s", got, id)
			}
			readsOnly(t, p, "dispatched", []string{cmdtest.OldDirective, afterWords}, []string{leftoverWords})
			if after, _ := os.ReadFile(left); !bytes.Equal(after, before) {
				t.Errorf("the leftover changed:\n%s", after)
			}
		})
	}
}

// A backup of before ids, restored over another project's leftover, shows its
// own life alone, of one life and of two.
func TestARestoreOfBeforeIDsShowsItsOwnLifeAlone(t *testing.T) {
	for name, two := range map[string]bool{"of one life": false, "of two": true} {
		t.Run(name, func(t *testing.T) {
			p := cmdtest.NewReusedProject(t)
			older := t.TempDir()
			p.Dispatch(t)
			_, dir := ownArchive(t, p)
			asOfBeforeIDs(t, dir, older)
			want, never := []string{cmdtest.OldDirective}, []string{leftoverWords}
			if two {
				deleteReused(t, p)
				p.CreateAgain(t)
				p.Dispatch(t)
				_, dir := ownArchive(t, p)
				asOfBeforeIDs(t, dir, older)
				want, never = []string{cmdtest.NewDirective}, append(never, cmdtest.OldWords...)
			}
			archive := olderBackup(t, p, older)
			deleteReused(t, p)
			left := leaveAnother(t, p)
			before, _ := os.ReadFile(left)
			root := historyDir(p.Name, os.Getenv)

			out := restoreReused(t, p, archive)
			id, dir := ownArchive(t, p)
			if !strings.Contains(out, "copied to "+dir) || two != strings.Contains(out, "in the backup alone") {
				t.Errorf("restore says:\n%s", out)
			}
			for f, body := range filesUnder(t, root) {
				for _, w := range never {
					if f != filepath.Base(left) && strings.Contains(body, w) {
						t.Errorf("%s holds %q", f, w)
					}
				}
			}
			if p.R.Exists(context.Background(), bus.DispatchKey(p.Name)).Val() != 0 {
				t.Error("the restore kept the dispatch lease")
			}
			p.Roll(t)
			readsOnly(t, p, "restored", want, never)
			goOn(t, p)
			if got, _ := ownArchive(t, p); got != id {
				t.Fatalf("the dispatcher gave it id %s, was %s", got, id)
			}
			readsOnly(t, p, "dispatched", append(want, afterWords), never)
			if after, _ := os.ReadFile(left); !bytes.Equal(after, before) {
				t.Errorf("the leftover changed:\n%s", after)
			}
		})
	}
}

func filesUnder(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		rel, _ := filepath.Rel(root, path)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A dispatcher that runs already keeps the lease: nothing is copied, and the
// restore says so.
func TestImportArchiveNeedsTheLease(t *testing.T) {
	p := cmdtest.NewReusedProject(t)
	ctx := context.Background()
	if ok, err := p.B.AcquireDispatch(ctx, "another", time.Minute); err != nil || !ok {
		t.Fatal(ok, err)
	}
	root := t.TempDir()
	if _, err := dispatch.ImportArchive(ctx, p.B, root, t.TempDir(), testProjectID); err == nil || !strings.Contains(err.Error(), "lease") {
		t.Fatalf("import: %v", err)
	}
	if held, err := p.B.HoldsDispatch(ctx, "another"); err != nil || !held {
		t.Fatalf("the dispatcher lost its lease: %v %v", held, err)
	}
	if got := filesUnder(t, root); len(got) != 0 {
		t.Fatalf("wrote %v", got)
	}
}
