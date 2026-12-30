package busmon

import (
	"fmt"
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

// TestUxR6SelectedSetting: under the list, the selected setting says its key, its
// default when the file has another value, and when a change applies.
func TestUxR6SelectedSetting(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxR6"))
	w.Set("waiting.popup_after", `"0"`)
	w.Set("chat.width", "55")
	w.Set("display.limit", "33")
	s := w.Launch(refCols, refRows)
	s.Settle(500*time.Millisecond, 6*time.Second)
	for key, when := range map[string]string{"chat.width": `live|at once|now|immediately`, "display.limit": `(?:[a-z]+ ){0,4}(?:re)?starts?`} {
		k, _ := config.Lookup(key)
		openSettings(t, s, key)
		s.Settle(300*time.Millisecond, 3*time.Second)
		var under []string
		for y := range s.rows - 1 {
			if strings.Contains(s.Line(y), key) {
				under = nil // the last line that names it, and what follows
			}
			under = append(under, strings.Trim(s.Line(y), " │"))
		}
		text := strings.Join(under, " ")
		if !regexp.MustCompile(`(?i)\bdefault\W+(?:\w+\W+){0,3}` + regexp.QuoteMeta(fmt.Sprint(k.Default)) + `\b`).MatchString(text) {
			t.Errorf("%s does not say its default, %v:\n%s", key, k.Default, s.Text())
		}
		if !regexp.MustCompile(`(?i)\bappl(?:y|ies) (?:` + when + `)\b`).MatchString(text) {
			t.Errorf("%s does not say when a change applies, want %s:\n%s", key, when, s.Text())
		}
		s.Press(KeyEsc)
		s.Settle(300*time.Millisecond, 3*time.Second)
	}
}

// TestUxR6DefaultAsksFirst: d asks, y puts the default back; d alone, d again and
// again, or another key, writes nothing.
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

// quarterK is the thousands of tokens read in quarter i of the last 24 hours, the
// oldest first; a hundred thousand more are written. No two quarters agree.
func quarterK(i int) int { return 101 + i }

// usageWorld has two agents' tokens of today, of two earlier days and of each
// quarter of the last 24 hours, the first of which starts at from. Its clock reads
// about noon: no day ends during a test.
func usageWorld(t *testing.T) (w *World, zone *time.Location, from int64) {
	t.Helper()
	w = NewWorld(t, forPR(t, "uxR6"))
	w.Set("waiting.popup_after", `"0"`)
	w.agentOn("coder", "working", "", "anthropic")
	w.budget("claude", 52, 19)
	now := time.UnixMilli(w.Now())
	if left := 900 - now.Unix()%900; left < 40 { // nor does a quarter
		time.Sleep(time.Duration(left+1) * time.Second)
		now = time.UnixMilli(w.Now())
	}
	name := fmt.Sprintf("Etc/GMT%+d", now.UTC().Hour()-12) // Etc/GMT-3 is three hours ahead
	zone, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	w.Extra = append(w.Extra, "TZ="+name)
	day := func(back int) string { return now.In(zone).AddDate(0, 0, -back).Format("2006-01-02") }
	if err := w.Bus.FencedPutTokens(bgCtx(), leaseToken, map[string]bus.TokenRow{
		bus.TokenKey(day(0), "coder", "anthropic"): {In: 4_000_000, Out: 700_000, N: 9},
		bus.TokenKey(day(0), "docs", "anthropic"):  {In: 600_000, Out: 110_000, N: 9},
		bus.TokenKey(day(3), "coder", "anthropic"): {In: 8_400_000, N: 9},
		bus.TokenKey(day(5), "coder", "anthropic"): {In: 8_600_000, N: 9},
	}, false); err != nil {
		t.Fatal(err)
	}
	from = now.Unix() - now.Unix()%900 - 95*900
	rows := map[string]bus.TokenRow{}
	for i := range bus.TokenQuarters {
		rows[bus.TokenQuarterKey(from+int64(i)*900, "coder", "anthropic")] = bus.TokenRow{In: int64(quarterK(i)) * 1000, Out: int64(quarterK(i)+100) * 1000, N: 1}
	}
	if err := w.Bus.FencedPutTokenQuarters(bgCtx(), leaseToken, rows, false); err != nil {
		t.Fatal(err)
	}
	return w, zone, from
}

// lineWith is whether one line under the state line has every word of re.
func lineWith(s *Screen, re ...string) bool {
	var res []*regexp.Regexp
	for _, r := range re {
		res = append(res, regexp.MustCompile(r))
	}
	for y := 2; y < s.rows; y++ {
		l, all := s.Line(y), true
		for _, r := range res {
			all = all && r.MatchString(l)
		}
		if all {
			return true
		}
	}
	return false
}

// hourMark is where an hour is written under the chart.
type hourMark struct{ x, y int }

// chartHours are the hours under the chart of the last 24 hours.
func chartHours(s *Screen) (out []hourMark) {
	for y := 2; y < s.rows; y++ {
		l := s.Line(y)
		at := regexp.MustCompile(`\b[012]\d(?::00|h)`).FindAllStringIndex(l, -1)
		if len(at) < 4 || len(at) <= len(out) {
			continue
		}
		out = nil
		for _, m := range at {
			out = append(out, hourMark{cellCol(l, m[0]), y})
		}
	}
	return out
}

// missingPanels names the panels of the usage that are not on screen, each known by
// a figure only it has.
func missingPanels(s *Screen) (out []string) {
	for _, p := range []struct {
		name string
		on   bool
	}{
		{"the limits of the accounts", lineWith(s, `\b52%`) && lineWith(s, `\b19%`)},
		{"the last 24 hours", len(chartHours(s)) > 0},
		{"the seven days", lineWith(s, `\b8\.4M`) && lineWith(s, `\b8\.6M`)},
		{"the agents today", lineWith(s, `\bcoder\b`, `\b4\.7M`) && lineWith(s, `\bdocs\b`, `\b710k`)},
		{"what to remember", lineWith(s, `\b3\.2M`)}, // a usual day: 22.41M over seven
	} {
		if !p.on {
			out = append(out, p.name)
		}
	}
	return out
}

// quarterRead is the quarter of an hour the page reads, -1 when none: its start,
// its end, and what was read and written in it, on one line.
func quarterRead(s *Screen, zone *time.Location, from int64) int {
	text := s.Text()
	for i := range bus.TokenQuarters {
		at := func(q int) string { return time.Unix(from+int64(q)*900, 0).In(zone).Format("15:04") }
		k := func(n int) string { return fmt.Sprintf(`\b%d(?:\.0)?(?:k|\D?000)\b`, n) }
		if strings.Contains(text, at(i)) && lineWith(s, at(i)+`\D+`+at(i+1), k(quarterK(i)), k(quarterK(i)+100)) {
			return i
		}
	}
	return -1
}

// TestUxR6UsageReadsAQuarter: the usage has its five panels; the arrows go from
// quarter to quarter, and a click on the chart reads the one under it.
func TestUxR6UsageReadsAQuarter(t *testing.T) {
	w, zone, from := usageWorld(t)
	s := w.Launch(refCols, refRows)
	s.Until(10*time.Second, "the state line has the quota", func() bool { return strings.Contains(s.Line(1), "52%") })
	s.Press("U")
	s.WaitFor(6*time.Second, func(string) bool { return len(missingPanels(s)) == 0 })
	if no := missingPanels(s); len(no) > 0 {
		t.Fatalf("the usage page lacks %s:\n%s", strings.Join(no, ", "), s.Text())
	}
	if q := quarterRead(s, zone, from); q >= 0 {
		t.Fatalf("quarter %d is read before a key:\n%s", q, s.Text())
	}
	hours := chartHours(s)

	s.Press(KeyLeft)
	s.Until(3*time.Second, "← reads a quarter of an hour", func() bool { return quarterRead(s, zone, from) >= 0 })
	first := quarterRead(s, zone, from)
	s.Press(KeyLeft)
	s.Until(3*time.Second, "← again reads the quarter before", func() bool { return quarterRead(s, zone, from) == first-1 })
	s.Press(KeyRight)
	s.Until(3*time.Second, "→ reads the quarter after", func() bool { return quarterRead(s, zone, from) == first })

	// Every quarter has a bar: the lowest row of the bars runs from the oldest quarter
	// to the newest. The second hour is one of the chart's: a figure beside it may
	// read as an hour too.
	y, left, right := hours[1].y-2, hours[1].x, hours[1].x
	bar := func(x int) bool {
		c := s.Cell(x, y)
		return c != nil && !strings.Contains(" │", c.Content) && c.Content != ""
	}
	for bar(left - 1) {
		left--
	}
	for bar(right + 1) {
		right++
	}
	if right-left < 60 {
		t.Fatalf("the bars of 24 hours go from column %d to %d of row %d:\n%s", left, right, y, s.Text())
	}
	// quarters are those a column covers, one or two of them, the day being spread over
	// the bars' columns.
	n := right - left + 1
	quarters := func(x int) (first, last int) {
		return (x - left) * bus.TokenQuarters / n, ((x-left+1)*bus.TokenQuarters - 1) / n
	}
	var at []int
	for x := left; x <= right; x++ { // the columns of one quarter alone, and twelve side by side
		if first, last := quarters(x); first == last || x-(left+right)/2 >= 0 && x-(left+right)/2 < 12 {
			at = append(at, x)
		}
	}
	for _, x := range append(at, left, right) {
		first, last := quarters(x)
		if x == left { // the ends are the oldest and the newest
			last = 0
		}
		if x == right {
			first = bus.TokenQuarters - 1
		}
		was := quarterRead(s, zone, from)
		away, by := KeyLeft, -3
		if was < 3 {
			away, by = KeyRight, 3
		}
		s.Press(away, away, away) // off what the last click read
		s.Until(3*time.Second, "three quarters away", func() bool { return quarterRead(s, zone, from) == was+by })
		s.Click(x, y)
		got := -1
		if !s.WaitFor(3*time.Second, func(string) bool { got = quarterRead(s, zone, from); return got >= first && got <= last }) {
			t.Errorf("a click on column %d, of the bars' %d to %d, reads quarter %d, want %d to %d", x, left, right, got, first, last)
		}
	}
}

// TestUxR6UsageWaysIn: U, /usage, /tokens and a click on a quota of the state line
// open the same page.
func TestUxR6UsageWaysIn(t *testing.T) {
	w, _, _ := usageWorld(t)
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
		if no := missingPanels(s); len(no) > 0 {
			t.Errorf("%s: the page lacks %s:\n%s", way, strings.Join(no, ", "), got)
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
