package busmon

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// uxR5 (the redesign's build plan §6.5): Activity is one journal, newest first,
// and takes History in.

var (
	journalRe = regexp.MustCompile(`\ball (\d+)\s+for you (\d+)\b`)
	waitingRe = regexp.MustCompile(`\b(\d+) new\b`)
	noDaysRe  = regexp.MustCompile(`(?i)\b(nothing|no entry|no entries)\b`)
)

// journal is Activity's own line: what it counts, and where.
func journal(s *Screen) (all, you, x, y int, ok bool) {
	for y := 1; y < s.rows; y++ {
		l := s.Line(y)
		if m := journalRe.FindStringSubmatchIndex(l); m != nil {
			all, _ = strconv.Atoi(l[m[2]:m[3]])
			you, _ = strconv.Atoi(l[m[4]:m[5]])
			return all, you, cellCol(l, m[0]), y, true
		}
	}
	return 0, 0, 0, 0, false
}

// clickJournal clicks "all" or "for you" on Activity's own line.
func clickJournal(t *testing.T, s *Screen, word string) {
	t.Helper()
	_, _, _, y, ok := journal(s)
	if !ok {
		t.Fatalf("Activity counts nothing:\n%s", s.Text())
	}
	l := s.Line(y)
	at := journalRe.FindStringIndex(l)[0]
	s.Click(cellCol(l, at+strings.Index(l[at:], word)), y)
}

// journalRows is the row of each of texts under Activity's own line, -1 for one
// not drawn.
func journalRows(s *Screen, texts ...string) []int {
	_, _, _, from, _ := journal(s)
	out := make([]int, len(texts))
	for i, text := range texts {
		out[i] = -1
		for y := from + 1; y < s.rows-1; y++ {
			if strings.Contains(s.Line(y), text) {
				out[i] = y
				break
			}
		}
	}
	return out
}

// newestFirst waits until texts are drawn, the first one on top.
func newestFirst(t *testing.T, s *Screen, what string, texts ...string) {
	t.Helper()
	s.Until(8*time.Second, what+": newest first", func() bool {
		rows := journalRows(s, texts...)
		return rows[0] > 0 && slices.IsSorted(rows) && len(slices.Compact(slices.Clone(rows))) == len(rows)
	})
}

// r5World has five entries: three to the person and two between agents, made in
// this order: you-1, team-1, you-2, team-2, you-3.
func r5World(t *testing.T) *World {
	t.Helper()
	w := NewWorld(t, forPR(t, "uxR5"))
	w.Set("waiting.popup_after", `"0"`)
	apart()
	for i := 1; i <= 3; i++ {
		w.toPerson("coder", fmt.Sprintf("you-%d says something", i))
		apart()
		if i < 3 {
			w.toAgent("coder", "docs", fmt.Sprintf("team-%d says something", i))
			apart()
		}
	}
	return w
}

// toAgent is a message between two agents.
func (w *World) toAgent(from, to, text string) {
	w.t.Helper()
	if _, err := w.Bus.Cmd(bgCtx(), from, to, "directive", "", text); err != nil {
		w.t.Fatal(err)
	}
}

// activity starts busmon and opens the tab.
func activity(t *testing.T, w *World, args ...string) *Screen {
	t.Helper()
	s := w.Launch(refCols, refRows, args...)
	s.Settle(500*time.Millisecond, 6*time.Second)
	s.Press("3")
	s.Until(8*time.Second, "Activity counts all, and what is for you", func() bool { _, _, _, _, ok := journal(s); return ok })
	return s
}

// TestUxR5NewestFirst: the newest entry is on top, and comes on top.
func TestUxR5NewestFirst(t *testing.T) {
	w := r5World(t)
	s := activity(t, w)
	newestFirst(t, s, "at the start", "you-3", "team-2", "you-2", "team-1", "you-1")
	w.toPerson("coder", "you-4 says something")
	newestFirst(t, s, "a new one", "you-4", "you-3", "team-2", "you-2", "team-1", "you-1")
}

