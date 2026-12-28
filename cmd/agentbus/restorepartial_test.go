package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
	"github.com/netbja/agent-bus-monitor/internal/cmdtest"
	"github.com/netbja/agent-bus-monitor/service"
)

// What another process does between two commands of a backup or a restore.

// at runs do once: before the first command that is before, or after the first
// that is after.
type at struct {
	before, after func(redis.Cmder) bool
	do            func(context.Context)
}

func (h *at) once(ctx context.Context, is func(redis.Cmder) bool, cmd redis.Cmder) {
	if do := h.do; do != nil && is != nil && is(cmd) {
		h.do = nil
		do(ctx)
	}
}

func (h *at) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *at) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		h.once(ctx, h.before, cmd)
		err := next(ctx, cmd)
		h.once(ctx, h.after, cmd)
		return err
	}
}
func (h *at) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func connectionWith(t *testing.T, p *cmdtest.ReusedProject, h *at) *redis.Client {
	t.Helper()
	r := redis.NewClient(p.R.Options())
	t.Cleanup(func() { r.Close() })
	r.AddHook(h)
	return r
}

// scansKeys is the scan of the project's keys, by a backup before it reads them.
func scansKeys(p *cmdtest.ReusedProject) func(redis.Cmder) bool {
	return func(c redis.Cmder) bool { return c.Name() == "scan" && slices.Contains(c.Args(), any(p.Name+":*")) }
}

// takesLease is the copy's take of the dispatch lease: the keys are restored,
// their history is not.
func takesLease(p *cmdtest.ReusedProject) func(redis.Cmder) bool {
	return func(c redis.Cmder) bool { // the first change of the lease alone: a script of that one key
		a := c.Args()
		return c.Name() == "evalsha" && fmt.Sprint(a[2]) == "1" && a[3] == any(bus.DispatchKey(p.Name))
	}
}

// A backup holds the archive its keys name, and no other: the project's first
// dispatcher may name it while the backup runs.
func TestABackupHoldsTheArchiveItsKeysName(t *testing.T) {
	p := cmdtest.NewReusedProject(t)
	r := connectionWith(t, p, &at{after: scansKeys(p), do: func(context.Context) { p.Dispatch(t) }})
	archive, _ := backUp(t, p, r)
	id, _ := ownArchive(t, p)
	deleteReused(t, p)
	leaveAnother(t, p)
	out := restoreReused(t, p, archive)
	if got, _ := ownArchive(t, p); got != id {
		t.Fatalf("restored as %s, was %s\n%s", got, id, out)
	}
	p.Roll(t)
	readsOnly(t, p, "restored", []string{cmdtest.OldDirective}, []string{leftoverWords})
}

