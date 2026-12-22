package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/history"
)

// context-economy §8.3: agentbus show <id> prints one entry whole, from the
// archive on this host or the live streams, as history reads them; an entry
// whose ref is the id is not printed (that is history --thread).
func TestShowPrintsOneEntryWhole(t *testing.T) {
	at := time.Date(2026, 11, 1, 17, 47, 0, 0, time.UTC)
	dir := filepath.Join(t.TempDir(), "history")
	es := archiveFixture(t, dir, at)
	long := strings.Repeat("0123456789", 2000) // 20,000 bytes: never clipped
	full := "## Done\n- step 1\n\tindented " + long
	live := []history.Entry{
		{Stream: "cmd", ID: hid(at.Add(3 * time.Minute)), F: map[string]string{"from": "coder", "target": "master", "type": "reply", "ref": es[0].ID, "command": "queued"}},
		{Stream: "report", ID: hid(at.Add(4 * time.Minute)), F: map[string]string{"agent": "coder", "kind": "note", "message": "## Done - step 1", "full": full, "task": "t1"}},
		{Stream: "verdicts", ID: hid(at.Add(5 * time.Minute)), F: map[string]string{"reviewer": "foureyes", "author": "coder2", "decision": "reject", "subject": "s1",
			"head": "f24a5c7a64bcf3daeb928d62a3205da375d281ac", "ref": "dnkho28jh7ph", "message": "r1 REJECT F1", "full": "r1 REJECT\nF1 (blocking): x"}},
	}
	calls := 0
	d := historyDeps{Dir: dir, ProjectID: sameArchive, Now: func() time.Time { return at.Add(time.Hour) }, Loc: time.UTC,
		Live: func(context.Context) ([]history.Entry, error) { calls++; return live, nil }}
	show := func(id string) (int, string, string) {
		var out, errb bytes.Buffer
		code := runShow([]string{id}, d, &out, &errb)
		return code, out.String(), errb.String()
	}

	code, out, errs := show(es[0].ID) // archived: the directive alone, not its reply
	want := es[0].ID + "  cmd  directive  Sun 11-01 17:47\nfrom: master\nto: coder\n\nBuild the History page\n"
	if code != 0 || out != want {
		t.Fatalf("archived cmd: exit %d %q\nwant %q\nstderr %s", code, out, want, errs)
	}
	code, out, _ = show(live[1].ID) // live only: the report's full text, newlines and tab kept
	want = live[1].ID + "  report  report  Sun 11-01 17:51\nfrom: coder\ntask: t1\n\n" + full + "\n"
	if code != 0 || out != want {
		t.Fatalf("live report: exit %d, %d bytes, want %d", code, len(out), len(want))
	}
	code, out, _ = show(live[2].ID) // the ledger's entry: its full text, subject, head, decision
	want = live[2].ID + "  verdicts  verdict  Sun 11-01 17:52\nfrom: foureyes\nto: coder2\nref: dnkho28jh7ph\nsubject: s1\nhead: f24a5c7a64bcf3daeb928d62a3205da375d281ac\ndecision: reject\n\nr1 REJECT\nF1 (blocking): x\n"
	if code != 0 || out != want {
		t.Fatalf("verdict: exit %d %q\nwant %q", code, out, want)
	}
	if calls != 3 {
		t.Fatalf("live read %d times, want 3", calls)
	}
}

// A body's terminal controls and bidi controls print as visible escapes;
// its newlines and tabs stay; so do its other runes.
func TestShowEscapesControls(t *testing.T) {
	at := time.Date(2026, 11, 1, 17, 47, 0, 0, time.UTC)
	e := history.Entry{Stream: "cmd", ID: hid(at), F: map[string]string{"from": "x\x1b[2Jy", "target": "coder", "type": "directive",
		"command": "a\x1b[31mred\x07‮evil\r\nnext\tcol é"}}
	d := historyDeps{Now: func() time.Time { return at }, Loc: time.UTC,
		Live: func(context.Context) ([]history.Entry, error) { return []history.Entry{e}, nil }}
	var out, errb bytes.Buffer
	if code := runShow([]string{e.ID}, d, &out, &errb); code != 0 {
		t.Fatalf("exit %d %s", code, errb.String())
	}
	want := e.ID + "  cmd  directive  Sun 11-01 17:47\nfrom: x\\x1b[2Jy\nto: coder\n\na\\x1b[31mred\\x07\\u202eevil\\x0d\nnext\tcol é\n"
	if out.String() != want {
		t.Fatalf("got %q\nwant %q", out.String(), want)
	}
}

// An id not found exits 1 and says where it looked; an unreachable broker
// with no archive says both; an id that is not a full stream id is a usage
// error before anything is read.
func TestShowNotFoundAndUsage(t *testing.T) {
	at := time.Date(2026, 11, 1, 17, 47, 0, 0, time.UTC)
	dir := filepath.Join(t.TempDir(), "history")
	archiveFixture(t, dir, at)
	reads := 0
	d := historyDeps{Dir: dir, ProjectID: sameArchive, Now: func() time.Time { return at }, Loc: time.UTC,
		Live: func(context.Context) ([]history.Entry, error) { reads++; return nil, nil }}
	var out, errb bytes.Buffer
	if code := runShow([]string{hid(at.Add(time.Second))}, d, &out, &errb); code != 1 || out.Len() != 0 ||
		!strings.Contains(errb.String(), "no entry "+hid(at.Add(time.Second))+" in the archive on this host or the live streams") {
		t.Fatalf("not found: exit %d %q %q", code, out.String(), errb.String())
	}
	errb.Reset()
	d.Dir = ""
	d.Live = func(context.Context) ([]history.Entry, error) { reads++; return nil, errors.New("refused") }
	if code := runShow([]string{hid(at)}, d, &out, &errb); code != 1 ||
		!strings.Contains(errb.String(), "no archive on this host: live streams only") || !strings.Contains(errb.String(), "broker unreachable: nothing to read") {
		t.Fatalf("nothing to read: exit %d %q", code, errb.String())
	}
	reads = 0
	for _, args := range [][]string{nil, {"abc"}, {"1793026805000"}, {"--json"}, {hid(at), hid(at)}, {"1-0-0"}} {
		errb.Reset()
		if code := runShow(args, d, &out, &errb); code != 2 || !strings.Contains(errb.String(), "usage: show <id>") {
			t.Errorf("%q: exit %d %q", args, code, errb.String())
		}
	}
	if reads != 0 {
		t.Fatalf("a usage error read the streams %d times", reads)
	}
}

// show reads only: the identity guard and the observer guard let it pass.
func TestShowIsARead(t *testing.T) {
	if !readOnlyCommand("show", []string{"1795-0"}) || !observerRead("show", []string{"1795-0"}) {
		t.Fatal("show is refused as a write")
	}
}
