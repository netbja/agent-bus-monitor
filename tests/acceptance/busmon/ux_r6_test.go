package busmon

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
)

// uxR6 (the redesign's build plan §6.6): the settings, the usage, the system.

var settingRe = regexp.MustCompile(`\b[a-z_]+\.[a-z_]+\b`)

// settingShown is the key of the selected setting, as the lines under the list
// name it: the only place that names a key.
func settingShown(s *Screen) string {
	for y := s.rows - 1; y > 0; y-- {
		for _, n := range settingRe.FindAllString(s.Line(y), -1) {
			if _, ok := config.Lookup(n); ok {
				return n
			}
		}
	}
	return ""
}

// openSettings opens the settings with C, or on one with /set.
func openSettings(t *testing.T, s *Screen, on string) {
	t.Helper()
	if on == "" {
		s.Press("C")
	} else {
		s.Type("/set " + on)
		s.Press(KeyEnter)
	}
	s.Until(6*time.Second, "the settings name the selected one's key", func() bool {
		k := settingShown(s)
		return k != "" && (on == "" || k == on)
	})
}

// TestUxR6OneCursor: from the opening ↓ and ↑ go from setting to setting, → and
// ← from group to group; nothing else takes them first.
func TestUxR6OneCursor(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxR6"))
	w.Set("waiting.popup_after", `"0"`)
	s := w.Launch(refCols, refRows)
	s.Settle(500*time.Millisecond, 6*time.Second)
	openSettings(t, s, "")
	at := func(key string) string {
		s.Press(key)
		s.Settle(200*time.Millisecond, 2*time.Second)
		return settingShown(s)
	}
	first := settingShown(s)
	second := at(KeyDown)
	if second == first {
		t.Fatalf("↓ stays on %s:\n%s", first, s.Text())
	}
	if up := at(KeyUp); up != first {
		t.Errorf("↓ then ↑ goes to %s, want %s", up, first)
	}
	next := at(KeyRight)
	if next == first || next == second {
		t.Errorf("→ stays in the group: %s", next)
	}
	if down := at(KeyDown); down == next || down == first || down == second {
		t.Errorf("→ then ↓ goes to %s, want the second of the next group", down)
	}
	if back := at(KeyLeft); back != first && back != second {
		t.Errorf("← goes to %s, want the first group again", back)
	}
}

