package busmon

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// uxR4 (the redesign's build plan §6.4): the command line at the last row of the
// screen, and the projects in a window over the page.

var (
	timesRe   = regexp.MustCompile(`\d\d:\d\d(:\d\d)?|\d+(\.\d+)?(ms|s|m|h|d)(\d+[smh]?)?( ago)?\b|just now`)
	commandRe = regexp.MustCompile(`^[\s│▶›>]*/([a-z][a-z-]*)\b`)
	cmdMoreRe = regexp.MustCompile(`↓ (\d+) more`)
)

// steady is the screen without its times and the width they take: what two
// screens drawn some seconds apart are compared on.
func steady(text string) string {
	var out []string
	for _, l := range strings.Split(timesRe.ReplaceAllString(text, "~"), "\n") {
		out = append(out, strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if r == '─' { // a rule gives its cells to a title that grew
				return ' '
			}
			return r
		}, l)), " "))
	}
	return strings.Join(out, "\n")
}

// sameScreen waits until the screen is before again, its times left out.
func sameScreen(t *testing.T, s *Screen, what, before string) {
	t.Helper()
	if !s.WaitFor(4*time.Second, func(text string) bool { return steady(text) == steady(before) }) {
		t.Fatalf("%s does not give back the screen:\n%s\nwas:\n%s", what, s.Text(), before)
	}
}

// commandLine reads the command line: what is typed on the last row, the
// commands listed right above it, top first, and how many more there are.
func commandLine(s *Screen) (typed string, rows []string, more int, ok bool) {
	last := strings.TrimLeft(s.Line(s.rows-1), " │›>")
	if !strings.HasPrefix(last, "/") {
		return "", nil, 0, false
	}
	typed, _, _ = strings.Cut(last, "  ") // its keys are at the right
	for y := s.rows - 2; y > 0; y-- {
		m := commandRe.FindStringSubmatch(s.Line(y))
		if m == nil {
			break
		}
		rows = append([]string{m[1]}, rows...)
		if n := cmdMoreRe.FindStringSubmatch(s.Line(y)); n != nil {
			more, _ = strconv.Atoi(n[1])
		}
	}
	return strings.TrimRight(typed, " │▏█"), rows, more, true
}

// untilCommand waits for the command line, with typed on it.
func untilCommand(t *testing.T, s *Screen, what, typed string) (rows []string, more int) {
	t.Helper()
	s.Until(4*time.Second, what+": the last row holds "+typed, func() bool {
		got, rs, n, ok := commandLine(s)
		rows, more = rs, n
		return ok && got == typed
	})
	return rows, more
}

// TestUxR4CommandLineEverywhere: / draws the command line on the last row of
// each tab and page, eight commands above it and how many follow; Esc, once,
// gives back the screen.
func TestUxR4CommandLineEverywhere(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxR4"))
	w.Set("waiting.popup_after", `"0"`)
	w.InReview("r-card", "coder")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "r-card")
	for _, p := range []struct {
		name, key string
		page      bool
	}{
		{"the Board", "1", false}, {"the Plan", "2", false}, {"Activity", "3", false},
		{"services", "\x1b[13~", true}, {"health", "\x1b[15~", true}, {"usage", "U", true}, {"settings", "C", true}, {"help", "?", true},
	} {
		s.Press(p.key)
		before := s.Settle(700*time.Millisecond, 6*time.Second)
		s.Type("/")
		rows, more := untilCommand(t, s, p.name, "/")
		if len(rows) != 8 || more == 0 {
			t.Errorf("%s: / lists %d commands and %d more, want 8 and the rest counted:\n%s", p.name, len(rows), more, s.Text())
		}
		s.Press(KeyEsc)
		sameScreen(t, s, p.name+": / then Esc", before)
		if p.page {
			s.Press(KeyEsc)
			s.Settle(200*time.Millisecond, 3*time.Second)
		}
	}
}

