package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	guardian "github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/holderdrain"
	"github.com/netbja/agent-bus-monitor/internal/pidlock"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// dev-review D.9: /drain asks, runs the drain as a child, draws its record.

var drainNow = time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)

type drainWorld struct {
	t       *testing.T
	m       Model
	st      *shared
	dir     string
	refused string
	build   string
	buildE  error
	look    termhost.Look
	lookE   error
	runs    [][]string
	runE    error
	done    chan error
}

// newDrainWorld is busmon on demo, whose coder and docs are on build v1 and
// master on v2, the current one.
func newDrainWorld(t *testing.T) *drainWorld {
	t.Helper()
	w := &drainWorld{t: t, dir: t.TempDir(), build: "v2", done: make(chan error, 1), st: &shared{agents: map[string]*agentState{}}}
	w.look = termhost.Look{Answered: 2, Terms: []termhost.Term{
		{ID: "b1/t2", Name: "docs", Project: "demo", Build: "v1", Alive: true},
		{ID: "b1/t1", Name: "coder", Project: "demo", Build: "v1", Alive: true},
		{ID: "b2/t1", Name: "master", Project: "demo", Build: "v2", Alive: true},
		{ID: "b1/t3", Name: "gone", Project: "demo", Build: "v1"},
		{ID: "b1/t4", Name: "other", Project: "another", Build: "v1", Alive: true},
	}}
	w.m = fixtureShell(t, 160, 48)
	w.m.cfg.project = "demo"
	w.m.cfg.drain = &drainSource{
		caller: func(context.Context, string) string { return w.refused },
		build:  func(context.Context) (string, error) { return w.build, w.buildE },
		look:   func(context.Context) (termhost.Look, error) { return w.look, w.lookE },
		run: func(args []string, log string) (<-chan error, error) {
			w.runs = append(w.runs, args)
			return w.done, w.runE
		},
		dir: w.dir,
	}
	w.poll()
	return w
}

// poll delivers what the watcher read, through takeSnapshot.
func (w *drainWorld) poll() {
	w.t.Helper()
	w.st.drain = readDrain(w.dir)
	w.m = step(w.t, w.m, pollMsg{snap: takeSnapshot(w.st, drainNow), at: drainNow})
}

// open runs /drain to the end of its look.
func (w *drainWorld) open() {
	w.t.Helper()
	cmd := w.m.openDrain()
	if cmd != nil {
		w.m = step(w.t, w.m, cmd())
	}
}

// answer presses k and returns the command it gives, not run.
func (w *drainWorld) answer(k rune) tea.Cmd {
	w.t.Helper()
	next, cmd := w.m.Update(keyMsg(k))
	w.m = next.(Model)
	return cmd
}

// yes answers y, and gives the command that waits for the child's exit.
func (w *drainWorld) yes() tea.Cmd {
	w.t.Helper()
	cmd := w.answer('y')
	if cmd == nil {
		w.t.Fatal("the yes starts nothing")
	}
	next, wait := w.m.Update(cmd())
	w.m = next.(Model)
	return wait
}

func (w *drainWorld) record(ls ...holderdrain.Line) {
	w.t.Helper()
	var b strings.Builder
	for _, l := range ls {
		j, err := json.Marshal(l)
		if err != nil {
			w.t.Fatal(err)
		}
		b.Write(append(j, '\n'))
	}
	path := filepath.Join(w.dir, holderdrain.RecordFile)
	if err := os.WriteFile(path+".new", []byte(b.String()), 0o600); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		w.t.Fatal(err)
	}
}

func (w *drainWorld) screen() string { return w.m.grid().plain() }

// exitErr is a child's exit with code.
func exitErr(t *testing.T, code string) error {
	t.Helper()
	err := exec.Command("sh", "-c", "exit "+code).Run()
	var e *exec.ExitError
	if !errors.As(err, &e) {
		t.Fatalf("exit %s: %v", code, err)
	}
	return err
}

var leftForYes = []holderdrain.Line{
	{Role: "docs", State: holderdrain.StateLeft, Text: "left", Term: "b1/t2", UnknownBackground: true},
	{Role: "coder", State: holderdrain.StateLeft, Text: "left", Term: "b1/t1", UnknownBackground: true, NewConversation: true},
	{Role: "master", State: holderdrain.StateMoved, Text: "moved"},
	{State: holderdrain.StateEnded, Text: "holder drain: 1 moved, 2 left", At: drainNow.UnixMilli()},
}