// TestUxR5ForYou: "for you" counts and shows what is addressed to the person,
// by a click or the filter's word "you"; "all" gives back the rest.
func TestUxR5ForYou(t *testing.T) {
	w := r5World(t)
	s := activity(t, w)
	mine := func(how string, only bool) {
		t.Helper()
		s.Until(4*time.Second, fmt.Sprintf("%s: only what is for you: %v", how, only), func() bool {
			rows := journalRows(s, "you-3", "you-2", "you-1", "team-2", "team-1")
			return !slices.Contains(rows[:3], -1) && (rows[3] < 0) == only && (rows[4] < 0) == only
		})
	}
	mine("at the start", false)
	if all, you, _, _, _ := journal(s); you != 3 || all < 5 {
		t.Errorf("Activity counts %d and %d for you, want 3 for you and 5 or more in all", all, you)
	}
	clickJournal(t, s, "for you")
	mine("a click on for you", true)
	clickJournal(t, s, "all")
	mine("a click on all", false)
	s.Press("f")
	s.Type("you")
	s.Press(KeyEnter)
	mine("the filter you", true)
	s.Press(KeyEsc)
	mine("Esc", false)
	s.Press("f")
	s.Type("you you-2") // with a word, both hold
	s.Press(KeyEnter)
	s.Until(4*time.Second, "the filter you and a word", func() bool {
		rows := journalRows(s, "you-2", "you-3", "you-1", "team-2")
		return rows[0] > 0 && slices.Equal(rows[1:], []int{-1, -1, -1})
	})
}

// TestUxR5NewLinesDoNotMoveTheSelection: at the top the list follows; with the
// selection further down it stays on its entry, and a line counts what came.
func TestUxR5NewLinesDoNotMoveTheSelection(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxR5"))
	w.Set("waiting.popup_after", `"0"`)
	long := func(name string) string {
		return name + " starts, " + strings.Repeat("and goes on, ", 24) + "ends-" + name
	}
	for i := range 90 { // more than a screen
		w.toAgent("coder", "docs", fmt.Sprintf("old-%02d says something", i))
		apart()
	}
	for _, n := range []string{"alpha", "bravo", "charlie"} {
		w.toAgent("coder", "docs", long(n))
		apart()
	}
	s := activity(t, w, "--limit", "200")
	newestFirst(t, s, "at the start", "charlie", "bravo", "alpha", "old-89")
	s.Press(KeyDown, KeyDown) // the second or the third: ↓ with nothing selected may take the first
	s.Settle(300*time.Millisecond, 3*time.Second)
	rows := journalRows(s, "charlie", "bravo", "alpha")
	for i := range 3 {
		w.toAgent("docs", "coder", fmt.Sprintf("late-%d says something", i))
		apart()
	}
	s.Until(8*time.Second, "a line says that three came", func() bool {
		for r := 1; r < s.rows-1; r++ {
			if m := waitingRe.FindStringSubmatch(s.Line(r)); m != nil && m[1] == "3" && !strings.Contains(s.Line(r), "1 Board") {
				return true
			}
		}
		return false
	})
	if got := journalRows(s, "charlie", "bravo", "alpha"); !slices.Equal(got, rows) {
		t.Errorf("three lines came and the rows went from %v to %v", rows, got)
	}
	s.Press(KeyEnter)
	s.Until(4*time.Second, "the entry selected before they came opens", func() bool {
		return strings.Contains(s.Text(), "ends-bravo") || strings.Contains(s.Text(), "ends-alpha")
	})
	s.Press(KeyEsc)
	s.Press("\x1b[H") // Home: the top again
	newestFirst(t, s, "at the top", "late-2", "late-1", "late-0", "charlie")
	w.toAgent("docs", "coder", "last-one says something")
	newestFirst(t, s, "the top follows", "last-one", "late-2")
}

