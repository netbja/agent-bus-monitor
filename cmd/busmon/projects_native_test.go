package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/service"
)

// nativeFake is a native broker's projects, by their for you; dispatch runs on
// each but "asleep".
type nativeFake struct {
	you     map[string]int
	changed []string // the next watch's answer
	since   []int64  // what each watch asked
	err     error
}

func (f *nativeFake) source() *nativeSource {
	return &nativeSource{
		watch: func(_ context.Context, since int64, _ time.Duration) (wire.Changes, error) {
			f.since = append(f.since, since)
			c := wire.Changes{Until: int64(len(f.since)) * 10, Projects: f.changed}
			if since == 0 {
				c.Projects = nil
				for p := range f.you {
					c.Projects = append(c.Projects, p)
				}
			}
			return c, f.err
		},
		facts: func(_ context.Context, p string) (adminFacts, error) {
			if _, ok := f.you[p]; !ok {
				return adminFacts{}, broker.ErrNoProject
			}
			if p == "hurt" {
				return adminFacts{}, errors.New("row 3 missing")
			}
			return adminFacts{sum: bus.ProjectSummary{Project: p, Agents: 2}, keys: 5, dispatch: p != "asleep"}, nil
		},
		counts: func(_ context.Context, p string) (workCounts, error) { return workCounts{you: f.you[p], team: 1}, nil },
	}
}

// nativeShell is a shell with f, its Projects page open and read.
func nativeShell(t *testing.T, f *nativeFake) *Model {
	t.Helper()
	src := adminFixture(shellNow)
	m := shellWith(t, 140, 40, shellConfig{admin: &src, native: f.source()}, false)
	m.openProjects()
	m.gotProjects(m.projectsCmd(m.rd.top().serial)().(projectsMsg))
	return &m
}

func (f *nativeFake) next(t *testing.T, m *Model) {
	t.Helper()
	if m.gotNative(m.nativeCmd()().(nativeMsg)) == nil {
		t.Fatal("no next wait armed")
	}
}

// What changes on the native broker shows on the open page and in the header, with
// the selection where it was; the rows of Redis stay.
func TestNativeProjectsLive(t *testing.T) {
	f := &nativeFake{you: map[string]int{"nat": 3, "asleep": 9, "old": 1}} // old is on Redis too: the file decides
	m := nativeShell(t, f)
	pg := m.projectsPageOpen()
	for i, r := range pg.proj.rows {
		if r.name == "trading" {
			pg.sel = i
		}
	}
	cell := func(name string) string {
		r := rowNamed(t, *m.projectsPageOpen().proj, name)
		return adminForYou(r, shellNow.Add(24*time.Hour)) // live: never too old
	}
	f.next(t, m)
	if cell("nat") != "3" || cell("old") != "1" || cell("asleep") != "9" {
		t.Errorf("%s %s %s", cell("nat"), cell("old"), cell("asleep"))
	}
	if r := rowNamed(t, *m.projectsPageOpen().proj, "old"); !r.native || r.keys != 5 {
		t.Errorf("old: %+v", r)
	}
	if r := rowNamed(t, *m.projectsPageOpen().proj, "trading"); r.native || r.counts == nil || r.counts.you != 1 {
		t.Errorf("trading: %+v", r)
	}
	if got := othersSummary(m.others, "agent-bus-monitor", time.Now()); got != "other: 4 for you" { // asleep is not counted
		t.Errorf("header %q", got)
	}
	if got := pg.proj.rowName(pg.sel); got != "trading" {
		t.Errorf("the selection went to %q", got)
	}

	f.you["nat"], f.changed = 7, []string{"nat", "asleep"}
	delete(f.you, "asleep")
	f.you["old"] = 100 // not named: not read
	f.next(t, m)
	if cell("nat") != "7" || cell("old") != "1" || f.since[1] != 10 {
		t.Errorf("%s %s, since %v", cell("nat"), cell("old"), f.since)
	}
	for _, r := range m.projectsPageOpen().proj.rows {
		if r.name == "asleep" {
			t.Error("a deleted project is shown")
		}
	}

	m.native.allAt = time.Now().Add(-nativeAll) // what time alone changes
	f.next(t, m)
	if cell("old") != "100" || f.since[2] != 0 {
		t.Errorf("%s, since %v", cell("old"), f.since)
	}

	f.err = errors.New("it does not run")
	f.next(t, m)
	if text := tokLinesText(mustBody(*m.projectsPageOpen().proj)); !strings.Contains(text, "native broker: it does not run") || strings.Contains(text, "nat ") {
		t.Errorf("without the broker:\n%s", text)
	}
	if _, ok := m.others["nat"]; ok || m.native.since != 0 {
		t.Errorf("old numbers are kept: %+v", m.others)
	}
	f.err = nil
	f.next(t, m)
	if cell("nat") != "7" || strings.Contains(tokLinesText(mustBody(*m.projectsPageOpen().proj)), "native broker:") {
		t.Error("the broker came back")
	}
}

