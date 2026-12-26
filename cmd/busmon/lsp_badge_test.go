package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/codeintel"
)

// lspBE is a backend of a record, in phase.
func lspBE(phase, worktree string) bus.HelperBackend {
	return bus.HelperBackend{Worktree: worktree, Head: strings.Repeat("ab", 20), Server: "gopls", PID: 7, Started: 1, Phase: phase}
}

// lspKnown: the records were read.
var lspKnown = map[string]bool{"coder": true}

// lspShell is the shell at w by h with code-intel on, gopls installed and
// the relays' records recs.
func lspShell(t *testing.T, w, h int, recs map[string]*bus.HelperRecord) Model {
	t.Helper()
	m := newShell(shellConfig{project: "demo", self: "charlie"})
	m = step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	snap := shellFixture(shellNow)
	snap.lsp = lspFacts{on: true, known: lspKnown, missing: map[string]string{}}
	for _, a := range snap.agents { // the fixture's own records out of the way
		a.helper = nil
	}
	for n, r := range recs {
		if snap.agents[n] == nil {
			snap.agents[n] = &agentState{state: "idle", judgedAt: shellNow}
		}
		snap.agents[n].helper = r
	}
	return step(t, m, pollMsg{snap: snap, at: shellNow})
}

func lspRec(bs ...bus.HelperBackend) *bus.HelperRecord {
	return &bus.HelperRecord{State: bus.HelperOn, Memory: bus.HelperMemoryHard, At: shellNow.UnixMilli(), Backends: bs}
}

// What the acceptance test does not reach: a read that failed is never "lsp
// off", a server not installed gives way to what runs, a server busmon does
// not know, and no colour at all.
func TestLspBadge(t *testing.T) {
	gone := map[string]string{"gopls": "not installed"}
	ok := lspFacts{on: true, known: lspKnown}
	other := lspBE("indexing", "/w")
	other.Server = "pyright"
	for name, c := range map[string]struct {
		facts lspFacts
		recs  map[string]*bus.HelperRecord
		want  string
		role  Role
	}{
		"off in the settings":               {lspFacts{known: lspKnown}, map[string]*bus.HelperRecord{"coder": lspRec()}, "", RoleText},
		"never read":                        {lspFacts{on: true, known: map[string]bool{"coder": true, "docs": false}}, nil, "", RoleText},
		"no relay":                          {ok, nil, "lsp off", RoleMuted},
		"idle":                              {ok, map[string]*bus.HelperRecord{"coder": lspRec()}, "lsp go:idle", RoleMuted},
		"idle, not installed":               {lspFacts{on: true, known: lspKnown, missing: gone}, map[string]*bus.HelperRecord{"coder": lspRec()}, "lsp off", RoleMuted},
		"ready, not installed here":         {lspFacts{on: true, known: lspKnown, missing: gone}, map[string]*bus.HelperRecord{"coder": lspRec(lspBE("ready", "/w"))}, "lsp go:ok", RoleOK},
		"an error, not installed":           {lspFacts{on: true, known: lspKnown, missing: gone}, map[string]*bus.HelperRecord{"coder": {State: bus.HelperOn, Reason: bus.HelperReasonStart, Error: "x", At: shellNow.UnixMilli()}}, "lsp go:err", RoleError},
		"a server it does not know indexes": {ok, map[string]*bus.HelperRecord{"coder": lspRec(other, lspBE("ready", "/w"))}, "lsp go:ok", RoleOK},
		"a time in the future":              {ok, map[string]*bus.HelperRecord{"coder": {State: bus.HelperOn, At: shellNow.Add(time.Hour).UnixMilli()}}, "lsp go:err", RoleError},
	} {
		agents := map[string]*agentState{"docs": {}}
		for n, r := range c.recs {
			agents[n] = &agentState{helper: r}
		}
		l := lspBadgeLine(c.facts, agents, shellNow, true)
		if got := l.text(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
			continue
		}
		if c.want == "" {
			continue
		}
		if r := l[len(l)-1].Role; r != c.role {
			t.Errorf("%s: role %v, want %v", name, r, c.role)
		}
		if got, want := lspBadgeLine(c.facts, agents, shellNow, false).text(), strings.Split(c.want, ":")[0]; got != want {
			t.Errorf("%s, in colour: %q, want %q", name, got, want)
		}
	}
}