// TestUxR5EntryOpensInPlace: Enter shows an entry's whole text under its row,
// the others still drawn, and the way to its task: the card selected on the
// Board.
func TestUxR5EntryOpensInPlace(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxR5"))
	w.Set("waiting.popup_after", `"0"`)
	w.toAgent("coder", "docs", "before-it says something")
	apart()
	w.Accepted("r-other", "docs") // the older one: the card selected at the start
	apart()
	w.Request("r-task", "coder", "begin-task "+strings.Repeat("a long request, ", 20)+"end-task")
	if err := w.Bus.AcceptRequest(bgCtx(), "r-task", "coder"); err != nil {
		t.Fatal(err)
	}
	s := activity(t, w)
	s.Press("1")
	selected := func() bool { // the card's title is the request's first words
		x, y, _, ok := CardPos(s, Columns(t, s), "begin-task")
		return ok && framedAt(s, x, y)
	}
	s.WaitText(5*time.Second, "begin-task")
	if s.Settle(300*time.Millisecond, 3*time.Second); selected() {
		t.Fatalf("the task's card is selected before anything is opened:\n%s", s.Text())
	}
	s.Press("3")
	s.Until(8*time.Second, "the request is listed", func() bool { r := journalRows(s, "begin-task", "before-it"); return r[0] > 0 && r[1] > 0 })
	if strings.Contains(s.Text(), "end-task") {
		t.Fatalf("a closed entry shows its whole text:\n%s", s.Text())
	}
	for i := 0; i < 12 && !strings.Contains(s.Text(), "end-task"); i++ { // the request's row, whatever else the world wrote
		s.Press(KeyEsc)
		s.Press(KeyDown, KeyEnter)
		s.Settle(300*time.Millisecond, 3*time.Second)
	}
	rows := journalRows(s, "begin-task", "end-task", "before-it")
	if slices.Contains(rows, -1) || !slices.IsSorted(rows) {
		t.Fatalf("the entry is not open in place, want its text over the older row:\n%s", s.Text())
	}
	for y := rows[0]; y < rows[2]; y++ {
		if x := strings.Index(s.Line(y), "Board"); x >= 0 {
			s.Click(cellCol(s.Line(y), x), y)
			s.Until(5*time.Second, "its task is selected on the Board", func() bool {
				if _, _, _, _, on := journal(s); on {
					return false
				}
				return selected()
			})
			return
		}
	}
	t.Errorf("the open entry names no way to its task on the Board:\n%s", s.Text())
}

// archived writes entries in the project's history files, each some days ago.
func (w *World) archived(byAge map[int]string) {
	w.t.Helper()
	id, err := w.Bus.ClaimProjectID(bgCtx(), leaseToken, bus.NewProjectID())
	if err != nil {
		w.t.Fatal(err)
	}
	for age, text := range byAge {
		at := time.Now().AddDate(0, 0, -age).UTC()
		line, _ := json.Marshal(map[string]any{"stream": "cmd", "id": fmt.Sprintf("%d-0", at.UnixMilli()),
			"f": map[string]string{"from": "coder", "target": "docs", "type": "directive", "command": text}})
		w.write(filepath.Join("state/agentbus", w.Project, "history", id, at.Format("2006-01-02")+".jsonl"), string(line)+"\n")
	}
	w.write(filepath.Join("state/agentbus", w.Project, "history", id, "cursor.json"), "{}")
}

// pastTheEnd goes down the list until text is drawn; saw is every screen met.
func pastTheEnd(s *Screen, text string) (saw []string, ok bool) {
	for range 40 {
		s.Press(KeyPgDn, KeyDown)
		s.Settle(250*time.Millisecond, 3*time.Second)
		saw = append(saw, s.Text())
		if strings.Contains(s.Text(), text) {
			return saw, true
		}
	}
	return saw, false
}

// TestUxR5OlderDays: past the last live line the older days come from the
// history files, under the others; a period with none says so.
func TestUxR5OlderDays(t *testing.T) {
	w := r5World(t)
	w.archived(map[int]string{1: "yesterday-line says something", 12: "ancient-line says something"})
	s := activity(t, w)
	s.WaitText(5*time.Second, "you-1")
	saw, ok := pastTheEnd(s, "yesterday-line")
	if !ok {
		t.Fatalf("past the end no older day comes:\n%s", s.Text())
	}
	if rows := journalRows(s, "you-1", "yesterday-line"); rows[0] > 0 && rows[0] > rows[1] {
		t.Errorf("yesterday's line is over today's:\n%s", s.Text())
	}
	more, ok := pastTheEnd(s, "ancient-line")
	if !ok {
		t.Fatalf("the entry 12 days old never comes:\n%s", s.Text())
	}
	if !slices.ContainsFunc(append(saw, more...), func(text string) bool {
		_, below, _ := strings.Cut(text, "for you")
		return noDaysRe.MatchString(below)
	}) {
		t.Errorf("the days with no entry are not said:\n%s", s.Text())
	}
	if rows := journalRows(s, "yesterday-line", "ancient-line"); rows[0] > 0 && rows[0] > rows[1] {
		t.Errorf("the older day is over the newer:\n%s", s.Text())
	}
}