// An id that expires is not saved: its archive is left out, and said.
func TestABackupLeavesOutTheArchiveOfAnIDThatExpires(t *testing.T) {
	p := cmdtest.NewReusedProject(t)
	p.Dispatch(t)
	if err := p.R.Expire(context.Background(), bus.ProjectIDKey(p.Name), time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	archive, says := backUp(t, p, p.R)
	if !strings.Contains(says, "left out: state/"+p.Name+"/history") {
		t.Errorf("backup says:\n%s", says)
	}
	// What it brings back gets an id of its own, so the files here are another
	// life's as long as that one is not closed (project-admin §2.3).
	id, _ := ownArchive(t, p)
	deleteReused(t, p)
	if out, code := restoreOver(t, p, p.R, archive); code != 1 || !strings.Contains(out, "past close "+id[:8]) {
		t.Fatalf("restore over the files of the life deleted elsewhere: exit %d\n%s", code, out)
	}
	paths, err := service.PathsFrom(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	past := filepath.Join(paths.StateDir(p.Name), "past", id)
	if err := os.MkdirAll(filepath.Dir(past), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(p.HistoryDir(t), id), past); err != nil {
		t.Fatal(err)
	}
	if out := restoreReused(t, p, archive); strings.Contains(out, "/history/") {
		t.Errorf("restore says:\n%s", out)
	}
}

// S1: the keys are back, their history is not, and what an older build left in
// history/ is a later project's of the name. The streams restored had emptied:
// no count tells it from what they lost. The first dispatcher copies none of
// it, whatever was written before it starts.
func TestAPartialRestoreShowsNoLaterProject(t *testing.T) {
	for name, c := range map[string]struct {
		older  bool // a backup of before ids
		failed bool // its history could not be copied: a dispatcher has the lease
		wrote  bool // a message came before the dispatcher
	}{
		"keys alone":                                      {},
		"keys alone, then a message":                      {wrote: true},
		"keys alone, of before ids":                       {older: true},
		"keys alone, of before ids, then a message":       {older: true, wrote: true},
		"history not copied, of before ids":               {older: true, failed: true},
		"history not copied, of before ids, then written": {older: true, failed: true, wrote: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			p := cmdtest.NewReusedProject(t)
			p.Dispatch(t)
			_, dir := ownArchive(t, p)
			p.Roll(t)
			var archive string
			if c.older {
				older := t.TempDir()
				asOfBeforeIDs(t, dir, older)
				archive = olderBackup(t, p, older)
			} else {
				archive, _ = backUp(t, p, p.R)
			}
			deleteReused(t, p)
			left := leaveAnother(t, p)
			before, _ := os.ReadFile(left)
			if c.failed {
				r := connectionWith(t, p, &at{before: takesLease(p), do: func(context.Context) {
					if ok, err := p.B.AcquireDispatch(ctx, "another", time.Minute); err != nil || !ok {
						t.Fatal(ok, err)
					}
				}})
				if out, code := restoreOver(t, p, r, archive); code != 1 || !strings.Contains(out, "its history was not restored") {
					t.Fatalf("restore: exit %d\n%s", code, out)
				}
				if err := p.B.ReleaseDispatch(ctx, "another"); err != nil {
					t.Fatal(err)
				}
			} else {
				restoreReused(t, p, archive, "--redis-only")
			}
			if !c.wrote {
				p.DispatchUntil(t, func() bool {
					id, err := p.B.ProjectID(ctx)
					if err != nil || id == "" {
						return false
					}
					_, err = os.Stat(filepath.Join(filepath.Dir(left), id))
					return err == nil
				})
				readsOnly(t, p, "dispatched", nil, []string{leftoverWords})
			}
			goOn(t, p)
			readsOnly(t, p, "at work again", []string{afterWords}, []string{leftoverWords})
			if after, _ := os.ReadFile(left); string(after) != string(before) {
				t.Errorf("the leftover changed:\n%s", after)
			}
		})
	}
}

// N1: the streams end where the backup read them, whatever is written between
// the restore of the keys and the copy.
func TestAWriteDuringARestoreCostsNoHistory(t *testing.T) {
	ctx := context.Background()
	p := cmdtest.NewReusedProject(t)
	p.Dispatch(t)
	_, dir := ownArchive(t, p)
	older := t.TempDir()
	asOfBeforeIDs(t, dir, older)
	// Archived after the backup read the keys.
	now := time.Now()
	const since = "archived since the keys were read"
	line, _ := json.Marshal(history.Entry{Stream: "cmd", ID: fmt.Sprintf("%d-0", now.UnixMilli()), F: map[string]string{"command": since}})
	f, err := os.OpenFile(filepath.Join(older, now.UTC().Format("2006-01-02")+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	f.Write(append(line, '\n'))
	f.Close()
	archive := olderBackup(t, p, older)
	deleteReused(t, p)
	leaveAnother(t, p)
	time.Sleep(2 * time.Millisecond) // the write below is later than every line archived
	r := connectionWith(t, p, &at{before: takesLease(p), do: func(context.Context) {
		if _, err := p.B.Status(ctx, "master", "working", "written meanwhile", bus.AgentIdent{}); err != nil {
			t.Fatal(err)
		}
	}})
	out, code := restoreOver(t, p, r, archive)
	if code != 0 || !strings.Contains(out, "copied to") || strings.Contains(out, "history: 0 entries") || !strings.Contains(out, "1 entry stay in the backup alone") {
		t.Errorf("restore: exit %d\n%s", code, out)
	}
	p.Roll(t)
	readsOnly(t, p, "restored", []string{cmdtest.OldDirective}, []string{since, leftoverWords})
}

// interrupt is Ctrl-C, and waits until the restore knows of it.
func interrupt(t *testing.T, ctx context.Context) {
	t.Helper()
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Error("the restore goes on")
	}
}

// S2: Ctrl-C while a history is copied leaves nothing of it on the disk, nor
// the lease; the project's keys, all restored before, stay, and are audited.
func TestAnInterruptedRestoreLeavesNoUnpackedHistory(t *testing.T) {
	ctx := context.Background()
	p := cmdtest.NewReusedProject(t)
	p.Dispatch(t)
	_, dir := ownArchive(t, p)
	older := t.TempDir()
	asOfBeforeIDs(t, dir, older)
	archive := olderBackup(t, p, older)
	left := leaveAnother(t, p)
	r := connectionWith(t, p, &at{before: takesLease(p), do: func(ctx context.Context) {
		if _, err := os.Stat(filepath.Join(filepath.Dir(left), ".restore")); err != nil {
			t.Errorf("nothing is unpacked: %v", err)
		}
		interrupt(t, ctx)
	}})
	out, code := restoreOver(t, p, r, archive, "--force", "--yes")
	if code != 1 || !strings.Contains(out, "keys restored") || !strings.Contains(out, "interrupted") || strings.Contains(out, "agentbus up") {
		t.Errorf("exit %d\n%s", code, out)
	}
	es, err := os.ReadDir(filepath.Dir(left))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if e.Name() != filepath.Base(left) && e.Name() != ".lock" {
			t.Errorf("%s is left", e.Name())
		}
	}
	if n := p.R.Exists(ctx, bus.DispatchKey(p.Name)).Val(); n != 0 {
		t.Error("the lease is left")
	}
	if es, err := p.B.AuditLast(ctx, 1); err != nil || len(es) != 1 || !strings.Contains(es[0].Detail, "replaced") {
		t.Errorf("no audit of the keys replaced: %+v %v", es, err)
	}
}

// Ctrl-C answers --force's question: nothing is replaced.
func TestAnInterruptAtTheQuestionReplacesNothing(t *testing.T) {
	ctx := context.Background()
	p := cmdtest.NewReusedProject(t)
	archive, _ := backUp(t, p, p.R)
	if _, err := p.B.TypedCmd(ctx, p.Person, "master", afterWords); err != nil {
		t.Fatal(err)
	}
	stdin, w := io.Pipe() // a terminal where nobody types
	defer w.Close()
	d := restoreDepsOn(p, p.R)
	d.Stdin, d.TTY = stdin, true
	var out bytes.Buffer
	asked := &onWrite{Writer: &out, on: "[y/N]", do: func() { syscall.Kill(os.Getpid(), syscall.SIGINT) }}
	done := make(chan int, 1)
	go func() {
		done <- runRestore(ctx, []string{archive, "--project", p.Name, "--force"}, "", d, asked, asked)
	}()
	select {
	case code := <-done:
		if code != 1 || !strings.Contains(out.String(), "interrupted") {
			t.Errorf("exit %d\n%s", code, out.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the restore still waits for an answer")
	}
	last, err := p.R.XRevRangeN(ctx, bus.StreamKey(p.Name, "cmd"), "+", "-", 1).Result()
	if err != nil || len(last) != 1 || !strings.Contains(fmt.Sprint(last[0].Values), afterWords) {
		t.Errorf("the keys were replaced: %v %v", last, err)
	}
}

// onWrite runs do once, after on was written.
type onWrite struct {
	io.Writer
	on string
	do func()
}

func (w *onWrite) Write(b []byte) (int, error) {
	n, err := w.Writer.Write(b)
	if do := w.do; do != nil && bytes.Contains(b, []byte(w.on)) {
		w.do = nil
		do()
	}
	return n, err
}
