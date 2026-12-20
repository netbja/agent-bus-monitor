package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// busmon-worktree-overlay: F on a Board card, or on a task's, a request's or
// a plan task's page, opens the task's worktree over the view: path, branch,
// ahead and behind the delivery base, the changed files; Enter opens a file's
// diff, read-only; Esc goes back, then closes. Paths and diffs are untrusted
// terminal text.

const hostileFile = "evil\x1b[2J‮.go"

// wtShell is the Board with task-a accepted by coder2 on coder2/task-a, its
// worktree in a real repository holding an untracked file named hostileFile.
func wtShell(t *testing.T) (Model, string) {
	t.Helper()
	repo, wt, _ := wtRepo(t, "task-a", "coder2/task-a")
	if err := os.WriteFile(filepath.Join(wt, hostileFile), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, _ := boardShell(t, 160, 45, func(s *snapshot) {
		s.board["task-a"] = bus.BoardEntry{Owner: "coder2", State: "accepted", Branch: "coder2/task-a", Updated: shellNow.Add(-time.Hour).Unix()}
	})
	m.cfg.worktrees = func() (string, string, error) { return repo, "dev", nil }
	return m, wt
}

// runWt feeds cmd's worktree messages back into m.
func runWt(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				walk(c)
			}
		case wtInfoMsg, wtDiffMsg:
			next, more := m.Update(msg)
			m = next.(Model)
			walk(more)
		}
	}
	walk(cmd)
	return m
}

func inert(t *testing.T, plain string) {
	t.Helper()
	for _, r := range plain {
		if r != '\n' && removedControl(r) {
			t.Fatalf("the screen holds %U", r)
		}
	}
}

func TestWorktreeOverlayFromABoardCard(t *testing.T) {
	m, wt := wtShell(t)
	if !m.selectCardKey("task:task-a") {
		t.Fatalf("no task-a card: %q", m.lists.now.Selected())
	}
	m, cmd := pressCmd(t, m, 'F')
	if m.ui.wt == nil || m.rd.open() {
		t.Fatalf("F: overlay %v, a page pushed %v", m.ui.wt != nil, m.rd.open())
	}
	m = runWt(t, m, cmd)
	plain := m.grid().plain()
	inert(t, plain)
	for _, s := range []string{"Worktree", "task-a", wt, "coder2/task-a", "2 ahead", "1 behind", "origin/dev", "5 files",
		"edit.go", "keep.go", "new.go", "loose.txt", "evil[2J.go", "+2 -1", "untracked", "Enter  Diff", "Esc  Close"} {
		if !strings.Contains(plain, s) {
			t.Errorf("no %q in the overlay:\n%s", s, plain)
		}
	}
	// Enter: the selected file's diff (edit.go, the first), read-only.
	m, cmd = pressCmd(t, m, tea.Key{Code: tea.KeyEnter})
	m = runWt(t, m, cmd)
	plain = m.grid().plain()
	for _, s := range []string{"edit.go", "-var B = 1", "+var B = 2", "+var E = 3"} {
		if !strings.Contains(plain, s) {
			t.Errorf("no %q in the diff:\n%s", s, plain)
		}
	}
	// Esc: back to the files, then closed.
	m = press(t, m, tea.Key{Code: tea.KeyEscape})
	if m.ui.wt == nil || m.ui.wt.diff != nil {
		t.Fatalf("Esc on the diff: %+v", m.ui.wt)
	}
	m = press(t, m, tea.Key{Code: tea.KeyEscape})
	if m.ui.wt != nil {
		t.Fatal("Esc on the files did not close the overlay")
	}
}

// j selects the next file; Enter on the hostile untracked one shows no
// content, only why.
func TestWorktreeOverlayUntrackedShowsNoContent(t *testing.T) {
	m, _ := wtShell(t)
	m.selectCardKey("task:task-a")
	m, cmd := pressCmd(t, m, 'F')
	m = runWt(t, m, cmd)
	m = press(t, m, 'j') // edit.go, then the hostile file
	m, cmd = pressCmd(t, m, tea.Key{Code: tea.KeyEnter})
	m = runWt(t, m, cmd)
	plain := m.grid().plain()
	inert(t, plain)
	if !strings.Contains(plain, "untracked: not in git, no diff shown") {
		t.Fatalf("untracked:\n%s", plain)
	}
}