func TestDrainAsksThenRuns(t *testing.T) {
	w := newDrainWorld(t)
	w.open()
	want := "Move 2 agents to build v2? coder: on build v1 docs: on build v1 An agent at work moves once it is idle. agentbus holder drain demo"
	if got := dialogText(w.m); got != want {
		t.Fatalf("dialog %q, want %q", got, want)
	}
	if cmd := w.answer('n'); cmd != nil || len(w.runs) != 0 {
		t.Fatalf("a no runs %v", w.runs)
	}
	w.open()
	w.yes()
	if len(w.runs) != 1 || strings.Join(w.runs[0], " ") != "--project demo holder drain demo" {
		t.Fatalf("ran %v, want one drain of demo", w.runs)
	}
	w.open()
	if dialogText(w.m) != "" || !strings.Contains(w.m.ui.flash, "already running") {
		t.Errorf("a second /drain while it runs: dialog %q, said %q", dialogText(w.m), w.m.ui.flash)
	}
}

// --host reaches the child, and the command the person reads.
func TestDrainKeepsTheHost(t *testing.T) {
	w := newDrainWorld(t)
	w.m.cfg.brokerHost = "box"
	w.open()
	if !strings.Contains(dialogText(w.m), "agentbus --host box holder drain demo") {
		t.Errorf("dialog %q", dialogText(w.m))
	}
	w.yes()
	if strings.Join(w.runs[0], " ") != "--host box --project demo holder drain demo" {
		t.Errorf("ran %v", w.runs)
	}
}

// Each look that fails, or sees a part only, is said and asks nothing: never
// "nothing on an older build".
func TestDrainAsksNothingWhenItCannotKnow(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(*drainWorld)
		want string
	}{
		"an agent's":     {func(w *drainWorld) { w.refused = "it is the person's act" }, "it is the person's act"},
		"look failed":    {func(w *drainWorld) { w.lookE = errors.New("no run directory") }, "nothing is done: no run directory"},
		"silent holder":  {func(w *drainWorld) { w.look.Silent = []termhost.SilentHolder{{}} }, "nothing is done"},
		"no holder":      {func(w *drainWorld) { w.look = termhost.Look{} }, "run agentbus holder drain demo where the agents run"},
		"build unknown":  {func(w *drainWorld) { w.buildE = errors.New("does not say its build") }, "does not say its build"},
		"none on an old": {func(w *drainWorld) { w.build = "v1"; w.look.Terms = w.look.Terms[:2] }, "older build: nothing to drain"},
		"lock unreadable": {func(w *drainWorld) {
			if err := os.Symlink("nowhere", filepath.Join(w.dir, holderdrain.LockFile)); err != nil {
				t.Fatal(err)
			}
		}, "cannot be told"},
		"small screen": {func(w *drainWorld) { w.m = step(w.t, w.m, tea.WindowSizeMsg{Width: 160, Height: 11}) }, "too small"},
		"no source":    {func(w *drainWorld) { w.m.cfg.drain = nil }, "agentbus holder drain demo"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newDrainWorld(t)
			c.edit(w)
			w.open()
			if dialogText(w.m) != "" || len(w.runs) != 0 {
				t.Fatalf("dialog %q, ran %v", dialogText(w.m), w.runs)
			}
			if !strings.Contains(w.m.ui.flash, c.want) {
				t.Errorf("said %q, want %q", w.m.ui.flash, c.want)
			}
			if name != "none on an old" && strings.Contains(w.m.ui.flash, "nothing to drain") {
				t.Errorf("an unknown reads as nothing to drain: %q", w.m.ui.flash)
			}
		})
	}
}

// A drain of a shell that starts between the question and the yes: refused then.
func TestDrainYesLooksAgain(t *testing.T) {
	w := newDrainWorld(t)
	w.open()
	f, err := pidlock.Take(filepath.Join(w.dir, holderdrain.LockFile))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w.yes()
	if len(w.runs) != 0 || w.m.ui.drain.own || !strings.Contains(w.m.ui.flash, "already running") {
		t.Errorf("ran %v, own %v, said %q", w.runs, w.m.ui.drain.own, w.m.ui.flash)
	}
}

func TestDrainNotStarted(t *testing.T) {
	w := newDrainWorld(t)
	w.runE = errors.New("no such file")
	w.open()
	w.yes()
	if w.m.ui.drain.own || !strings.Contains(w.m.ui.flash, "not started: no such file") {
		t.Errorf("own %v, said %q", w.m.ui.drain.own, w.m.ui.flash)
	}
}

