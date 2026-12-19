package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// merge-ready step 2 (spec docs/superpowers/specs/2026-11-29-merge-ready-design.md §1, §5):
// one verdict per PR, computed by the pass, drawn by the popup row and the
// merge detail; never re-derived here.

const (
	mrGreen = "f98091be429b220f63dc8b4b2dde3ef7d6d832a5"
	mrAmber = "c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00"
	mrOlder = "e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1"
)

// mrRecord: a green PR, a conflicting (blocked) PR with a long title and a
// long reviewer line, and a PR approved only at an older head.
func mrRecord(at time.Time) bus.MergeQueueRecord {
	long := "busmon: the merge-ready popup row and the merge detail, one verdict for both, the title wrapped to two lines and the rest cut, so the person reads the verdict first and the end of a long title never pushes the next row away"
	check := "full suite and Redis suite pass on a disposable broker; 9/9 mutants killed; the popup row, the detail and the sort read the verdict the pass stored and never derive it again, at 80 and 120 columns"
	return bus.MergeQueueRecord{AttemptedAt: at.UnixMilli(), ItemsAt: at.UnixMilli(), Source: "gh", Base: "dev",
		Items: []bus.MergeItem{{Number: 309, Title: "request priority", URL: "https://github.com/o/r/pull/309", Branch: "feat/request-priority",
			Head: mrGreen, Subjects: []string{"request-priority"}, ApprovedAt: at.Add(-time.Hour).UnixMilli(), Approvers: []string{"foureyes", "reviewer-codex"},
			Approvals: []bus.MergeApproval{{Reviewer: "foureyes", At: at.Add(-time.Hour).UnixMilli(), Message: "full suite and Redis suite pass"},
				{Reviewer: "reviewer-codex", At: at.Add(-2 * time.Hour).UnixMilli(), Message: "no findings"}},
			CI: "green", Conflict: "clean", Ready: true, Mergeable: true, Classified: true}},
		Blocked: []bus.MergeItem{
			{Number: 903, Title: long, Branch: "coder2/merge-ready-2", Head: mrAmber, Subjects: []string{"merge-ready-ux"},
				ApprovedAt: at.Add(-3 * time.Hour).UnixMilli(), Approvers: []string{"foureyes", "reviewer-codex"},
				Approvals: []bus.MergeApproval{{Reviewer: "foureyes", At: at.Add(-3 * time.Hour).UnixMilli(), Message: check}},
				CI:        "red", CIRed: []string{"build"}, Conflict: "conflict", Reasons: []string{"conflict with dev", "CI red: build"}, Classified: true},
			{Number: 904, Title: "older", Branch: "coder/e", Head: mrOlder, Subjects: []string{"task-e"}, ApprovedAt: at.Add(-30 * time.Minute).UnixMilli(),
				Approvers: []string{"foureyes"}, Approval: "stale", ApprovedHead: mrGreen, Reasons: []string{"stale approval: approved at f98091b, now e1e1e1e"}},
		}}
}

func mreadyShell(t *testing.T, w, h int) Model {
	t.Helper()
	pinLocal(t)
	m := shellWith(t, w, h, shellConfig{}, false)
	snap := m.snap
	snap.mergeQ, snap.mergeQRead = mrRecord(shellNow), true
	snap.pause = nil
	m.snap = snap
	m.refresh()
	return m
}

// The rows carry the verdict, the blocked rows included (attention's).
func TestMergeReadyItems(t *testing.T) {
	items := mergeItems(snapshot{mergeQ: mrRecord(shellNow), mergeQRead: true})
	if len(items) != 3 {
		t.Fatalf("%d rows: %+v", len(items), items)
	}
	by := map[int]attentionItem{}
	for _, it := range items {
		by[it.Number] = it
	}
	if g := by[309]; !g.Ready || g.Title != "request priority" || g.Head != mrGreen {
		t.Errorf("green: %+v", g)
	}
	if a := by[903]; a.Ready || len(a.Reasons) != 2 || a.Head != mrAmber {
		t.Errorf("amber: %+v", a)
	}
}