// TestUxR4CommandChoosesCompletesRuns: ↓ and ↑ choose, Tab writes the chosen
// name, the list goes past its eighth row, Enter runs.
func TestUxR4CommandChoosesCompletesRuns(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxR4"))
	w.Set("waiting.popup_after", `"0"`)
	w.InReview("r-card", "coder")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "r-card")
	s.Type("/")
	rows, more := untilCommand(t, s, "the Board", "/")
	if len(rows) != 8 {
		t.Fatalf("/ lists %v, want eight commands", rows)
	}
	s.Press(KeyDown, KeyDown, KeyUp, KeyTab)
	untilCommand(t, s, "↓ ↓ ↑ Tab", "/"+rows[1])
	s.Press(KeyEsc)
	s.Type("/")
	untilCommand(t, s, "again", "/")
	for range 9 {
		s.Press(KeyDown)
	}
	if later, n := untilCommand(t, s, "↓ nine times", "/"); len(later) != 8 || n >= more || later[7] == rows[7] {
		t.Errorf("↓ nine times lists %v and %d more, want the list to go on from %v and %d", later, n, rows, more)
	}
	s.Press(KeyEsc)
	s.Type("/settings")
	if rows, _ := untilCommand(t, s, "a name typed", "/settings"); len(rows) == 0 || rows[0] != "settings" {
		t.Errorf("/settings lists %v, want it first", rows)
	}
	s.Press(KeyEnter)
	s.Until(4*time.Second, "/settings opens the settings", func() bool {
		_, _, _, line := commandLine(s)
		return !line && strings.Contains(s.Text(), "Settings")
	})
	s.Press(KeyEsc)
	s.Type("/sleep")
	s.Press(KeyEnter)
	s.WaitText(5*time.Second, "Suspend "+w.Project+"?")
	s.Press(KeyEsc)
	if p, err := w.Bus.Pause(bgCtx()); err != nil || p != nil {
		t.Errorf("/sleep, Enter and Esc paused the project: %v %v", p, err)
	}
}

// TestUxR4DraftIsKept: a command, or the projects' window, over a draft not
// sent keeps it, the chat beside the page or over it.
func TestUxR4DraftIsKept(t *testing.T) {
	const draft = "half a sentence for master"
	for _, cols := range []int{refCols, overCols} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := NewWorld(t, forPR(t, "uxR4"))
			w.Set("waiting.popup_after", `"0"`)
			s := openChatAt(t, w, cols)
			mark := w.LastCmdID()
			if chatText(s) == "" {
				t.Fatalf("c opened no chat:\n%s", s.Text())
			}
			s.Press("i")
			s.Type(draft)
			s.WaitText(3*time.Second, draft)
			back := func(what string) { // beside the page the chat stays; over it, c brings it back
				t.Helper()
				if cols < besideCols {
					s.Press("c")
				}
				s.Until(3*time.Second, what+": the draft is there", func() bool { return strings.Contains(chatText(s), draft) })
			}
			s.Press(KeyEsc) // the page has the keyboard
			s.Type("/")
			untilCommand(t, s, "with a draft kept", "/")
			s.Press(KeyEsc)
			back("after a command")
			if cols < besideCols {
				s.Press(KeyEsc)
			}
			s.Press("M")
			s.Until(8*time.Second, "M opens the projects", func() bool { _, ok := projectsWindow(s); return ok })
			s.Press(KeyEsc)
			back("after the projects")
			nothingSent(t, w, s, mark, "a command over a draft")
		})
	}
}

// projectsWindow is the frame whose top holds the title "Projects".
func projectsWindow(s *Screen) (Rect, bool) {
	for y := 0; y < s.rows; y++ {
		l := []rune(s.Line(y))
		at := strings.Index(string(l), "Projects")
		if at < 0 {
			continue
		}
		x := len([]rune(string(l)[:at]))
		x0, x1 := x, x
		for x0 >= 0 && l[x0] != '╭' {
			x0--
		}
		for x1 < len(l) && l[x1] != '╮' {
			x1++
		}
		if x0 < 0 || x1 == len(l) {
			continue
		}
		for y1 := y + 1; y1 < s.rows; y1++ {
			if b := []rune(s.Line(y1)); len(b) > x1 && b[x0] == '╰' && b[x1] == '╯' {
				return Rect{x0, y, x1, y1}, true
			}
		}
	}
	return Rect{}, false
}

// twoProjects is the world with another project on its broker.
func twoProjects(t *testing.T) (w *World, other *bus.Bus, name string) {
	t.Helper()
	w = NewWorld(t, forPR(t, "uxR4"))
	w.Set("waiting.popup_after", `"0"`)
	w.InReview("r-card", "coder")
	name = "zz" + w.Project
	other, err := bus.Open(bus.OnRedis(w.R), name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = bus.DeleteProject(bgCtx(), bus.OnRedis(w.R), name) })
	if _, err := other.Status(bgCtx(), "coder", "idle", "", bus.AgentIdent{}); err != nil {
		t.Fatal(err)
	}
	return w, other, name
}

// openProjectsWindow presses M and waits until every project is listed.
func openProjectsWindow(t *testing.T, s *Screen, names ...string) (r Rect) {
	t.Helper()
	s.Press("M")
	s.Until(10*time.Second, "M lists the projects in a window", func() bool {
		var ok bool
		r, ok = projectsWindow(s)
		for _, n := range names {
			ok = ok && strings.Contains(s.textIn(r), n)
		}
		return ok
	})
	return r
}

