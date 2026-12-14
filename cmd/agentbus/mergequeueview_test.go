package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

var mqNow = time.Date(2026, 11, 30, 9, 0, 0, 0, time.Local)

// mqView1 is a pass with every kind of row: a ready item, an item git could
// not judge, a conflicting PR (1a's blocked row), one approved head not
// pushed, and dropped heads (merged and superseded, old and recent).
func mqView1() mqView {
	h := func(c byte) string { return strings.Repeat(string(c), 40) }
	rec := bus.MergeQueueRecord{AttemptedAt: mqNow.UnixMilli(), ItemsAt: mqNow.UnixMilli(), Source: "gh", Forge: "github", Base: "dev", Unapproved: 1,
		Items: []bus.MergeItem{
			{Number: 901, Title: "a", URL: "https://github.com/o/r/pull/901", Branch: "coder/a", Head: h('a'), Subjects: []string{"task-a"},
				Approvers: []string{"foureyes", "reviewer-codex"}, CI: "green", Conflict: "clean", Ready: true, Mergeable: true},
			{Number: 902, Title: "b", URL: "https://github.com/o/r/pull/902", Branch: "coder/b", Head: h('b'), Subjects: []string{"task-b"},
				Approvers: []string{"foureyes"}, CI: "unread", CIWhy: "ci.loop off", Conflict: "unknown", ConflictWhy: "the head is absent here, even after a fetch"},
		},
		Blocked:       []bus.MergeItem{{Number: 903, Title: "c", Branch: "coder/c", Head: h('c'), Subjects: []string{"task-c"}, Approvers: []string{"foureyes"}, CI: "red", CIRed: []string{"build"}, Conflict: "conflict"}},
		Conflicting:   []bus.MergeConflict{{Number: 903, Base: "dev", Branch: "coder/c", Head: h('c'), Files: []string{"bus/x.go", "f"}}},
		Undelivered:   []bus.MergeUndelivered{{Subject: "concierge-spec-retro", Head: h('d'), Branch: "retro/concierge-spec"}},
		ConflictCheck: "#902: the head is absent here, even after a fetch; #512 onto main: not checked against dev"}
	ms := func(d time.Duration) int64 { return mqNow.Add(-d).UnixMilli() }
	return mqView{Rec: rec, Now: mqNow, Dropped: map[string]bus.MergeDrop{
		h('1'): {Reason: "merged (#880)", By: "master", At: ms(30 * time.Hour)},
		h('2'): {Reason: "merged (#881)", By: "master", At: ms(2 * time.Hour)},
		h('3'): {Reason: "superseded: reviewer-codex rejected, new head to come", By: "master", At: ms(3 * time.Hour)},
		h('4'): {Reason: "superseded: an old one", By: "master", At: ms(48 * time.Hour)},
		h('5'): {Reason: "abandoned", By: "master", At: ms(time.Hour)},
	}}
}