// The last question lists what its yes passes; the yes works at once, though
// the drawn copy still says that the first drain runs.
func TestDrainLastQuestion(t *testing.T) {
	w := newDrainWorld(t)
	w.open()
	wait := w.yes()
	f, err := pidlock.Take(filepath.Join(w.dir, holderdrain.LockFile))
	if err != nil {
		t.Fatal(err)
	}
	w.record(leftForYes...)
	w.poll()
	f.Close()
	w.done <- exitErr(t, "3")
	w.m = step(t, w.m, wait())
	if !w.m.snap.drain.running {
		t.Fatal("the drawn copy is fresh: the test proves nothing")
	}
	d := w.m.ui.dialog
	if d == nil {
		t.Fatalf("no last question:\n%s", w.screen())
	}
	want := []string{
		"docs (b1/t2): its background work cannot be read",
		"coder (b1/t1): its background work cannot be read; " + holderdrain.LostConversation,
	}
	if !slices.Equal(d.Body, want) {
		t.Errorf("body %q, want %q", d.Body, want)
	}
	w.yes()
	if got := strings.Join(w.runs[len(w.runs)-1], " "); len(w.runs) != 2 ||
		got != "--project demo holder drain demo --unknown-background docs=b1/t2,coder=b1/t1 --new-conversation coder=b1/t1" {
		t.Errorf("ran %v", w.runs)
	}
}

// The last question comes only from the record that the drain busmon started
// wrote, after an exit that says agents are left.
func TestDrainLastQuestionOnlyOfItsOwnDrain(t *testing.T) {
	for name, c := range map[string]struct {
		before, after bool // the record is written before the start, after it
		code          string
	}{
		"the record of an earlier drain": {before: true, code: "3"},
		"refused":                        {after: true, code: "2"},
		"done":                           {after: true, code: "0"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newDrainWorld(t)
			if c.before {
				w.record(leftForYes...)
			}
			w.open()
			wait := w.yes()
			if c.after {
				w.record(leftForYes...)
			}
			if c.code == "0" {
				w.done <- nil
			} else {
				w.done <- exitErr(t, c.code)
			}
			w.m = step(t, w.m, wait())
			w.poll()
			if dialogText(w.m) != "" {
				t.Errorf("asks %q", dialogText(w.m))
			}
		})
	}
}

// Another dialog is open, or the screen too small: the question waits, said on
// the drain's row, and takes no key.
func TestDrainLastQuestionWaitsForTheScreen(t *testing.T) {
	w := newDrainWorld(t)
	w.open()
	wait := w.yes()
	w.record(leftForYes...)
	w.m.openConfirm(&confirmDialog{Title: "Quit?", Yes: "Quit", No: "Stay"})
	w.done <- exitErr(t, "3")
	w.m = step(t, w.m, wait())
	if !strings.HasPrefix(dialogText(w.m), "Quit?") {
		t.Fatalf("it replaced the open dialog: %q", dialogText(w.m))
	}
	w.answer('n')                                                // the screen is free: asked
	w.m = step(t, w.m, tea.WindowSizeMsg{Width: 60, Height: 24}) // narrower than its lines: a yes to what is cut is none
	if cmd := w.answer('y'); cmd != nil || len(w.runs) != 1 || !strings.Contains(w.m.ui.flash, "too small") {
		t.Fatalf("ran %v, said %q", w.runs, w.m.ui.flash)
	}
	w.poll()
	if dialogText(w.m) != "" || !strings.Contains(w.screen(), "2 agents left for your yes") {
		t.Fatalf("dialog %q:\n%s", dialogText(w.m), w.screen())
	}
	w.m = step(t, w.m, tea.WindowSizeMsg{Width: 160, Height: 48})
	w.poll()
	if !strings.HasPrefix(dialogText(w.m), "Move 2 agents too?") {
		t.Errorf("not asked once the screen is free: %q", dialogText(w.m))
	}
}

// A drain that a shell runs is drawn; its question is answered there.
func TestDrainDrawsAShellsDrain(t *testing.T) {
	w := newDrainWorld(t)
	f, err := pidlock.Take(filepath.Join(w.dir, holderdrain.LockFile))
	if err != nil {
		t.Fatal(err)
	}
	ls := []holderdrain.Line{
		{Role: "coder", State: holderdrain.StateWaiting, Text: "waiting: \x1b]0;PWNED\x07working"},
		{Role: "docs", State: holderdrain.StateMoved, Text: "moved"},
	}
	w.record(ls...)
	w.poll()
	s := w.screen()
	if !strings.Contains(s, "coder: waiting: ") || !strings.Contains(s, "docs: moved") || strings.ContainsAny(s, "\x1b\x07") {
		t.Fatalf("not drawn, or unfiltered:\n%q", s)
	}
	w.record(append(ls, holderdrain.Line{State: holderdrain.StateAsking})...)
	w.poll()
	if s := w.screen(); !strings.Contains(s, "the drain waits for your answer in the shell where it runs") || dialogText(w.m) != "" {
		t.Fatalf("dialog %q:\n%s", dialogText(w.m), s)
	}
	f.Close() // killed: it wrote no end
	w.poll()
	if s := w.screen(); strings.Contains(s, "coder: waiting") {
		t.Errorf("a dead drain is drawn as running:\n%s", s)
	}
	w.record(append(ls, holderdrain.Line{State: holderdrain.StateEnded, Text: "holder drain: 1 moved", At: drainNow.UnixMilli()})...)
	w.poll()
	if !strings.Contains(w.screen(), "Drain 1 moved") {
		t.Errorf("its last line is not drawn:\n%s", w.screen())
	}
	w.m = step(t, w.m, pollMsg{snap: takeSnapshot(w.st, drainNow.Add(drainShown)), at: drainNow.Add(drainShown)})
	if strings.Contains(w.screen(), "Drain 1 moved") {
		t.Errorf("it stays for ever")
	}
}