// The popup's merge row: "PR <n>  ● ready  <age>" or "PR <n>  ▲ <first
// reason>  <age>", then the title on at most two lines, the second cut with
// …; another row keeps its heading and one line of text.
func TestMergePopupRow(t *testing.T) {
	m := mreadyShell(t, 120, 40)
	items := mergeItems(m.snap)
	items = append(items, attentionItem{Rank: rankWait, Key: "wait:coder", Agent: "coder", Text: "which base?", At: shellNow.Add(-5 * time.Minute)})
	reminderOrder(items)
	m.ui.reminder = &reminderDialog{items: items}
	got := m.grid().plain()
	for _, want := range []string{
		"PR 309  " + GlyphWorking + " ready  1h",
		"PR 903  " + GlyphBlocked + " conflict with dev  3h",
		"PR 904  " + GlyphBlocked + " stale approval: approved at f98091b, now e1e1e1e  30m",
		"    request priority",
		"    busmon: the merge-ready popup row and the merge detail, one verdict for",
		"which base?",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	// the long title: two lines, the second cut with …, the third word-line never drawn
	y := reminderRow(t, m, "busmon: the merge-ready popup")
	lines := strings.Split(got, "\n")
	if second := strings.TrimRight(rectCols(lines[y+1], m.reminderRect()), " │"); !strings.HasSuffix(second, GlyphEllipsis) || strings.Contains(got, "next row away") {
		t.Errorf("second title line %q not cut with %s:\n%s", second, GlyphEllipsis, got)
	}
}

// Every row is reminderItemLines high (a heading, two text lines, a blank):
// a click on any of an item's text lines acts on it, on the blank on none.
func TestMergePopupItemAt(t *testing.T) {
	m := mreadyShell(t, 120, 40)
	items := mergeItems(m.snap)
	reminderOrder(items)
	m.ui.reminder = &reminderDialog{items: items}
	r := m.reminderRect()
	if reminderItemLines != 4 || r.H != 4*len(items)+2 {
		t.Fatalf("item height %d, rect %+v", reminderItemLines, r)
	}
	for line, want := range map[int]int{0: 0, 1: 0, 2: 0, 3: -1, 4: 1, 6: 1, 7: -1, 8: 2} {
		i, ok := m.reminderItemAt(r.X+4, r.Y+1+line)
		if want < 0 && ok || want >= 0 && (!ok || i != want) {
			t.Errorf("line %d: %d %v, want %d", line, i, ok, want)
		}
	}
}

// The order (spec §5): oldest first as before; the merge rows, in their own
// slots, ready first, then oldest; every other row keeps its place.
func TestMergePopupOrder(t *testing.T) {
	at := func(m int) time.Time { return shellNow.Add(-time.Duration(m) * time.Minute) }
	items := []attentionItem{
		{Rank: rankMerge, Key: "merge:pr:1", At: at(90)},              // amber, oldest
		{Rank: rankWait, Key: "wait:a", Agent: "a", At: at(80)},       // a wait between the merges
		{Rank: rankMerge, Key: "merge:pr:2", At: at(10), Ready: true}, // ready, newest
		{Rank: rankMerge, Key: "merge:pr:3", At: at(60), Ready: true}, // ready, older
		{Rank: rankAsk, Key: "ask:b", Agent: "b", At: at(5)},
	}
	reminderOrder(items)
	var keys []string
	for _, it := range items {
		keys = append(keys, it.Key)
	}
	if got := strings.Join(keys, " "); got != "merge:pr:3 wait:a merge:pr:2 merge:pr:1 ask:b" {
		t.Fatalf("%s", got)
	}
}

// The detail: the verdict first (green "● Ready to merge", amber "▲ Not
// ready: <reason>; <reason>"); a blocked row has its page; the reviewers'
// lines wrap at the pane's width and are never cut.
func TestMergeReadyDetail(t *testing.T) {
	rec := mrRecord(shellNow)
	page := func(head string, w int) []string {
		_, lines, _, _ := mergePage(rec, head, w)
		var out []string
		for _, l := range lines {
			out = append(out, lineText(l))
		}
		return out
	}
	if g := page(mrGreen, 120); g[0] != GlyphWorking+" Ready to merge" {
		t.Errorf("green first line %q", g[0])
	}
	a := page(mrAmber, 80)
	if a[0] != GlyphBlocked+" Not ready: conflict with dev; CI red: build" {
		t.Errorf("amber first line %q", a[0])
	}
	all := strings.Join(a, "\n")
	if !strings.Contains(all, "PR:") || !strings.Contains(all, "at 80 and 120") || !strings.Contains(all, "columns") {
		t.Errorf("the check line cut or the page missing:\n%s", all)
	}
	for _, l := range a {
		if Width(l) > 80 {
			t.Errorf("line wider than 80: %q", l)
		}
	}
	if o := page(mrOlder, 120); !strings.HasPrefix(o[0], GlyphBlocked+" Not ready: stale approval") {
		t.Errorf("older first line %q", o[0])
	}
}

// Goldens: the popup and the detail, green and amber, at 80 and 120 columns.
func TestMergeReadyGoldens(t *testing.T) {
	for _, sz := range [][2]int{{80, 24}, {120, 40}} {
		t.Run(fmt.Sprintf("%dx%d", sz[0], sz[1]), func(t *testing.T) {
			m := mreadyShell(t, sz[0], sz[1])
			items := mergeItems(m.snap)
			reminderOrder(items)
			m.ui.reminder = &reminderDialog{items: items}
			m.paint = newPainter(th)
			checkGolden(t, fmt.Sprintf("merge-ready-popup-%dx%d.txt", sz[0], sz[1]), m.grid().plain()+"\n")
			for name, head := range map[string]string{"green": mrGreen, "amber": mrAmber} {
				d := mreadyShell(t, sz[0], sz[1])
				d = run(t, d, d.push(page{kind: ovMerge, key: head}))
				d.paint = newPainter(th)
				checkGolden(t, fmt.Sprintf("merge-ready-detail-%s-%dx%d.txt", name, sz[0], sz[1]), d.grid().plain()+"\n")
			}
		})
	}
}

// foureyes on r1: green's dim note ("no CI", spec §3) is on the verdict line.
func TestMergeReadyDetailNote(t *testing.T) {
	rec := mrRecord(shellNow)
	rec.Items[0].Note = "no CI"
	_, lines, _, _ := mergePage(rec, mrGreen, 120)
	if got := lineText(lines[0]); got != GlyphWorking+" Ready to merge (no CI)" {
		t.Fatalf("%q", got)
	}
}

// foureyes on r1: a pr:<n> link opens a blocked row's page as Enter does,
// never "not in the merge queue"; a PR in neither list still says so.
func TestMergeReadyLinkToBlocked(t *testing.T) {
	for _, c := range []struct{ ref, head string }{{"pr:903", mrAmber}, {"pr:904", mrOlder}, {"pr:309", mrGreen}} {
		m := mreadyShell(t, 120, 40)
		m = run(t, m, m.openLink(c.ref))
		if p := m.rd.top(); p == nil || p.kind != ovMerge || p.key != c.head {
			t.Errorf("%s: page %+v, flash %q", c.ref, p, m.ui.flash)
		}
	}
	m := mreadyShell(t, 120, 40)
	m = run(t, m, m.openLink("pr:999"))
	if m.rd.open() || m.ui.flash != "#999 is not in the merge queue" {
		t.Errorf("pr:999: reader %v, flash %q", m.rd.open(), m.ui.flash)
	}
}

// foureyes' nit on r1: a git-fallback row (no PR number) names its branch in
// the heading; its text lines do not repeat "merge <branch>".
func TestMergePopupFallbackTitle(t *testing.T) {
	it := attentionItem{Rank: rankMerge, Key: "merge:branch:coder/x", Branch: "coder/x", Text: "merge coder/x (1 approval)"}
	t1, t2 := mergeTitleLines(it, 76)
	if got := strings.TrimSpace(lineText(t1)); got != "(1 approval)" || t2 != nil {
		t.Fatalf("%q %v", got, t2)
	}
	it.Text = "merge coder/x"
	if t1, _ := mergeTitleLines(it, 76); strings.TrimSpace(lineText(t1)) != "" {
		t.Fatalf("%q", lineText(t1))
	}
}
