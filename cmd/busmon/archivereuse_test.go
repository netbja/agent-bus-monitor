package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/cmdtest"
)

// SEC-01: a project deleted, then created again under the same name, shows
// nothing of the deleted one. The project is archived by the real dispatcher
// and deleted by the path busmon --delete and the Projects page share.

// deleteReused deletes the project as busmon does.
func deleteReused(t *testing.T, p *cmdtest.ReusedProject) {
	t.Helper()
	r, err := deleteProjectNow(context.Background(), bus.OnRedis(p.R), p.Name, func(string) ([]string, error) { return nil, nil })
	if err != nil || r.keys == 0 || len(r.left) != 0 {
		t.Fatalf("delete: %d keys, left %v, %v", r.keys, r.left, err)
	}
}

// reusedShell is busmon opened on the project now, wired as main does: the
// broker, the poller's snapshot, this host's archive and busmon's cache.
func reusedShell(t *testing.T, p *cmdtest.ReusedProject) Model {
	t.Helper()
	pinLocal(t)
	cache, err := loadBusmonCache(busmonCachePath(p.Name), p.Name)
	if err != nil {
		t.Fatal(err)
	}
	st := newShared(p.Person, busmonSettings{})
	for tick := 1; tick <= 2; tick++ {
		pollOnce(context.Background(), p.B, st, tick*requestPoll+1)
	}
	m := newShell(shellConfig{project: p.Name, self: p.Person, w: p.B, reader: p.B, ctx: context.Background(), st: st,
		getenv: os.Getenv, cache: cache, cachePath: busmonCachePath(p.Name), histDir: historyDirOf(p.Name)})
	m = step(t, m, tea.WindowSizeMsg{Width: 160, Height: 45})
	return step(t, m, pollMsg{snap: takeSnapshot(st, time.Now()), at: time.Now()})
}

// masterChat presses w and gives the chat's screen.
func masterChat(t *testing.T, p *cmdtest.ReusedProject) string {
	t.Helper()
	m, cmd := pressCmd(t, reusedShell(t, p), 'w')
	m = chatRun(t, m, cmd)
	c := m.ui.compose
	if c == nil || c.kind != composeMessage || c.recipient() != "master" {
		t.Fatalf("w opened no chat with master: %+v", c)
	}
	return screen(m)
}

// historyPage presses H and gives the History page's text.
func historyPage(t *testing.T, p *cmdtest.ReusedProject) string {
	t.Helper()
	m, cmd := pressCmd(t, reusedShell(t, p), 'H')
	if !m.rd.open() || m.rd.top().kind != ovHistory || cmd == nil {
		t.Fatal("H opened no History page with a load")
	}
	next, _ := m.Update(cmd())
	return strings.Join(histTexts(next.(Model).rd.top().body), "\n")
}

func showsEach(t *testing.T, where, text string, words ...string) {
	t.Helper()
	for _, w := range words {
		if !strings.Contains(text, w) {
			t.Fatalf("%s does not show %q:\n%s", where, w, text)
		}
	}
}

func showsNoOldWord(t *testing.T, where, text string) {
	t.Helper()
	for _, w := range cmdtest.OldWords {
		if strings.Contains(text, w) {
			t.Errorf("%s shows the deleted project's %q", where, w)
		}
	}
	if t.Failed() {
		t.Logf("%s:\n%s", where, text)
	}
}

// reusedReaders are busmon's ways into the archive: w, then H.
var reusedReaders = map[string]func(*testing.T, *cmdtest.ReusedProject) string{"chat": masterChat, "History page": historyPage}

// SEC-T01, T14, T15 and T16 (reports): w and H, before the new project's
// dispatcher ran and after it.
func TestARecreatedProjectShowsNoOldConversation(t *testing.T) {
	p := cmdtest.NewReusedProject(t)
	p.Dispatch(t)
	deleteReused(t, p)
	p.CreateAgain(t)
	stage := func(when string) {
		for name, read := range reusedReaders {
			t.Run(name+" "+when, func(t *testing.T) {
				got := read(t, p)
				showsEach(t, name, got, cmdtest.NewDirective)
				showsNoOldWord(t, name, got)
			})
		}
	}
	stage("before the new dispatcher")
	p.Dispatch(t)
	stage("after the new dispatcher")
}

// SEC-T02, a guard that passes today: a project that was only stopped and
// started again keeps its conversation once the streams rolled. They roll
// before the restart too, so the second dispatcher finds the old words in the
// archive alone; the words written since are its work, and prove it ran.
func TestARestartedProjectKeepsItsConversation(t *testing.T) {
	p := cmdtest.NewReusedProject(t)
	p.Dispatch(t)
	p.Roll(t)
	const since = "restarted: the first words since"
	if _, err := p.B.TypedCmd(context.Background(), p.Person, "master", since); err != nil {
		t.Fatal(err)
	}
	p.Dispatch(t)
	p.Roll(t)
	for name, read := range reusedReaders {
		t.Run(name, func(t *testing.T) { showsEach(t, name, read(t, p), append([]string{since}, cmdtest.OldWords...)...) })
	}
}

// SEC-01: busmon left open while its project is deleted and made again: a
// request on the board whose body the deleted project's archive alone holds
// reads missing, not archived. The board's record is put back as a restore
// does.
func TestAnOpenBusmonForgetsTheDeletedProjectsArchive(t *testing.T) {
	p := cmdtest.NewReusedProject(t)
	ctx := context.Background()
	if _, err := p.B.Request(ctx, "old", "master", "coder", "", cmdtest.OldDirective, 0); err != nil {
		t.Fatal(err)
	}
	p.Dispatch(t)
	p.Roll(t)
	readArchive(p.B, p.Name)
	availability := func() string {
		t.Helper()
		board, err := p.B.Board(ctx)
		if err != nil || board["old"].Request == nil {
			t.Fatalf("board %+v %v", board, err)
		}
		return board["old"].Request.Availability
	}
	if got := availability(); got != "archived" {
		t.Fatalf("while the project lives: %q", got)
	}
	record := p.R.HGet(ctx, bus.BoardKey(p.Name), "old").Val()
	deleteReused(t, p)
	p.CreateAgain(t)
	if err := p.R.HSet(ctx, bus.BoardKey(p.Name), "old", record).Err(); err != nil {
		t.Fatal(err)
	}
	if got := availability(); got != "" {
		t.Errorf("before the new dispatcher: %q, want unknown", got)
	}
	p.Dispatch(t)
	if got := availability(); got != "missing" {
		t.Errorf("after the new dispatcher: %q, want missing", got)
	}
}