// TestUxR5NoArchive: with no history file, the end says that nothing older is
// on this machine; it is not left out.
func TestUxR5NoArchive(t *testing.T) {
	w := r5World(t)
	if _, err := os.Stat(w.path("state/agentbus/" + w.Project + "/history")); err == nil {
		t.Fatal("the world has a history folder")
	}
	s := activity(t, w)
	s.WaitText(5*time.Second, "you-1")
	for range 4 {
		s.Press(KeyPgDn, KeyDown)
	}
	s.Until(5*time.Second, "the end says there is no older day", func() bool {
		_, below, _ := strings.Cut(s.Text(), "for you")
		return regexp.MustCompile(`(?i)\bno (archive|history|older)\b|\bnothing older\b`).MatchString(below)
	})
}

// TestUxR5HOpensActivity: H, from the Board, opens the tab.
func TestUxR5HOpensActivity(t *testing.T) {
	w := r5World(t)
	s := w.Launch(refCols, refRows)
	s.Settle(500*time.Millisecond, 6*time.Second)
	s.Press("H")
	newestFirst(t, s, "H", "you-3", "team-2", "you-2")
	if _, _, _, _, on := journal(s); !on {
		t.Fatalf("H opens a page, not Activity: its counts are not drawn:\n%s", s.Text())
	}
	before := s.Text()
	s.Press("1")
	s.Until(4*time.Second, "1 after H leaves Activity", func() bool {
		_, _, _, _, on := journal(s)
		return !on
	})
	s.Press("3")
	sameScreen(t, s, "3 after H", before)
}

// TestUxR5KeysOfHistory: History's keys work in Activity: a the audit, t the
// selected entry's thread, o the days before; Esc gives the journal back.
func TestUxR5KeysOfHistory(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxR5"))
	w.Set("waiting.popup_after", `"0"`)
	w.archived(map[int]string{1: "yesterday-line says something"})
	if _, err := w.Bus.Audit(bgCtx(), bus.AuditEntry{Action: "merge", Actor: "master", Target: "audited-target", Outcome: "ok"}); err != nil {
		t.Fatal(err)
	}
	root, err := w.Bus.Cmd(bgCtx(), "coder", "docs", "directive", "", "root-line says something")
	if err != nil {
		t.Fatal(err)
	}
	apart()
	w.toAgent("coder", "docs", "aside-line says something")
	apart()
	if _, err := w.Bus.Cmd(bgCtx(), "docs", "coder", "reply", root, "answer-line says something"); err != nil {
		t.Fatal(err)
	}
	s := activity(t, w)
	listed := func(what string) {
		t.Helper()
		newestFirst(t, s, what, "answer-line", "aside-line", "root-line")
	}
	listed("at the start")
	if strings.Contains(s.Text(), "audited-target") || strings.Contains(s.Text(), "yesterday-line") {
		t.Fatalf("the audit or an older day is there before its key:\n%s", s.Text())
	}
	s.Press("a")
	s.Until(5*time.Second, "a shows the audit", func() bool { return strings.Contains(s.Text(), "audited-target") })
	s.Press(KeyEsc)
	listed("Esc after a")

	y := journalRows(s, "answer-line")[0]
	s.Click(cellCol(s.Line(y), strings.Index(s.Line(y), "answer-line")), y)
	s.Press("t")
	s.Until(5*time.Second, "t shows the entry's thread, and only it", func() bool {
		text := s.Text()
		return strings.Contains(text, "answer-line") && strings.Contains(text, "root-line") && !strings.Contains(text, "aside-line")
	})
	for i := 0; i < 3 && journalRows(s, "aside-line")[0] < 0; i++ { // the click may have opened the entry: Esc closes that too
		s.Press(KeyEsc)
		s.Settle(300*time.Millisecond, 3*time.Second)
	}
	listed("Esc after t")

	s.Press("o")
	s.Until(5*time.Second, "o reads the days before", func() bool { return journalRows(s, "yesterday-line")[0] > 0 })
}