// At every width and tier, with the gauges' icons and without, the header's
// cells are the ones it has without the badge, which is one more item or none.
func TestLspBadgeTakesOnlyFreeRoom(t *testing.T) {
	badge := Line{{Text: "lsp ", Role: RoleMuted}, {Text: "go", Role: RoleOK}}
	shown, hidden, second := 0, 0, 0
	for _, icons := range []string{"", iconsNerd} {
		m := iconShell(t, 160, 45, icons)
		for w := 20; w <= 260; w++ {
			for _, tier := range []Tier{TierNarrow, TierMedium, TierWide} {
				for rows := 1; rows <= 2; rows++ {
					d := m.headerData()
					without, spans := headerLayout(d, w, tier, rows)
					d.lsp = badge
					with, spansWith := headerLayout(d, w, tier, rows)
					n := 0
					for _, s := range spansWith {
						if s.hit != hitLSP {
							continue
						}
						n++
						second += s.row
						r := []rune(with[s.row].text())
						if got := string(r[s.x : s.x+s.w]); got != "lsp go" {
							t.Fatalf("width %d: the span holds %q", w, got)
						}
						for x := s.x; x < s.x+s.w; x++ {
							r[x] = ' '
						}
						if string(r) != without[s.row].text() {
							t.Fatalf("width %d tier %v rows %d: the badge moves the header:\n%s\n%s", w, tier, rows, with[s.row].text(), without[s.row].text())
						}
					}
					if len(spansWith)-n != len(spans) || n > 1 {
						t.Fatalf("width %d: spans %+v, without %+v", w, spansWith, spans)
					}
					if n == 1 {
						shown++
						continue
					}
					hidden++
					for r := range with {
						if with[r].text() != without[r].text() {
							t.Fatalf("width %d: no badge, and the header differs", w)
						}
					}
				}
			}
		}
	}
	if shown == 0 || hidden == 0 || second == 0 {
		t.Fatalf("shown %d times, %d on the second line, hidden %d", shown, second, hidden)
	}
}

// The label: a line per backend, the worktree last so that a narrow screen
// cuts it and never the state; the error first; an agent's text filtered and
// the lines bounded; what a stale record says of its servers is not repeated.
func TestLspLabel(t *testing.T) {
	facts := lspFacts{on: true, known: lspKnown, version: "1", tags: map[string]string{"gopls": "v0.24.0"}}
	lines := func(f lspFacts, recs map[string]*bus.HelperRecord) []string {
		agents := map[string]*agentState{}
		for n, r := range recs {
			agents[n] = &agentState{helper: r}
		}
		return lspLabel(f, agents, shellNow)
	}
	has := func(got []string, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%q, want %q", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("line %d: %q, want %q", i, got[i], want[i])
			}
		}
	}
	has(lines(facts, map[string]*bus.HelperRecord{"foureyes": lspRec(lspBE("starting", "/w/c")), "coder": lspRec(lspBE("", "/w/a"), lspBE("indexing", "/w/b"))}),
		"gopls v0.24.0 (pins 1) · ready · coder · /w/a", "gopls v0.24.0 (pins 1) · indexing · coder · /w/b", "gopls v0.24.0 (pins 1) · starting · foureyes · /w/c")
	failed := lspRec(lspBE("ready", "/w/a"))
	failed.Reason, failed.Error = bus.HelperReasonStart, "no \u202eroom" // no control, so the record is valid: helperShow alone takes it out
	stale := lspRec(lspBE("ready", "/w/z"))
	stale.At = shellNow.Add(-time.Hour).UnixMilli()
	got := lines(facts, map[string]*bus.HelperRecord{"coder": stale, "docs": {State: bus.HelperOff}, "foureyes": failed})
	if len(got) != 3 || !strings.HasPrefix(got[0], "coder "+GlyphCross+" stale") || !strings.HasPrefix(got[1], "foureyes "+GlyphCross+" ") || !strings.HasSuffix(got[2], "/w/a") {
		t.Errorf("the errors, then the one server known: %q", got)
	}
	if s := strings.Join(got, "\n"); strings.ContainsRune(s, 0x202e) || !strings.Contains(s, "no room") {
		t.Errorf("a control is drawn: %q", s)
	}
	future, unread := lspRec(lspBE("ready", "/w/f")), lspRec(lspBE("ready", "/w/u"), lspBE("sleeping", "/w/v"))
	future.At = shellNow.Add(time.Hour).UnixMilli()
	for why, h := range map[string]*bus.HelperRecord{"in the future": future, "unreadable record": unread} {
		if got = lines(facts, map[string]*bus.HelperRecord{"coder": h}); len(got) != 1 || !strings.Contains(got[0], why) {
			t.Errorf("%s: its servers are not repeated: %q", why, got)
		}
	}
	var many []bus.HelperBackend
	for range codeIntelBackendLines + 4 {
		many = append(many, lspBE("ready", "/w"))
	}
	if got = lines(facts, map[string]*bus.HelperRecord{"coder": lspRec(many...)}); len(got) != codeIntelBackendLines+1 || got[codeIntelBackendLines] != "and 4 more" {
		t.Errorf("not bounded: %d lines, the last %q", len(got), got[len(got)-1])
	}
	has(lines(facts, map[string]*bus.HelperRecord{"coder": lspRec()}), "gopls v0.24.0 (pins 1) · not running: it starts at the next call")
	has(lines(facts, nil), "no code-intel relay runs in this project")
	facts.missing = map[string]string{"gopls": "not installed"}
	has(lines(facts, map[string]*bus.HelperRecord{"coder": lspRec()}), "gopls v0.24.0 (pins 1) · not installed: agentbus code-intel install")
	facts.missing = map[string]string{"gopls": "permission denied"}
	has(lines(facts, map[string]*bus.HelperRecord{"coder": lspRec()}), "gopls v0.24.0 (pins 1) · its file cannot be read: permission denied")
	has(lines(lspFacts{known: lspKnown}, map[string]*bus.HelperRecord{"coder": lspRec()}))
}