// F on a task's page opens the same overlay; f keeps the Board's filter.
func TestWorktreeOverlayFromATaskPageAndFStaysFilter(t *testing.T) {
	m, _ := wtShell(t)
	m = press(t, m, 'f')
	if m.ui.line != lineNowFilter || m.ui.wt != nil {
		t.Fatalf("f on the Board: line %v, overlay %v", m.ui.line, m.ui.wt != nil)
	}
	m = press(t, m, tea.Key{Code: tea.KeyEscape})
	for _, pg := range []page{{kind: ovTask, key: "task-a"}, {kind: ovRequest, key: "req:task-a"}, {kind: ovPlanTask, key: "task-a"}} {
		mm := m
		mm.push(pg)
		mm, cmd := pressCmd(t, mm, 'F')
		if mm.ui.wt == nil {
			t.Fatalf("F on page %v: no overlay", pg.kind)
		}
		mm = runWt(t, mm, cmd)
		if w := mm.ui.wt; w.info.Branch != "coder2/task-a" || w.info.Err != "" {
			t.Fatalf("page %v: %+v", pg.kind, w.info)
		}
	}
}

// No source, a source that fails, or a card with no task: the overlay says
// why, never an empty worktree.
func TestWorktreeOverlaySaysWhyNot(t *testing.T) {
	m, _ := wtShell(t)
	m.selectCardKey("task:task-a")
	m.cfg.worktrees = func() (string, string, error) { return "", "", errors.New("no template") }
	m, cmd := pressCmd(t, m, 'F')
	m = runWt(t, m, cmd)
	if plain := m.grid().plain(); !strings.Contains(plain, "no template") || strings.Contains(plain, "0 files") {
		t.Fatalf("failed source:\n%s", plain)
	}
	m = press(t, m, tea.Key{Code: tea.KeyEscape})
	m.cfg.worktrees = nil
	m, cmd = pressCmd(t, m, 'F')
	m = runWt(t, m, cmd)
	if plain := m.grid().plain(); !strings.Contains(plain, "no checkout") {
		t.Fatalf("no source:\n%s", plain)
	}
}

// Health (F5): one worktrees line, read once at the open: how many, their
// disk use, the orphans no open board entry holds (task-a's is held, gone's
// is not).
func TestHealthWorktreesLine(t *testing.T) {
	m, _ := wtShell(t)
	repo, _, err := m.cfg.worktrees()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command("git", "-C", repo, "worktree", "add", "-q", "-b", "coder/gone", filepath.Join(repo, ".worktrees", "gone"), "main")
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	m, cmd := pressCmd(t, m, tea.Key{Code: tea.KeyF5})
	m, _, _ = runAbout(t, m, cmd)
	plain := tokLinesText(m.rd.top().body)
	line := ""
	for _, l := range strings.Split(plain, "\n") {
		if strings.Contains(l, "worktrees") {
			line = l
		}
	}
	for _, s := range []string{"2 worktrees", " B", "1 orphan: gone"} {
		if !strings.Contains(line, s) {
			t.Errorf("worktrees line lacks %q: %q", s, line)
		}
	}
	m.cfg.worktrees = func() (string, string, error) { return "", "", errors.New("no template") }
	m = press(t, m, tea.Key{Code: tea.KeyEscape})
	m, cmd = pressCmd(t, m, tea.Key{Code: tea.KeyF5})
	m, _, _ = runAbout(t, m, cmd)
	if plain := tokLinesText(m.rd.top().body); !strings.Contains(plain, "worktrees unknown: no template") {
		t.Errorf("a failed source:\n%s", plain)
	}
}