// TestUxR6DefaultAsksFirst: d asks, y puts the default back; d alone, d again and
// again, or another key, writes nothing. The selected setting's default is said.
func TestUxR6DefaultAsksFirst(t *testing.T) {
	const key = "display.confirm_quit" // on by default
	w := NewWorld(t, forPR(t, "uxR6"))
	w.Set("waiting.popup_after", `"0"`)
	w.Set(key, "false")
	s := w.Launch(refCols, refRows)
	s.Settle(500*time.Millisecond, 6*time.Second)
	file := func() string {
		b, err := os.ReadFile(w.path("config/agentbus/config.toml"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	before := file()
	openSettings(t, s, key)
	if !regexp.MustCompile(`(?i)default`).MatchString(s.Text()) {
		t.Errorf("the selected setting does not say its default:\n%s", s.Text())
	}
	quiet := func(what string, keys ...string) {
		t.Helper()
		s.Press(keys...)
		time.Sleep(700 * time.Millisecond)
		if got := file(); got != before {
			t.Fatalf("%s wrote the settings:\n%s\nwas:\n%s", what, got, before)
		}
	}
	plain := s.Settle(300*time.Millisecond, 3*time.Second)
	quiet("d", "d")
	if s.Text() == plain {
		t.Errorf("d asks nothing:\n%s", s.Text())
	}
	quiet("d then n", "n")
	quiet("y with nothing asked", "y")
	for range 12 {
		s.Press("d")
	}
	quiet("d twelve times", "n")
	s.Press("d", "y")
	s.Until(5*time.Second, "d then y puts the default back", func() bool {
		return !regexp.MustCompile(`(?m)^\s*confirm_quit\s*=\s*false`).MatchString(file())
	})
}

// TestUxR6WhatWinsOverTheFile: a setting busmon's own argument decides says so on
// its line.
func TestUxR6WhatWinsOverTheFile(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxR6"))
	w.Set("waiting.popup_after", `"0"`)
	w.Set("display.limit", "80")
	s := w.Launch(refCols, refRows, "--limit", "33")
	s.Settle(500*time.Millisecond, 6*time.Second)
	openSettings(t, s, "display.limit")
	for y := 0; y < s.rows; y++ {
		if l := s.Line(y); strings.Contains(l, "--limit") && regexp.MustCompile(`\b(33|80)\b`).MatchString(l) {
			return
		}
	}
	t.Errorf("no line says that --limit wins over the file:\n%s", s.Text())
}

// budget is a provider's quota on the state line.
func (w *World) budget(provider string, session, weekly float64) {
	w.t.Helper()
	now := time.Now()
	win := func(name string, pct float64, d time.Duration) bus.BudgetWindow {
		return bus.BudgetWindow{Name: name, UsedPct: pct, ResetsAt: now.Add(d).Unix(), Minutes: int(d.Minutes()), ObservedAt: now.UnixMilli()}
	}
	if err := w.Bus.FencedPutBudgets(bgCtx(), leaseToken, map[string]bus.BudgetSnapshot{provider: {Provider: provider, SessionPct: session, WeeklyPct: weekly,
		TS: now.Unix(), ObservedAt: now.UnixMilli(), CollectedAt: now.UnixMilli(), Windows: []bus.BudgetWindow{win("5h", session, 2*time.Hour), win("7d", weekly, 90*time.Hour)}}}); err != nil {
		w.t.Fatal(err)
	}
}

// alike is the share of a's lines, blank ones left out, that b has too.
func alike(a, b string) float64 {
	in := map[string]bool{}
	for _, l := range strings.Split(steady(b), "\n") {
		in[l] = true
	}
	n, same := 0, 0
	for _, l := range strings.Split(steady(a), "\n") {
		if strings.Trim(l, " │") == "" {
			continue
		}
		if n++; in[l] {
			same++
		}
	}
	return float64(same) / float64(max(1, n))
}

// TestUxR6UsageWaysIn: U, /usage, /tokens and a click on a quota of the state line
// open the same page.
func TestUxR6UsageWaysIn(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxR6"))
	w.Set("waiting.popup_after", `"0"`)
	w.agentOn("coder", "working", "", "anthropic")
	w.budget("claude", 52, 19)
	s := w.Launch(refCols, refRows)
	s.Until(10*time.Second, "the state line has the quota", func() bool { return strings.Contains(s.Line(1), "52%") })
	board := s.Settle(500*time.Millisecond, 5*time.Second)
	s.Press("U")
	page := s.Settle(500*time.Millisecond, 5*time.Second)
	if alike(page, board) > 0.7 {
		t.Fatalf("U opens no page:\n%s", page)
	}
	s.Press(KeyEsc)
	sameScreen(t, s, "U then Esc", board)
	for _, way := range []string{"/usage", "/tokens", "a click"} {
		if way == "a click" {
			l := s.Line(1)
			s.Click(cellCol(l, strings.Index(l, "52%"))+1, 1)
		} else {
			s.Type(way)
			s.Press(KeyEnter)
		}
		got := s.Settle(500*time.Millisecond, 5*time.Second)
		if share := alike(page, got); share < 0.8 { // the label of the quota under the mouse may cover some
			t.Errorf("%s: %.0f%% of the page U opens:\n%s\nwant:\n%s", way, 100*share, got, page)
		}
		s.Press(KeyEsc)
		s.Settle(300*time.Millisecond, 3*time.Second)
	}
}

// part is the row of a part's title on the page /system opens, -1 when it is not
// drawn: the title is the first word of its line.
func part(s *Screen, re string) int {
	r := regexp.MustCompile(`^[\s│▶╭─]*(?:` + re + `)\b`)
	for y := 2; y < s.rows-1; y++ {
		if r.MatchString(s.Line(y)) {
			return y
		}
	}
	return -1
}

// systemWorld has a dispatcher installed as a service of this machine, and a
// systemctl that only notes what it is asked.
func systemWorld(t *testing.T) (w *World, asked func() string) {
	t.Helper()
	w = NewWorld(t, forPR(t, "uxR6"))
	w.Set("waiting.popup_after", `"0"`)
	w.budget("claude", 52, 19)
	log := w.path("systemctl.log")
	for _, name := range []string{"systemctl", "launchctl"} {
		w.write("bin/"+name, "#!/bin/sh\necho \"$*\" >> "+log+"\n")
		if err := os.Chmod(w.path("bin/"+name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Bus.MarkServicesInstalled(bgCtx(), bus.ServicesInstall{Kinds: []string{"dispatch", "missions"}, Manager: "systemd", Host: host}); err != nil {
		t.Fatal(err)
	}
	return w, func() string { b, _ := os.ReadFile(log); return string(b) }
}

// TestUxR6System: /system is one page with the services, the health, the language
// servers, the quotas and the versions, in this order; F3 and F5 open the same
// page.
func TestUxR6System(t *testing.T) {
	w, _ := systemWorld(t)
	s := w.Launch(refCols, 120) // room for the five parts at once
	board := s.Settle(500*time.Millisecond, 6*time.Second)
	s.Type("/system")
	s.Press(KeyEnter)
	parts := []string{"Services", "Health", `Code reading|Language servers|LSP`, `Quotas?`, `Versions?`}
	s.Until(8*time.Second, "/system has its five parts, in order", func() bool {
		y := part(s, "System")
		if y < 0 {
			return false
		}
		for _, p := range parts {
			at := part(s, p)
			if at <= y {
				return false
			}
			y = at
		}
		return true
	})
	if !strings.Contains(s.Text(), "52%") {
		t.Errorf("the page has no quota:\n%s", s.Text())
	}
	page := s.Settle(500*time.Millisecond, 5*time.Second)
	s.Press(KeyEsc)
	sameScreen(t, s, "/system then Esc", board)
	for _, k := range []struct{ name, key string }{{"F3", "\x1b[13~"}, {"F5", "\x1b[15~"}} {
		s.Press(k.key)
		s.Until(8*time.Second, k.name+" opens the page /system opens", func() bool { return alike(page, s.Text()) > 0.8 })
		s.Press(KeyEsc)
		sameScreen(t, s, k.name+" then Esc", board)
	}
}

// TestUxR6SystemAtItsPart: on a screen too short for the page, F3 shows the
// services and F5 the health; the restart after F3 asks before it acts.
func TestUxR6SystemAtItsPart(t *testing.T) {
	w, asked := systemWorld(t)
	s := w.Launch(refCols, 26)
	s.Settle(500*time.Millisecond, 6*time.Second)
	s.Press("\x1b[15~")
	s.Until(8*time.Second, "F5 shows the health", func() bool { y := part(s, "Health"); return y > 0 && y < s.rows/2 })
	s.Press(KeyEsc)
	s.Settle(300*time.Millisecond, 3*time.Second)
	s.Press("\x1b[13~")
	s.Until(8*time.Second, "F3 shows the services", func() bool { y := part(s, "Services"); return y > 0 && y < s.rows/2 })
	s.Press("X")
	s.WaitText(5*time.Second, "Restart dispatch of "+w.Project+"?")
	s.Press("X")
	time.Sleep(time.Second)
	s.Press(KeyEsc)
	time.Sleep(time.Second)
	if strings.Contains(asked(), "restart") {
		t.Errorf("X, X and Esc restarted a service: %s", asked())
	}
}