// The label is drawn under the badge, whole and on the screen, for the
// pointer and for a click, and follows the records while it shows.
func TestLspLabelDrawn(t *testing.T) {
	recs := map[string]*bus.HelperRecord{"coder": lspRec(lspBE("ready", "/w/a"), lspBE("indexing", "/w/"+strings.Repeat("long", 60)))}
	for name, act := range map[string]func(*testing.T, Model, int, int) Model{"hover": moveTo, "click": func(t *testing.T, m Model, x, y int) Model { return clickAt(t, m, x, y) }} {
		m := lspShell(t, 160, 45, recs)
		x, y := spanOf(t, m, hitLSP)
		m = act(t, m, x, y)
		if !strings.Contains(plainRow(m, y+1), "ready · coder · /w/a") || !strings.Contains(plainRow(m, y+2), "indexing · coder · /w/long") {
			t.Errorf("%s: no label:\n%s", name, m.grid().plain())
		}
		snap := m.snap
		snap.lsp.on = false
		m = step(t, m, pollMsg{snap: snap, at: shellNow})
		if s := m.grid().plain(); strings.Contains(s, "/w/a") || strings.Contains(plainRow(m, y), "lsp") {
			t.Errorf("%s: code-intel is off, the label stays:\n%s", name, s)
		}
	}
}

// The poll: on follows the settings even when the broker does not answer, the
// first read that fails shows nothing, a later one keeps what was read, and
// the snapshot carries it all to the header.
func TestPollReadsTheLspFacts(t *testing.T) {
	f := &fakeReader{calls: map[string]int{}, snaps: map[string]bus.AgentSnapshot{"coder": {State: "idle", TS: 1}}, helpersErr: errors.New("timeout")}
	st := &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}, health: health{ok: true}}
	roles := map[string]bool{"coder": true}
	st.codeIntelRolesOf = func() map[string]bool { return roles }
	st.lspServersOf = func() lspFacts { return lspFacts{version: "1"} }
	look := func(want string) {
		t.Helper()
		for i := range 5 {
			pollOnce(context.Background(), f, st, i)
		}
		s := takeSnapshot(st, shellNow)
		if got := lspBadgeLine(s.lsp, s.agents, shellNow, true).text(); got != want {
			t.Errorf("the badge is %q, want %q (%+v)", got, want, s.lsp)
		}
		if s.lsp.on && s.lsp.version != "1" {
			t.Errorf("the servers' facts are lost: %+v", s.lsp)
		}
	}
	look("")
	f.helpersErr, f.helpers = nil, map[string]bus.HelperRecord{"coder": *lspRec(lspBE("ready", "/w"))}
	look("lsp go:ok")
	f.helpersErr = errors.New("timeout")
	look("lsp go:ok")
	roles = nil
	look("")
	roles = map[string]bool{"coder": true} // back on, and the records of before are not read again yet
	f.helpersErr = errors.New("timeout")
	look("")
	f.helpersErr = nil
	look("lsp go:ok")
}

