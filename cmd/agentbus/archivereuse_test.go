package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/backup"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
	"github.com/netbja/agent-bus-monitor/internal/busarchive"
	"github.com/netbja/agent-bus-monitor/internal/cmdtest"
	"github.com/netbja/agent-bus-monitor/personmem"
)

// SEC-01: agentbus gives a project created again under a deleted one's name
// nothing of the deleted one, whatever reads the archive.

// reusedReader is one agentbus reader of the archive: what it gives now, and
// a deleted project's text it gives while that project lives.
type reusedReader struct {
	old  string
	read func(t *testing.T, p *cmdtest.ReusedProject) string
}

func historyOut(args ...string) func(*testing.T, *cmdtest.ReusedProject) string {
	return func(t *testing.T, p *cmdtest.ReusedProject) string {
		var out, errb bytes.Buffer
		if code := runHistory(args, realHistoryDeps("", p.Name), &out, &errb); code != 0 {
			t.Fatalf("history %v: exit %d %s", args, code, errb.String())
		}
		return out.String()
	}
}

var reusedReaders = map[string]reusedReader{
	"history":               {cmdtest.OldDirective, historyOut()},
	"history --kind report": {cmdtest.OldReport, historyOut("--kind", "report")},
	"show": {cmdtest.OldDirective, func(t *testing.T, p *cmdtest.ReusedProject) string {
		var out, errb bytes.Buffer
		runShow([]string{p.DirectiveID}, realHistoryDeps("", p.Name), &out, &errb)
		return out.String()
	}},
	"thread": {cmdtest.OldReply, func(t *testing.T, p *cmdtest.ReusedProject) string { // main's thread case
		evs, err := p.B.Thread(context.Background(), p.DirectiveID)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		evs, archived, note := threadWithArchive(p.DirectiveID, evs, func() ([]bus.Event, error) {
			return busarchive.Thread(context.Background(), p.Name, projectArchive(p.B, os.Getenv), p.DirectiveID, now)
		})
		return threadReportWith(p.DirectiveID, evs, archived, note, now)
	}},
	"economy": {cmdtest.OldDirective, func(t *testing.T, p *cmdtest.ReusedProject) string {
		es, err := economyHistory(realHistoryDeps("", p.Name), io.Discard)(context.Background(), time.Now().Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, e := range es {
			_, text := history.WhoText(e)
			b.WriteString(text + "\n")
		}
		return b.String()
	}},
	"mem person": {cmdtest.OldDirective, func(t *testing.T, p *cmdtest.ReusedProject) string {
		r, done, err := realMemPersonDeps(os.Getenv, "").Reader(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer done()
		e, _, err := r.Entry(context.Background(), personmem.Source{Project: p.Name, ID: p.DirectiveID})
		if err != nil && !errors.Is(err, history.ErrNotReady) {
			t.Fatal(err)
		}
		return e.Body
	}},
	"backup": {cmdtest.OldDirective, func(t *testing.T, p *cmdtest.ReusedProject) string {
		dir := t.TempDir()
		d := backup.Deps{Getenv: personEnv, Now: time.Now, Host: "h1", Dial: func() (*redis.Client, error) { return p.R, nil }}
		var out, errb bytes.Buffer
		if code := runBackup(context.Background(), []string{"--project", p.Name, "--dir", dir}, "", d, &out, &errb); code != 0 {
			t.Fatalf("backup: exit %d %s", code, errb.String())
		}
		list, err := backup.List(dir, "h1")
		if err != nil || len(list) != 1 {
			t.Fatalf("archives %v %v", list, err)
		}
		f, err := os.Open(list[0].Path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		m, err := backup.Verify(f)
		if err != nil {
			t.Fatal(err)
		}
		f.Seek(0, io.SeekStart)
		var b strings.Builder
		if err := backup.Walk(f, m, func(_ backup.Member, body io.Reader) error {
			_, err := io.Copy(&b, body)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}},
}

func deleteReused(t *testing.T, p *cmdtest.ReusedProject) {
	t.Helper()
	if n, left, err := bus.DeleteProjectIfQuiet(context.Background(), p.R, p.Name); err != nil || n == 0 || len(left) != 0 {
		t.Fatalf("delete: %d keys, left %v, %v", n, left, err)
	}
}

// SEC-T02 (the streams rolled: each reader gives the living project's own
// archive), then SEC-T01, T13 and T16 after the delete.
func TestARecreatedProjectReadsNoOldArchive(t *testing.T) {
	p := cmdtest.NewReusedProject(t)
	p.Dispatch(t)
	p.Roll(t)
	for name, r := range reusedReaders {
		t.Run(name+" of the living project", func(t *testing.T) {
			if got := r.read(t, p); !strings.Contains(got, r.old) {
				t.Fatalf("does not give its own %q:\n%s", r.old, got)
			}
		})
	}
	deleteReused(t, p)
	p.CreateAgain(t)
	stage := func(when string) {
		for name, r := range reusedReaders {
			t.Run(name+" "+when, func(t *testing.T) {
				got := r.read(t, p)
				for _, w := range cmdtest.OldWords {
					if strings.Contains(got, w) {
						t.Errorf("gives the deleted project's %q", w)
					}
				}
			})
		}
	}
	stage("before the new dispatcher")
	p.Dispatch(t)
	stage("after the new dispatcher")
}

// SEC-01 on what the archive proves, not only shows: the person's typed yes
// in the deleted project approves nothing in the new one, and the deleted
// project's directive is no source for a new request.
func TestADeletedProjectsArchiveProvesNothing(t *testing.T) {
	ctx := context.Background()
	p := cmdtest.NewReusedProject(t)
	p.Dispatch(t)
	p.Roll(t)
	p.B.SetApprovalArchive(archivedReplies(p.Name, projectArchive(p.B, os.Getenv)))
	p.B.SetEntryArchive(requestArchive(p.B))
	own := bus.Provenance{Ref: p.DirectiveID}
	if id, err := p.B.TypedApproval(ctx, p.AskID, "q1", "yes"); err != nil || id != p.AnswerID {
		t.Fatalf("the living project's own yes: %q %v", id, err)
	}
	if _, err := p.B.RequestFrom(ctx, "t1", "master", "coder", "do it", 0, false, own); err != nil {
		t.Fatalf("the living project's own directive: %v", err)
	}
	deleteReused(t, p)
	p.CreateAgain(t)
	if id, err := p.B.TypedApproval(ctx, p.AskID, "q1", "yes"); err == nil {
		t.Errorf("the deleted project's yes %s approves in the new project", id)
	}
	if _, err := p.B.RequestFrom(ctx, "t2", "master", "coder", "do it", 0, false, own); err == nil {
		t.Errorf("the deleted project's directive %s starts a request in the new project", p.DirectiveID)
	}
}

// project-lifecycle §2.4: with the archive not ready, an approval is judged
// on the stream, whose replies are the newest: one it no longer holds is a
// failed read, as with an archive the broker cannot name, and approves nothing.
func TestApprovalsWhileTheArchiveIsNotReady(t *testing.T) {
	ctx := context.Background()
	p := cmdtest.NewReusedProject(t)
	p.Dispatch(t)
	p.B.SetApprovalArchive(archivedReplies(p.Name, projectArchive(p.B, os.Getenv)))
	key := bus.ProjectIDKey(p.Name)
	p.R.Del(ctx, key)
	if id, err := p.B.TypedApproval(ctx, p.AskID, "q1", "yes"); err != nil || id != p.AnswerID {
		t.Errorf("a yes the stream holds: %q %v", id, err)
	}
	p.Roll(t)
	if id, err := p.B.TypedApproval(ctx, p.AskID, "q1", "yes"); id != "" || !errors.Is(err, bus.ErrApprovalArchive) || !strings.Contains(err.Error(), "agentbus health history says why") {
		t.Errorf("a yes nothing proves: %q %v", id, err)
	}
	if _, err := archivedReplies(p.Name, projectArchive(p.B, os.Getenv))(ctx, p.AskID); !errors.Is(err, bus.ErrArchiveNotReady) {
		t.Errorf("the archive's answer: %v", err)
	}
	p.R.Set(ctx, key, "not an id", 0)
	if id, err := p.B.TypedApproval(ctx, p.AskID, "q1", "yes"); err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Errorf("a malformed id: %q %v", id, err)
	}
}