func mustBody(v adminView) []Line {
	body, _ := projectsBody(v, 0, TierWide, 130, shellNow, "")
	return body
}

// A damaged project reads ?, alone. None on the native broker is no failure.
func TestNativeProjectsUnread(t *testing.T) {
	f := &nativeFake{you: map[string]int{"nat": 3, "hurt": 0}}
	m := nativeShell(t, f)
	f.next(t, m)
	r := rowNamed(t, *m.projectsPageOpen().proj, "hurt")
	if r.state != "?" || adminForYou(r, shellNow) != "?" || adminKeys(r) != "?" {
		t.Errorf("%+v", r)
	}
	if text := tokLinesText(adminDetail(r, *m.projectsPageOpen().proj, shellNow, "")); !strings.Contains(text, "row 3 missing") {
		t.Error(text)
	}
	if r := rowNamed(t, *m.projectsPageOpen().proj, "nat"); r.state != "live" {
		t.Errorf("%+v", r)
	}
	f.err = errNoNative
	f.next(t, m)
	if v := m.projectsPageOpen().proj; v.nativeErr != "" {
		t.Errorf("%q", v.nativeErr)
	}
}

// The page's keys act on a native project as on any other.
func TestNativeProjectsKeys(t *testing.T) {
	f := &nativeFake{you: map[string]int{"nat": 3}}
	m := nativeShell(t, f)
	var asked []string
	m.cfg.projectHasKeys = func(_ context.Context, p string) (bool, error) { asked = append(asked, "open "+p); return true, nil }
	m.cfg.admin.quiet = func(_ context.Context, p string) (string, error) {
		asked = append(asked, "delete "+p)
		return "", nil
	}
	f.next(t, m)
	r := rowNamed(t, *m.projectsPageOpen().proj, "nat")
	for what, do := range map[string]func() tea.Cmd{
		"open":    func() tea.Cmd { return m.switchProject("nat") },
		"suspend": func() tea.Cmd { return m.projectAction(ActSleep, r) },
		"delete":  func() tea.Cmd { return m.projectDelete(r) },
	} {
		m.ui.flash, asked = "", nil
		cmd := do()
		if cmd == nil {
			t.Fatalf("%s: %q", what, m.ui.flash)
		}
		msg := cmd()
		if ask, ok := msg.(sleepAskMsg); what == "suspend" {
			if !ok {
				t.Errorf("%s: %+v", what, msg)
			} else if ask.project != "nat" {
				t.Errorf("%+v", ask)
			}
		} else if !slices.Equal(asked, []string{what + " nat"}) {
			t.Errorf("%s: %v", what, asked)
		}
	}
}