// The roles of code_intel.roles change while the broker does not answer: a
// role taken out loses its record at once, on the badge, its label and the
// agent's own row, and one put in is not known until it is read.
func TestLspRolesChangeOnAFailedRead(t *testing.T) {
	rec := func(phase string) bus.HelperRecord { return *lspRec(lspBE(phase, "/w")) }
	set := func(names ...string) map[string]bool {
		out := map[string]bool{}
		for _, n := range names {
			out[n] = true
		}
		return out
	}
	for name, c := range map[string]struct {
		before map[string]bool
		recs   map[string]bus.HelperRecord
		after  []map[string]bool // each with a read that fails
		want   string
		gone   string // whose record is no longer held
	}{
		"out, the role left has no relay":  {set("coder", "foureyes"), map[string]bus.HelperRecord{"coder": rec("ready")}, []map[string]bool{set("foureyes")}, "lsp off", "coder"},
		"out, the role left has one":       {set("coder", "foureyes"), map[string]bus.HelperRecord{"coder": rec("indexing"), "foureyes": rec("ready")}, []map[string]bool{set("foureyes")}, "lsp go:ok", "coder"},
		"in, never read":                   {set("coder"), map[string]bus.HelperRecord{"coder": rec("ready"), "foureyes": rec("indexing")}, []map[string]bool{set("coder", "foureyes")}, "", ""},
		"out and in again, not read since": {set("coder", "foureyes"), map[string]bus.HelperRecord{"coder": rec("ready")}, []map[string]bool{set("foureyes"), set("coder", "foureyes")}, "", "coder"},
	} {
		f := &fakeReader{calls: map[string]int{}, snaps: map[string]bus.AgentSnapshot{"coder": {State: "idle", TS: 1}, "foureyes": {State: "idle", TS: 1}}, helpers: c.recs}
		st := &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}, health: health{ok: true}}
		roles := c.before
		st.codeIntelRolesOf = func() map[string]bool { return roles }
		poll := func() snapshot {
			for i := range 5 {
				pollOnce(context.Background(), f, st, i)
			}
			return takeSnapshot(st, shellNow)
		}
		badge := func(s snapshot) string { return lspBadgeLine(s.lsp, s.agents, shellNow, true).text() }
		if got := badge(poll()); got == "" || got == "lsp off" {
			t.Fatalf("%s: setup: the badge is %q", name, got)
		}
		f.helpersErr = errors.New("timeout")
		var s snapshot
		for _, roles = range c.after {
			s = poll()
		}
		if got := badge(s); got != c.want {
			t.Errorf("%s: the badge is %q, want %q", name, got, c.want)
		}
		if c.gone != "" && (s.agents[c.gone].helper != nil || strings.Contains(strings.Join(lspLabel(s.lsp, s.agents, shellNow), "\n"), c.gone)) {
			t.Errorf("%s: %s's record is still shown", name, c.gone)
		}
		f.helpersErr = nil
		if badge(poll()) == "" {
			t.Errorf("%s: a good read, and no badge", name)
		}
	}
}

// The server's file in the pins' folder: there, absent, or not a file.
func TestLocalLspServers(t *testing.T) {
	home := t.TempDir()
	getenv := func(k string) string {
		return map[string]string{"HOME": home}[k]
	}
	pins, err := codeintel.LoadPins()
	if err != nil {
		t.Fatal(err)
	}
	of, bin := localLspServersOf(getenv), filepath.Join(pins.BinDir(getenv), "gopls")
	f := of()
	if f.missing["gopls"] != lspNotInstalled || f.version != pins.Version || f.tags["gopls"] != pins.Find("gopls").Tag {
		t.Errorf("nothing installed: %+v", f)
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if f = of(); f.missing["gopls"] == "" || f.missing["gopls"] == lspNotInstalled {
		t.Errorf("a folder in its place: %+v", f)
	}
	if err := os.Remove(bin); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if f = of(); f.missing["gopls"] != "" {
		t.Errorf("installed: %+v", f)
	}
	if f = localLspServersOf(func(string) string { return "" })(); f.missing["gopls"] == "" {
		t.Errorf("no home: %+v", f)
	}
}