// TestUxR4ProjectsWindow: M, or a click on the project's name, opens the
// projects over the page, which stays drawn around; M, Esc or a click outside
// gives back the screen. Its columns are the page's.
func TestUxR4ProjectsWindow(t *testing.T) {
	w, _, name := twoProjects(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "r-card")
	for _, tab := range []string{"1", "2", "3"} {
		s.Press(tab)
		before := s.Settle(700*time.Millisecond, 6*time.Second)
		for _, how := range []string{"M", "Esc", "outside"} {
			r := openProjectsWindow(t, s, w.Project, name)
			if r.X0 < 2 || r.X1 > s.cols-3 || r.Y0 < 3 {
				t.Errorf("tab %s: the window is at %+v, want the page around it", tab, r)
			}
			if got, want := steady(strings.Join(strings.Split(s.Text(), "\n")[1:r.Y0], "\n")), steady(strings.Join(strings.Split(before, "\n")[1:r.Y0], "\n")); got != want {
				t.Errorf("tab %s: over the window the page reads\n%s\nwant\n%s", tab, got, want)
			}
			text := strings.ToLower(s.textIn(r))
			for _, c := range []string{"project", "state", "for you", "at work", "agents", "services", "last"} {
				if !strings.Contains(text, c) {
					t.Errorf("tab %s: the window has no column %q:\n%s", tab, c, text)
				}
			}
			switch how {
			case "M":
				s.Press("M")
			case "Esc":
				s.Press(KeyEsc)
			case "outside":
				s.Click(r.X0-2, r.Y0+1)
			}
			sameScreen(t, s, "tab "+tab+": the window closed with "+how, before)
		}
	}
	x, y, ok := s.Find(w.Project)
	if !ok || y > 1 {
		t.Fatalf("the header does not name the project:\n%s", s.Text())
	}
	s.Click(x+1, y)
	s.Until(8*time.Second, "a click on the project's name opens the window", func() bool { _, ok := projectsWindow(s); return ok })
}

// TestUxR4ProjectActionsAsk: in the window sleep, stop, back up, delete and open
// here each ask or say why not; a key that is no answer, then Esc, leaves every
// project as it was.
func TestUxR4ProjectActionsAsk(t *testing.T) {
	w, other, name := twoProjects(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "r-card")
	backups := func() (out []string) {
		_ = filepath.WalkDir(w.Home, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && regexp.MustCompile(`backup.*\.(tar|tgz|zst|gz|log)`).MatchString(p) {
				out = append(out, p)
			}
			return nil
		})
		return out
	}
	for _, act := range []struct{ name, key, asks string }{
		{"sleep", "Z", `Suspend ` + name + `\?`},
		{"stop", "x", `nothing to stop|unknown|Stop the services of ` + name}, // no service runs in a test
		{"back up", "b", `(?i)back ` + name + ` up\b.*\?|back up ` + name + `.*\?`},
		{"delete", "d", `(?i)delete [^│]*` + name + `|` + name + `[^│]* (live|running)`},
		{"open here", "o", `(?i)open ` + name + `.*\?`},
	} {
		openProjectsWindow(t, s, w.Project, name)
		s.Press(KeyDown) // the project busmon is on comes first
		s.Settle(300*time.Millisecond, 3*time.Second)
		before := s.Text()
		s.Press(act.key)
		s.Until(6*time.Second, act.name+" asks", func() bool {
			return s.Text() != before && regexp.MustCompile(act.asks).MatchString(s.Text())
		})
		s.Press(act.key) // the key that asks is never the answer
		time.Sleep(1500 * time.Millisecond)
		for range 3 {
			if _, ok := projectsWindow(s); !ok {
				break
			}
			s.Press(KeyEsc)
			s.Settle(300*time.Millisecond, 3*time.Second)
		}
		if p, err := other.Pause(bgCtx()); err != nil || p != nil {
			t.Errorf("%s paused %s: %v %v", act.name, name, p, err)
		}
		if a, err := other.Agents(bgCtx()); err != nil || len(a) != 1 {
			t.Errorf("%s: %s has the agents %v (%v), want coder", act.name, name, a, err)
		}
		if b := backups(); len(b) != 0 {
			t.Errorf("%s wrote %v", act.name, b)
		}
		if l := s.Line(0) + s.Line(1); strings.Contains(l, name) || !strings.Contains(l, w.Project) {
			t.Errorf("%s: busmon is on another project: %s", act.name, l)
		}
	}
}