// merge-queue-output (the person's i30): sections with aligned columns; one
// conflict state per PR naming the base checked, no "not checked against"
// noise; dropped history on one summary line, recent superseded heads in
// their own section; short PR refs, URLs on --urls.
func TestMergeQueueView(t *testing.T) {
	var out bytes.Buffer
	code := renderMergeQueue(mqView1(), mqOpts{}, &out)
	got := out.String()
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	for _, want := range []string{
		"Ready to push (3)\n",
		"  conflicts checked against dev (gh, read 2026-11-30 09:00); unknown ones are judged again at the next pass, or now: agentbus merge-queue --live\n",
		"Approved not pushed (1)\n  concierge-spec-retro  ddddddd  retro/concierge-spec\n",
		"Superseded, awaiting a new head (1, last 24h)\n  3333333  superseded: reviewer-codex rejected, new head to come  master  2026-11-30 06:00\n",
		"dropped: 5 (2 merged, 2 superseded): agentbus merge-queue --dropped [--since 24h]\n",
		"1 open PR not on an approved head",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	// Each row: ref, subject, head, approvers, CI, then its conflict state.
	for ref, tokens := range map[string][]string{
		"#901": {"task-a", "aaaaaaa", "foureyes, reviewer-codex", "CI green", "clean"},
		"#902": {"task-b", "bbbbbbb", "foureyes", "CI not read: ci.loop off", "unknown: the head is absent here, even after a fetch"},
		"#903": {"task-c", "ccccccc", "foureyes", "CI red: `build`", "conflict: bus/x.go, f"},
	} {
		line := ""
		for _, l := range strings.Split(got, "\n") {
			if strings.HasPrefix(l, "  "+ref+" ") {
				line = l
			}
		}
		at := 0
		for _, tok := range tokens {
			i := strings.Index(line[at:], tok)
			if i < 0 {
				t.Fatalf("%s: %q not after column %d in %q", ref, tok, at, line)
			}
			at += i + len(tok)
		}
	}
	// The columns line up: each row's state starts at the same column.
	lines := strings.Split(got, "\n")
	col := -1
	for _, l := range lines {
		for _, st := range []string{"clean", "unknown:", "conflict:"} {
			if i := strings.Index(l, "  "+st); i > 0 && strings.HasPrefix(l, "  #") {
				if col >= 0 && i != col {
					t.Fatalf("states not aligned:\n%s", got)
				}
				col = i
			}
		}
	}
	for _, not := range []string{"not checked against main", "https://", "dropped (never to be delivered)", "approved but conflicting"} {
		if strings.Contains(got, not) {
			t.Errorf("noise %q:\n%s", not, got)
		}
	}
	// --urls: the URL ends each row that has one.
	out.Reset()
	renderMergeQueue(mqView1(), mqOpts{urls: true}, &out)
	if !strings.Contains(out.String(), "https://github.com/o/r/pull/901") {
		t.Fatalf("--urls:\n%s", out.String())
	}
}

// A record written before 1a (no Blocked, no states): its conflicting PRs
// are still rows, and an item with no state reads unknown, never clean.
func TestMergeQueueViewOlderRecord(t *testing.T) {
	v := mqView1()
	v.Rec.Blocked = nil
	for i := range v.Rec.Items {
		v.Rec.Items[i].Conflict, v.Rec.Items[i].ConflictWhy, v.Rec.Items[i].CI = "", "", ""
	}
	var out bytes.Buffer
	renderMergeQueue(v, mqOpts{}, &out)
	got := out.String()
	for _, want := range []string{"#901  task-a", "unknown: not judged", "#903", "conflict: bus/x.go, f"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "clean") {
		t.Fatalf("an unjudged item read clean:\n%s", got)
	}
}

// --dropped [--since]: the dropped heads, one aligned row each, newest last;
// --since keeps the recent ones.
func TestMergeQueueViewDropped(t *testing.T) {
	var out bytes.Buffer
	if code := renderMergeQueue(mqView1(), mqOpts{dropped: true}, &out); code != 0 {
		t.Fatalf("code %d", code)
	}
	got := out.String()
	if strings.Count(got, "\n") != 6 || !strings.HasPrefix(got, "Dropped (5)\n") || strings.Contains(got, "Ready to push") {
		t.Fatalf("all dropped:\n%s", got)
	}
	if i, j := strings.Index(got, "4444444"), strings.Index(got, "5555555"); i < 0 || j < i {
		t.Fatalf("oldest first:\n%s", got)
	}
	out.Reset()
	renderMergeQueue(mqView1(), mqOpts{dropped: true, since: 24 * time.Hour}, &out)
	if got := out.String(); !strings.HasPrefix(got, "Dropped (3, last 24h)\n") || strings.Contains(got, "1111111") || strings.Contains(got, "4444444") {
		t.Fatalf("--since 24h:\n%s", got)
	}
}

// Unknown (a record that cannot be read, a failed pass, none computed yet)
// is a warning, never silence; non-zero only with --strict. Nothing waits: 64.
func TestMergeQueueViewWarnings(t *testing.T) {
	var out bytes.Buffer
	for name, v := range map[string]mqView{
		"unreadable":   {ReadErr: "the merge queue record unreadable: i/o timeout", Now: mqNow},
		"failed pass":  func() mqView { v := mqView1(); v.Rec.Reason = "gh timed out"; return v }(),
		"not computed": {Now: mqNow},
	} {
		out.Reset()
		if code := renderMergeQueue(v, mqOpts{}, &out); code != 0 || !strings.HasPrefix(out.String(), "warning: ") {
			t.Errorf("%s: %d\n%s", name, code, out.String())
		}
		out.Reset()
		if code := renderMergeQueue(v, mqOpts{strict: true}, &out); code != 2 {
			t.Errorf("%s --strict: %d", name, code)
		}
	}
	out.Reset()
	if code := renderMergeQueue(mqView{Rec: bus.MergeQueueRecord{AttemptedAt: 1, ItemsAt: 1, Source: "gh"}, Now: mqNow}, mqOpts{}, &out); code != 64 || !strings.Contains(out.String(), "Ready to push: nothing waits for a merge") {
		t.Fatalf("empty: %d\n%s", code, out.String())
	}
	// The failed pass still prints its last rows under the warning.
	out.Reset()
	v := mqView1()
	v.Rec.Reason = "gh timed out"
	renderMergeQueue(v, mqOpts{}, &out)
	if got := out.String(); !strings.HasPrefix(got, "warning: the merge queue is unknown: gh timed out") || !strings.Contains(got, "#901") {
		t.Fatalf("failed pass:\n%s", got)
	}
	// A hand-off write failure in the conflict check is still said.
	v = mqView1()
	v.Rec.ConflictCheck = "#902: absent; conflicts: write failed for #903"
	out.Reset()
	renderMergeQueue(v, mqOpts{}, &out)
	if !strings.Contains(out.String(), "conflict hand-off: write failed for #903") || strings.Contains(out.String(), "#902: absent") {
		t.Fatalf("hand-off failure:\n%s", out.String())
	}
}

// --json: the record as before (additive), plus the warning, the dropped
// summary, the recent superseded heads and, with --dropped, the list.
func TestMergeQueueViewJSON(t *testing.T) {
	var out bytes.Buffer
	if code := renderMergeQueue(mqView1(), mqOpts{json: true}, &out); code != 0 {
		t.Fatalf("code %d", code)
	}
	var back struct {
		bus.MergeQueueRecord
		Warning        string        `json:"warning"`
		DroppedSummary mqDropSummary `json:"dropped_summary"`
		Superseded     []mqDropRow   `json:"superseded"`
	}
	if err := json.Unmarshal(out.Bytes(), &back); err != nil || len(back.Items) != 2 || back.Items[0].URL == "" || back.Blocked[0].Number != 903 ||
		back.DroppedSummary != (mqDropSummary{Total: 5, Merged: 2, Superseded: 2}) || len(back.Superseded) != 1 || back.Superseded[0].Head != strings.Repeat("3", 40) {
		t.Fatalf("json %v:\n%s", err, out.String())
	}
	out.Reset()
	renderMergeQueue(mqView{ReadErr: "unreadable", Now: mqNow}, mqOpts{json: true}, &out)
	if !strings.Contains(out.String(), `"warning":"unreadable"`) || !strings.Contains(out.String(), `"items":[]`) {
		t.Fatalf("json warning:\n%s", out.String())
	}
}

// The command line: a record never computed is a warning and exit 0, 2
// with --strict; --since needs --dropped and a positive duration.
func TestMergeQueueCmdFlags(t *testing.T) {
	b, _ := dialMain(t)
	ctx := context.Background()
	var out bytes.Buffer
	if code := runMergeQueue(ctx, b, "master", nil, &out); code != 0 || !strings.HasPrefix(out.String(), "warning: the merge queue is not computed yet") {
		t.Fatalf("plain: %d %q", code, out.String())
	}
	out.Reset()
	if code := runMergeQueue(ctx, b, "master", []string{"--strict"}, &out); code != 2 {
		t.Fatalf("--strict: %d", code)
	}
	for _, args := range [][]string{{"--since", "24h"}, {"--dropped", "--since", "soon"}, {"--dropped", "--since", "-1h"}} {
		if code := runMergeQueue(ctx, b, "master", args, &out); code != 2 {
			t.Errorf("%q: %d", args, code)
		}
	}
	out.Reset()
	if code := runMergeQueue(ctx, b, "master", []string{"--dropped", "--since", "24h"}, &out); code != 64 || !strings.HasPrefix(out.String(), "warning: ") || !strings.Contains(out.String(), "Dropped (0, last 24h)") {
		t.Fatalf("--dropped --since: %d %q", code, out.String())
	}
}

// The edges: a conflict the forge flagged with no files git named; an
// older record's red mark alone; the dropped heads unreadable; an unreadable
// record never claims nothing waits.
func TestMergeQueueViewEdges(t *testing.T) {
	v := mqView1()
	v.Rec.Conflicting[0].Files = nil
	v.Rec.Items[0].CI, v.Rec.Items[0].CIRed = "", []string{"lint"}
	v.DropErr = "the dropped heads could not be read: timeout"
	var out bytes.Buffer
	renderMergeQueue(v, mqOpts{}, &out)
	got := out.String()
	for _, want := range []string{"conflict (the forge's flag)", "CI red: `lint`", "warning: the dropped heads could not be read: timeout"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	out.Reset()
	renderMergeQueue(mqView{ReadErr: "unreadable", Now: mqNow}, mqOpts{}, &out)
	if strings.Contains(out.String(), "nothing waits") {
		t.Fatalf("unreadable, yet nothing waits:\n%s", out.String())
	}
}

// reviewer-codex r1: the dropped heads unreadable is said in --json too
// (the warning and drop_error), with no summary claiming none were dropped,
// and --strict exits 2 on it.
func TestMergeQueueViewDropErr(t *testing.T) {
	v := mqView1()
	v.Dropped, v.DropErr = nil, "the dropped heads could not be read: i/o timeout"
	var out bytes.Buffer
	if code := renderMergeQueue(v, mqOpts{json: true}, &out); code != 0 {
		t.Fatalf("code %d", code)
	}
	var back map[string]any
	if err := json.Unmarshal(out.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	if back["warning"] != v.DropErr || back["drop_error"] != v.DropErr {
		t.Fatalf("warning %v, drop_error %v", back["warning"], back["drop_error"])
	}
	if _, ok := back["dropped_summary"]; ok {
		t.Fatalf("a dropped summary from an unread list: %v", back["dropped_summary"])
	}
	if code := renderMergeQueue(v, mqOpts{strict: true}, &out); code != 2 {
		t.Fatalf("--strict text: %d", code)
	}
	if code := renderMergeQueue(v, mqOpts{strict: true, json: true}, &out); code != 2 {
		t.Fatalf("--strict json: %d", code)
	}
	// Both unknown: one warning names both.
	v.Rec.Reason = "gh timed out"
	out.Reset()
	renderMergeQueue(v, mqOpts{json: true}, &out)
	if !strings.Contains(out.String(), "gh timed out") || !strings.Contains(out.String(), "i/o timeout") {
		t.Fatalf("both: %s", out.String())
	}
	// Text: no dropped line from an unread list.
	out.Reset()
	renderMergeQueue(v, mqOpts{}, &out)
	if strings.Contains(out.String(), "dropped: ") {
		t.Fatalf("a dropped line from an unread list:\n%s", out.String())
	}
}

// merge-ready 1b on the base (foureyes on merge-queue-output r1): an open PR
// approved only at an older head is a blocked row that waits for a review of
// its new head, never one "Ready to push": it is listed under Superseded with
// its state (stale, rewritten, older with why) and the head approved.
func TestMergeQueueViewOlderApproval(t *testing.T) {
	h := func(c byte) string { return strings.Repeat(string(c), 40) }
	v := mqView1()
	v.Rec.Blocked = append(v.Rec.Blocked,
		bus.MergeItem{Number: 904, Branch: "coder/e", Head: h('e'), Subjects: []string{"task-e"}, Approvers: []string{"foureyes", "reviewer-codex"},
			Approval: "stale", ApprovedHead: h('f')},
		bus.MergeItem{Number: 905, Branch: "coder/g", Head: h('g'), Subjects: []string{"task-g"}, Approvers: []string{"foureyes"},
			Approval: "older", ApprovedHead: h('9'), ApprovalWhy: "git cannot read the approved head"})
	var out bytes.Buffer
	if code := renderMergeQueue(v, mqOpts{}, &out); code != 0 {
		t.Fatalf("code %d", code)
	}
	got := out.String()
	ready, sup, _ := strings.Cut(got, "Superseded, awaiting a new head")
	for _, n := range []string{"#904", "#905"} {
		if strings.Contains(ready, n) || !strings.Contains(sup, n) {
			t.Errorf("%s: not in Superseded alone:\n%s", n, got)
		}
	}
	for _, want := range []string{
		"Ready to push (3)\n",
		"Superseded, awaiting a new head (3)\n",
		"stale: approved at fffffff by foureyes, reviewer-codex",
		"older: approved at 9999999 by foureyes (git cannot read the approved head)",
		"3333333  superseded: reviewer-codex rejected",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	// --json keeps them where the record has them, with their state.
	out.Reset()
	renderMergeQueue(v, mqOpts{json: true}, &out)
	var back mqJSON
	if err := json.Unmarshal(out.Bytes(), &back); err != nil || len(back.Blocked) != 3 || back.Blocked[1].Approval != "stale" || back.Blocked[2].ApprovalWhy == "" {
		t.Fatalf("json: %v %+v", err, back.Blocked)
	}
}

// reviewer-codex on r2: 64 ("nothing waits") only when no section lists a
// row; a queue with no items but a blocked, conflicting, undelivered,
// older-approval or recently superseded row exits 0. Dropped history alone
// (the one summary line) is not waiting work.
func TestMergeQueueViewExitBySections(t *testing.T) {
	h := func(c byte) string { return strings.Repeat(string(c), 40) }
	base := func() mqView {
		return mqView{Rec: bus.MergeQueueRecord{AttemptedAt: 1, ItemsAt: 1, Source: "gh", Base: "dev"}, Now: mqNow}
	}
	recent := mqNow.Add(-time.Hour).UnixMilli()
	for name, set := range map[string]func(*mqView){
		"blocked":     func(v *mqView) { v.Rec.Blocked = []bus.MergeItem{{Number: 903, Head: h('c'), Conflict: "conflict"}} },
		"conflicting": func(v *mqView) { v.Rec.Conflicting = []bus.MergeConflict{{Number: 903, Head: h('c')}} },
		"undelivered": func(v *mqView) { v.Rec.Undelivered = []bus.MergeUndelivered{{Subject: "s", Head: h('d')}} },
		"older": func(v *mqView) {
			v.Rec.Blocked = []bus.MergeItem{{Number: 904, Head: h('e'), Approval: "stale", ApprovedHead: h('f')}}
		},
		"superseded": func(v *mqView) { v.Dropped = map[string]bus.MergeDrop{h('3'): {Reason: "superseded", At: recent}} },
	} {
		v := base()
		set(&v)
		var out bytes.Buffer
		if code := renderMergeQueue(v, mqOpts{}, &out); code != 0 {
			t.Errorf("%s: code %d, want 0:\n%s", name, code, out.String())
		}
	}
	v := base()
	v.Dropped = map[string]bus.MergeDrop{h('1'): {Reason: "merged (#880)", At: recent}, h('4'): {Reason: "superseded", At: mqNow.Add(-48 * time.Hour).UnixMilli()}}
	var out bytes.Buffer
	if code := renderMergeQueue(v, mqOpts{}, &out); code != 64 {
		t.Errorf("dropped history only: code %d, want 64:\n%s", code, out.String())
	}
}

// reviewer-codex on r3: --dropped exits 64 when its list is empty (none, or
// none within --since), 0 when it lists a head; an unknown stays 2 with --strict.
func TestMergeQueueViewDroppedExit(t *testing.T) {
	v := mqView{Rec: bus.MergeQueueRecord{AttemptedAt: 1, ItemsAt: 1, Source: "gh"}, Now: mqNow}
	var out bytes.Buffer
	if code := renderMergeQueue(v, mqOpts{dropped: true}, &out); code != 64 {
		t.Errorf("no dropped heads: code %d, want 64", code)
	}
	v.Dropped = map[string]bus.MergeDrop{strings.Repeat("1", 40): {Reason: "merged", At: mqNow.Add(-48 * time.Hour).UnixMilli()}}
	if code := renderMergeQueue(v, mqOpts{dropped: true, since: 24 * time.Hour}, &out); code != 64 {
		t.Errorf("none within --since: code %d, want 64", code)
	}
	if code := renderMergeQueue(v, mqOpts{dropped: true}, &out); code != 0 {
		t.Errorf("one dropped head: code %d, want 0", code)
	}
	if code := renderMergeQueue(v, mqOpts{dropped: true, json: true}, &out); code != 0 {
		t.Errorf("one dropped head, --json: code %d, want 0", code)
	}
	// the list unreadable is unknown, never "none": 0 with its warning, 2 with --strict.
	u := mqView{Rec: v.Rec, Now: mqNow, DropErr: "the dropped heads: read timeout"}
	if code := renderMergeQueue(u, mqOpts{dropped: true}, &out); code != 0 {
		t.Errorf("dropped heads unreadable: code %d, want 0", code)
	}
	if code := renderMergeQueue(u, mqOpts{dropped: true, strict: true}, &out); code != 2 {
		t.Errorf("dropped heads unreadable, --strict: code %d, want 2", code)
	}
	v.Rec.ItemsAt = 0
	if code := renderMergeQueue(v, mqOpts{dropped: true, strict: true, since: 24 * time.Hour}, &out); code != 2 {
		t.Errorf("unknown, --strict: code %d, want 2", code)
	}
}

// review-diversity §2: a row whose current approvers are all of the author's
// family says same-model review after its approvers; another row does not;
// --json carries same_model.
func TestMergeQueueSameModel(t *testing.T) {
	v := mqView1()
	v.Rec.Items[1].SameModel = true // #902
	var out bytes.Buffer
	renderMergeQueue(v, mqOpts{}, &out)
	for _, l := range strings.Split(out.String(), "\n") {
		switch {
		case strings.HasPrefix(l, "  #902 "):
			if !strings.Contains(l, "foureyes (same-model review)  ") {
				t.Errorf("#902 lacks the mark after its approvers: %q", l)
			}
		case strings.Contains(l, "same-model"):
			t.Errorf("another line marked: %q", l)
		}
	}
	out.Reset()
	renderMergeQueue(v, mqOpts{json: true}, &out)
	if n := strings.Count(out.String(), `"same_model":true`); n != 1 {
		t.Errorf("--json: %d same_model, want 1:\n%s", n, out.String())
	}
}