// A native project deleted from the page, with the real sources: nothing is left of
// it, not what Redis had of it before it moved.
func TestDeleteANativeProjectFromThePage(t *testing.T) {
	_, r := bustest.Open(t)
	ctx := context.Background()
	p := "nat" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if err := r.HSet(ctx, p+":board", "t1", "{}").Err(); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(ctx, p+":project-id", strings.Repeat("a", 32), 0).Err(); err != nil { // a move keeps it
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Del(ctx, p+":board", p+":project-id") })
	paths := bustest.NativeHome(t, p, broker.Set("dispatch", broker.T("tok"), 0), broker.Put("board", broker.T("t1"), broker.T("{}")),
		broker.Set("project-id", broker.T(strings.Repeat("a", 32)), 0))
	c, err := bus.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	src := realAdminSource(c, os.Getenv)
	if why, err := src.quiet(ctx, p); err != nil || !strings.Contains(why, "lease") {
		t.Fatalf("%q %v", why, err)
	}
	b, err := bus.Open(c, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.ReleaseDispatch(ctx, "tok"); err != nil {
		t.Fatal(err)
	}
	if why, err := src.quiet(ctx, p); err != nil || strings.Contains(why, "lease") {
		t.Fatalf("%q %v", why, err)
	}
	// An agent alive that only what Redis has names: it was not stopped.
	if start, err := dispatch.ProcStart(os.Getpid()); err == nil {
		agent := fmt.Sprintf(`{"pid":%d,"pid_start":%d}`, os.Getpid(), start)
		if err := r.HSet(ctx, p+":agents", "coder", agent).Err(); err != nil {
			t.Fatal(err)
		}
		if why, err := src.quiet(ctx, p); err != nil || !strings.Contains(why, "1 agent is live here") {
			t.Errorf("%q %v", why, err)
		}
		r.Del(ctx, p+":agents")
	}
	got, err := deleteProjectNow(ctx, c, p, func(string) ([]string, error) { return nil, nil })
	if err != nil || got.keys != 2 || len(got.left) != 0 {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := os.Stat(paths.BrokerFile(p)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("its file: %v", err)
	}
	if names, err := bus.ProjectNames(ctx, c); err != nil || slices.Contains(names, p) {
		t.Errorf("%v %v", names, err)
	}
}

// Init waits for the native broker, and each tick again.
func TestNativeArmed(t *testing.T) {
	f := &nativeFake{you: map[string]int{}}
	m := nativeShell(t, f)
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		var msg tea.Msg
		func() {
			defer func() { _ = recover() }() // the poll, which this fixture cannot run
			msg = c()
		}()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, x := range b {
				walk(x)
			}
		}
	}
	walk(m.Init())
	if len(f.since) != 1 {
		t.Errorf("Init asked %v", f.since)
	}
	if m.update(nativeTickMsg{}) == nil {
		t.Error("the tick waits for nothing")
	}
	if m.update(nativeMsg{}) == nil {
		t.Error("the answer arms nothing")
	}
}

// The real source, on a broker of its own.
func TestRealNativeSource(t *testing.T) {
	home, err := os.MkdirTemp("", "ab") // short, for the socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	paths, err := service.PathsFrom(func(k string) string { return map[string]string{"HOME": home}[k] })
	if err != nil {
		t.Fatal(err)
	}
	src, ctx := realNativeSource(paths, "charlie"), context.Background()
	if _, err := src.watch(ctx, 0, 0); !errors.Is(err, errNoNative) {
		t.Errorf("nothing there: %v", err)
	}
	if err := os.MkdirAll(paths.BrokerDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.BrokerFile("nat"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := src.watch(ctx, 0, 0); err == nil || !strings.Contains(err.Error(), "agentbus broker start") {
		t.Errorf("stopped: %v", err)
	}
	os.Remove(paths.BrokerFile("nat"))
	s, err := server.Listen(server.Config{Dir: paths.BrokerDir(), Build: "test", ValidProject: bus.ValidName,
		ProcStart: func(int) (uint64, error) { return 1, nil }, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	serve, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- s.Serve(serve) }()
	t.Cleanup(func() { stop(); <-done })
	admin := client.OpenAdmin(wire.Socket(paths.BrokerDir()), "test")
	t.Cleanup(func() { admin.Close() })
	if err := admin.Create(ctx, "nat", broker.Set("dispatch", broker.T("tok"), 0), broker.Set("pause", broker.T(`{"by":"charlie"}`), 0),
		broker.Put("agents", broker.T("coder"), broker.T(fmt.Sprintf(`{"state":"working","ts":%d}`, time.Now().UnixMilli()))),
		broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepAll}, broker.F("a", "1"))); err != nil {
		t.Fatal(err)
	}
	c, err := src.watch(ctx, 0, 0)
	if err != nil || len(c.Projects) != 1 || c.Projects[0] != "nat" {
		t.Fatalf("%+v %v", c, err)
	}
	got, err := src.facts(ctx, "nat")
	if err != nil || got.sum.Agents != 1 || got.keys != 4 || !got.dispatch || got.conductor || got.pause == nil || got.pause.By != "charlie" ||
		got.live != 1 || time.Since(time.UnixMilli(got.sum.LastTS)) > time.Minute {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := src.facts(ctx, "none"); !errors.Is(err, broker.ErrNoProject) {
		t.Error(err)
	}
	k := client.Open(wire.Socket(paths.BrokerDir()), "nat", "test")
	t.Cleanup(func() { k.Close() })
	if _, err := k.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Drop("pause")}}); err != nil { // paused, nobody is at work
		t.Fatal(err)
	}
	if n, err := src.counts(ctx, "nat"); err != nil || n != (workCounts{team: 1}) {
		t.Errorf("%+v %v", n, err)
	}
}