// The rows never cost a tier, and a long list is cut with its count.
func TestDrainRowsLayout(t *testing.T) {
	rows := []Line{{{Text: "head"}}, {{Text: "a"}}, {{Text: "b"}}, {{Text: "c"}}}
	if got := cutDrainRows(rows, 3); len(got) != 3 || !strings.Contains(got[2].text(), "+2 more") {
		t.Errorf("cut to %v", got)
	}
	for _, h := range []int{12, 16, 24, 48} {
		for _, wd := range []int{60, 100, 160} {
			lay := func(h int) shellLayout { return shellLayoutFor(wd, h, shellCounts{Agents: 3}, PanelNow, PanelNow) }
			full, l := lay(h), withDrain(9, h, lay)
			if l.Tier != full.Tier {
				t.Errorf("%dx%d: tier %v, was %v", wd, h, l.Tier, full.Tier)
			}
			if l.Tier != TierTooSmall && l.Footer.Y+l.Footer.H != h {
				t.Errorf("%dx%d: the footer ends at %d", wd, h, l.Footer.Y+l.Footer.H)
			}
			if l.Drain.H > 0 && l.Drain.Y < l.Header.Y+l.Header.H {
				t.Errorf("%dx%d: the rows cover the header", wd, h)
			}
		}
	}
}

// A click on the notice opens /drain when the holder's is the one shown.
func TestDrainNoticeClick(t *testing.T) {
	w := newDrainWorld(t)
	click := func() tea.Cmd {
		b := w.m.layout.Banner
		next, cmd := w.m.Update(tea.MouseClickMsg{X: b.X + 5, Y: b.Y, Button: tea.MouseLeft})
		w.m = next.(Model)
		return cmd
	}
	w.st.agents["master"] = &agentState{state: "idle", stateAt: drainNow, registered: true, host: hostFacts{termsRead: true, live: true}}
	snap := takeSnapshot(w.st, drainNow)
	snap.guardianNow = drainNow
	snap.guardianHealth = map[string]guardian.Record{"holder-draining": {ID: "holder-draining", Status: guardian.Warn,
		Detail: "build v1: 2 terminal(s)", ObservedAt: drainNow.UnixMilli()}}
	w.m = step(t, w.m, pollMsg{snap: snap, at: drainNow})
	if !w.m.drainAlertFirst() {
		t.Fatalf("not the first alert: %q", w.m.alertLine(160).text())
	}
	cmd := click()
	if cmd == nil {
		t.Fatal("the click opens nothing")
	}
	w.m = step(t, w.m, cmd())
	if !strings.HasPrefix(dialogText(w.m), "Move 2 agents") {
		t.Errorf("dialog %q", dialogText(w.m))
	}
	w.answer('n')
	w.m = step(t, w.m, pollMsg{snap: futureSnap(shellNow), at: shellNow}) // PAUSED is first
	click()
	if w.m.ui.drain.looking {
		t.Error("a click on another alert looks for a drain")
	}
}

func TestAgentbusBuild(t *testing.T) {
	for name, c := range map[string]struct{ out, want string }{
		"said":       {"agentbus protocol v1\nagentbus version v2\nagentbus build v2+abc\n", "v2+abc"},
		"older":      {"agentbus protocol v1\nagentbus version v2\n", ""},
		"empty name": {"agentbus build \n", ""},
	} {
		bin := filepath.Join(t.TempDir(), "agentbus")
		if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '"+strings.ReplaceAll(c.out, "\n", `\n`)+"'\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		got, err := agentbusBuild(t.Context(), bin)
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	if _, err := agentbusBuild(t.Context(), "/nowhere/agentbus"); err == nil {
		t.Error("no binary gives a build")
	}
}
