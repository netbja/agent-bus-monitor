package main

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/plan"
)

// plan-lifecycle §B5 (6b): the Releases list holds the next release, the
// current plan, the 5 latest past releases one per line, then the older
// ones grouped by month, one line each; enter on a month opens its
// releases in place, esc closes it; a release with no plan file reads a
// dim "–", never 0.
func TestReleasesList(t *testing.T) {
	tags := []releaseTag{
		{"v0.35.0", "2026-12-01"}, {"v0.34.1", "2026-11-29"}, {"v0.34.0", "2026-11-27"}, {"v0.33.0", "2026-11-20"},
		{"v0.32.0", "2026-11-12"}, {"v0.31.0", "2026-11-05"}, {"v0.30.0", "2026-11-01"},
		{"v0.29.0", "2026-10-28"}, {"v0.21.0", "2026-10-20"}, {"v0.20.0", "2026-10-02"}, {"v0.19.0", "2026-09-30"},
	}
	data := releaseData{read: true, tags: tags, plans: map[string]plan.File{
		"v0.35": {Plan: "v0.35", Tasks: make([]plan.Task, 11)}, "v0.34": {Plan: "v0.34", Tasks: make([]plan.Task, 4)}}}
	s := snapshot{releases: data}
	text := func(items []ListItem) []string {
		var out []string
		for _, it := range items {
			out = append(out, strings.TrimRight(it.Line.text(), " "))
		}
		return out
	}
	items := releaseItemsOf(s, shellNow, 60, "")
	got := text(items)
	want := []string{
		"next  0 decided ideas",
		"v0.35.0  2026-12-01  11 tasks",
		"v0.34.1  2026-11-29  " + GlyphEnDash,
		"v0.34.0  2026-11-27  4 tasks",
		"v0.33.0  2026-11-20  " + GlyphEnDash,
		"v0.32.0  2026-11-12  " + GlyphEnDash,
		"Nov 2026: v0.31.0, v0.30.0",
		"Oct 2026: v0.29.0, v0.21.0, v0.20.0",
		"Sep 2026: v0.19.0",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, it := range items {
		for _, sg := range it.Line { // same-role segments merge: the dash's own role, whatever it joined
			if strings.Contains(sg.Text, GlyphEnDash) && sg.Role != RoleDim {
				t.Errorf("the dash is %v in %q", sg.Role, sg.Text)
			}
		}
		if strings.HasPrefix(it.Line.text(), "Oct 2026") && (!it.Selectable || it.Key != releaseMonthKey+"2026-10") {
			t.Errorf("a month line is selectable, keyed by its month: %+v", it)
		}
	}
	open := text(releaseItemsOf(s, shellNow, 60, "2026-10"))
	if i := releaseLineIndex(open, "Oct 2026"); i < 0 || open[i+1] != "  v0.29.0  2026-10-28  "+GlyphEnDash || open[i+3] != "  v0.20.0  2026-10-02  "+GlyphEnDash || open[i+4] != "Sep 2026: v0.19.0" {
		t.Fatalf("October opened:\n%s", strings.Join(open, "\n"))
	}
	// A narrow column clips a long month line with its ellipsis.
	if l := releaseItemsOf(s, shellNow, 20, "")[7].Line; l.Width() > 20 {
		t.Fatalf("width %d: %q", l.Width(), l.text())
	}

	// On the shell: enter on a month opens it, esc closes it, the
	// selection staying on the month.
	m := planShellWith(t, v6Plan(), 160, 45, func(st *shared) { st.releases = data })
	m = keys(t, m, '2', 'V') // the list over the Plan (r7 §B10.6)
	m.lists.releases.Select(releaseMonthKey + "2026-10")
	m = keys(t, m, kEnter)
	if m.ui.releaseMonth != "2026-10" || !strings.Contains(strings.Join(text(m.lists.releases.items), "\n"), "  v0.21.0  2026-10-20") {
		t.Fatalf("enter did not open October: %q\n%s", m.ui.releaseMonth, strings.Join(text(m.lists.releases.items), "\n"))
	}
	if f := m.lists.releases.footer.text(); !strings.Contains(f, "enter open "+GlyphNone+" esc close") {
		t.Errorf("the footer while a month is open: %q", f)
	}
	m = keys(t, m, kEnter) // enter on the open month closes it
	if m.ui.releaseMonth != "" || m.lists.releases.Selected() != releaseMonthKey+"2026-10" {
		t.Fatalf("enter did not close October: %q sel %q", m.ui.releaseMonth, m.lists.releases.Selected())
	}
	if f := m.lists.releases.footer.text(); strings.Contains(f, "esc close") {
		t.Errorf("the footer with no month open: %q", f)
	}
	m = keys(t, m, kEnter)
	m = keys(t, m, kEsc)
	if m.ui.releaseMonth != "" || strings.Contains(strings.Join(text(m.lists.releases.items), "\n"), "  v0.21.0") || m.lists.releases.Selected() != releaseMonthKey+"2026-10" {
		t.Fatalf("esc did not close October: %q sel %q", m.ui.releaseMonth, m.lists.releases.Selected())
	}
}

func releaseLineIndex(ss []string, prefix string) int {
	for i, s := range ss {
		if strings.HasPrefix(s, prefix) {
			return i
		}
	}
	return -1
}
