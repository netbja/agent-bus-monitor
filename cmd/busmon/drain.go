package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/holderdrain"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/pidlock"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// /drain (dev-review D.9): the person moves the agents that an update left on
// an older holder build. busmon moves nobody itself: it says who is there, and
// on the yes runs `agentbus holder drain` as a child in a session of its own,
// which outlives busmon and checks its caller again. What it draws of a drain,
// its own or a shell's, comes from the drain's record, a file every agent of
// the project can write: only well-formed names and ids are taken from it, its
// texts go through Preview, and no command is.

// drainSource is what /drain reads and runs on this machine; nil: none (a test
// that gives none).
type drainSource struct {
	// caller is why this busmon may not drain, "" when it is the person's.
	caller func(ctx context.Context, command string) string
	// build is the installed agentbus' build, where a drain moves the agents:
	// busmon's own is an older one until it is started again after an update.
	build func(ctx context.Context) (string, error)
	look  func(ctx context.Context) (termhost.Look, error)
	run   func(args []string, log string) (<-chan error, error)
	dir   string // the project's state directory: the drain's record, its lock and its log
}

func realDrainSource(project string, getenv func(string) string) *drainSource {
	paths, err := service.PathsFrom(getenv)
	if err != nil {
		return nil
	}
	h, err := holder.NewHost(project, holder.BuildID(), getenv)
	if err != nil {
		return nil
	}
	bin := agentbusBeside()
	return &drainSource{
		caller: func(ctx context.Context, command string) string {
			return agentcaller.RefuseDrain(ctx, getenv, agentcaller.Ancestor, command)
		},
		build: func(ctx context.Context) (string, error) { return agentbusBuild(ctx, bin) },
		look:  h.Look,
		run:   realSleepRunner(bin),
		dir:   paths.StateDir(project),
	}
}

// agentbusBuild is the build that bin's holders are known by.
func agentbusBuild(ctx context.Context, bin string) (string, error) {
	out, err := exec.CommandContext(ctx, bin, "version").Output()
	if err != nil {
		return "", fmt.Errorf("%s version: %w", bin, err)
	}
	for l := range strings.Lines(string(out)) {
		if b, ok := strings.CutPrefix(strings.TrimSpace(l), "agentbus build "); ok && b != "" {
			return b, nil
		}
	}
	return "", fmt.Errorf("%s does not say its build: it is older than this busmon", bin)
}

// drainView is the drain that runs on this machine, or the last one, as its
// record tells it (watchDrain).
type drainView struct {
	run     holderdrain.Progress
	running bool // a process holds its lock
}

const drainEvery = 500 * time.Millisecond

// watchDrain keeps st.drain, whoever started the drain.
func watchDrain(ctx context.Context, st *shared, dir string) {
	t := time.NewTicker(drainEvery)
	defer t.Stop()
	for {
		v := readDrain(dir)
		st.mu.Lock()
		st.drain = v
		st.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// readDrain reads the drain in dir: its record, and whether it still runs.
func readDrain(dir string) drainView {
	v := drainView{run: holderdrain.ReadProgress(filepath.Join(dir, holderdrain.RecordFile))}
	pid, err := drainHolder(dir)
	v.running = err == nil && pid > 0
	return v
}

// drainHolder is the process of the drain that runs in dir, 0 for none.
func drainHolder(dir string) (int, error) {
	return pidlock.Holder(filepath.Join(dir, holderdrain.LockFile))
}

// drainFree is nil when no drain runs in dir, asked again at the moment a drain
// starts: what the screen draws is up to drainEvery old.
func drainFree(dir string) error {
	switch pid, err := drainHolder(dir); {
	case err != nil:
		return fmt.Errorf("whether a drain already runs cannot be told: %w", err)
	case pid > 0:
		return fmt.Errorf("a holder drain is already running (pid %d)", pid)
	}
	return nil
}

// drainUI is /drain's place on the screen.
type drainUI struct {
	looking bool // the look at the holders is under way
	own     bool // a drain this busmon started runs
	// ask are the agents its last drain left for the person's yes, until they
	// answer: the dialog waits for a free screen.
	ask []holderdrain.Line
}

// drainLookMsg is what /drain saw before its question.
type drainLookMsg struct {
	refused string // it is not the person's busmon
	build   string
	look    termhost.Look
	err     error
}

// drainStartedMsg: the child started (done is its exit), or did not (err).
type drainStartedMsg struct {
	done   <-chan error
	err    error
	before drainStamp
}

// drainDoneMsg: the drain this busmon started has ended.
type drainDoneMsg struct {
	code int
	run  holderdrain.Progress
	own  bool // the record was written since it started
}

// drainStamp tells one state of the record's file from another.
type drainStamp struct {
	mod  time.Time
	size int64
	ino  uint64
}

func stampOf(path string) drainStamp {
	fi, err := os.Stat(path)
	if err != nil {
		return drainStamp{}
	}
	s := drainStamp{mod: fi.ModTime(), size: fi.Size()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		s.ino = uint64(st.Ino)
	}
	return s
}

// drainCommand is the drain as the person types it.
func (m Model) drainCommand() string {
	if m.cfg.brokerHost != "" {
		return "agentbus --host " + m.cfg.brokerHost + " holder drain " + m.cfg.project
	}
	return "agentbus holder drain " + m.cfg.project
}

// drainArgs is that command's argv, with the flags of a yes. It names the
// project as the global flag too: busmon's own AGENT_BUS_PROJECT, which the
// child inherits, may be another one.
func (m Model) drainArgs(yes ...string) []string {
	args := []string{"--project", m.cfg.project, "holder", "drain", m.cfg.project}
	if m.cfg.brokerHost != "" {
		args = append([]string{"--host", m.cfg.brokerHost}, args...)
	}
	return append(args, yes...)
}

const drainLookWait = 15 * time.Second

func (m *Model) drainSays(text string, bad bool) tea.Cmd {
	m.ui.flash, m.ui.flashErr = text, bad
	return nil
}

// openDrain is /drain, and a click on the notice that a holder is draining: a
// look at the holders off the update path, then its question.
func (m *Model) openDrain() tea.Cmd {
	src := m.cfg.drain
	switch {
	case m.refuseReadOnly():
		return nil
	case src == nil:
		return m.drainSays("no holder to look at from here: run "+m.drainCommand()+" where the agents run", true)
	case m.ui.drain.own:
		return m.drainSays("a holder drain is already running", true)
	case m.ui.drain.looking:
		return nil
	}
	m.ui.drain.looking = true
	m.drainSays("looking at the holders"+GlyphEllipsis, false)
	command := m.drainCommand()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), drainLookWait)
		defer cancel()
		msg := drainLookMsg{refused: src.caller(ctx, command)}
		if msg.refused != "" {
			return msg
		}
		if msg.err = drainFree(src.dir); msg.err != nil {
			return msg
		}
		if msg.look, msg.err = src.look(ctx); msg.err != nil || msg.look.Answered == 0 {
			return msg
		}
		msg.build, msg.err = src.build(ctx)
		return msg
	}
}

// gotDrainLook asks who may move, or says why there is nothing to ask.
func (m *Model) gotDrainLook(msg drainLookMsg) tea.Cmd {
	m.ui.drain.looking = false
	p := m.cfg.project
	switch {
	case msg.refused != "":
		return m.drainSays("holder drain refused: "+Preview(msg.refused), true)
	case msg.err != nil:
		return m.drainSays("holder drain: nothing is done: "+Preview(msg.err.Error()), true)
	case msg.look.Unknown() != nil: // it may hold agents that nobody sees
		return m.drainSays("holder drain: nothing is done: "+Preview(msg.look.Unknown().Error()), true)
	case msg.look.Answered == 0:
		return m.drainSays("run "+m.drainCommand()+" where the agents run: no holder of "+p+" answers on this machine", true)
	}
	var olds []termhost.Term
	for _, t := range msg.look.Terms {
		if t.Alive && t.Project == p && t.Build != msg.build {
			olds = append(olds, t)
		}
	}
	if len(olds) == 0 {
		return m.drainSays("no agent of "+p+" is on an older build: nothing to drain", false)
	}
	slices.SortStableFunc(olds, func(a, b termhost.Term) int { return strings.Compare(a.Name, b.Name) })
	d := &confirmDialog{Title: "Move " + textfmt.Count(len(olds), "agent") + " to build " + Preview(msg.build) + "?", Yes: "Drain", No: "Cancel", OnNo: drainNo}
	for _, t := range olds {
		d.Body = append(d.Body, Preview(t.Name)+": on build "+Preview(t.Build))
	}
	d.Body = append(d.Body, "An agent at work moves once it is idle.", m.drainCommand())
	d.OnYes = func(m *Model) tea.Cmd {
		if !m.dialogFits(d) {
			return m.drainSays("nothing done: "+drainTooSmall, true)
		}
		return m.startDrain()
	}
	switch {
	case !m.screenFree(): // it takes no key meant for something else
		return m.drainSays("holder drain: "+textfmt.Count(len(olds), "agent")+" on an older build: /drain again to move them", false)
	case !m.dialogFits(d):
		return m.drainSays(drainTooSmall+", or run "+m.drainCommand(), true)
	}
	m.ui.flash = ""
	m.openConfirm(d)
	return nil
}

const drainTooSmall = "the terminal is too small to show every agent of the drain: enlarge it"

func drainNo(m *Model) tea.Cmd {
	m.ui.drain.ask = nil
	return m.drainSays("nothing done", false)
}

// dialogFits: d is drawn whole, each of its lines and its buttons: a yes covers
// what the person could read.
func (m *Model) dialogFits(d *confirmDialog) bool {
	box, _, _, shown := d.layout(m.width, m.height)
	if !shown || box.H < 8+len(d.Body) {
		return false
	}
	return !slices.ContainsFunc(append([]string{d.Title}, d.Body...), func(l string) bool { return Width(l)+6 > box.W })
}

// startDrain runs the drain, with the flags of the person's yes.
func (m *Model) startDrain(yes ...string) tea.Cmd {
	src := m.cfg.drain
	m.ui.drain.own, m.ui.drain.ask = true, nil
	args := m.drainArgs(yes...)
	return func() tea.Msg {
		msg := drainStartedMsg{before: stampOf(filepath.Join(src.dir, holderdrain.RecordFile))}
		if msg.err = drainFree(src.dir); msg.err == nil {
			msg.done, msg.err = src.run(args, src.log())
		}
		return msg
	}
}

// log is where a drain that busmon starts writes what a shell would show.
func (s *drainSource) log() string { return filepath.Join(s.dir, "drain.log") }

func (m *Model) gotDrainStarted(msg drainStartedMsg) tea.Cmd {
	if msg.err != nil {
		m.ui.drain.own = false
		return m.drainSays("holder drain not started: "+Preview(msg.err.Error()), true)
	}
	path := filepath.Join(m.cfg.drain.dir, holderdrain.RecordFile)
	return func() tea.Msg {
		err := <-msg.done
		out := drainDoneMsg{run: holderdrain.ReadProgress(path), own: stampOf(path) != msg.before}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			out.code = exit.ExitCode()
		} else if err != nil {
			out.code = -1
		}
		return out
	}
}

// gotDrainDone keeps the last question of a drain that left agents for it; any
// other end is on the drain's rows, a failure names the log too.
func (m *Model) gotDrainDone(msg drainDoneMsg) {
	m.ui.drain.own = false
	switch {
	case msg.code == holderdrain.Skipped:
		if msg.own {
			m.ui.drain.ask = msg.run.NeedYes()
		}
	case msg.code != 0:
		m.notice.push(notice{text: "holder drain failed: read " + m.cfg.drain.log(), level: noticeAttention})
	}
}

// proposeDrainYes opens the last question once nothing else holds the screen,
// and it can be read whole: a line for each agent, its terminal, and what the
// yes covers. The yes passes these lines and no other.
func (m *Model) proposeDrainYes() {
	ask := m.ui.drain.ask
	if len(ask) == 0 || m.readOnly() || !m.screenFree() {
		return
	}
	if d := m.drainYesDialog(ask); m.dialogFits(d) {
		m.ui.drain.ask = nil
		m.openConfirm(d)
	}
}

func (m *Model) drainYesDialog(ask []holderdrain.Line) *confirmDialog {
	d := &confirmDialog{Title: "Move " + textfmt.Count(len(ask), "agent") + " too?", Yes: "Move", No: "Leave", OnNo: drainNo}
	for _, l := range ask {
		d.Body = append(d.Body, l.Role+" ("+l.Term+"): "+l.Obstacles())
	}
	d.OnYes = func(m *Model) tea.Cmd {
		if !m.dialogFits(d) {
			m.ui.drain.ask = ask // asked again once it can be read
			return m.drainSays("nothing done: "+drainTooSmall, true)
		}
		return m.startDrain(holderdrain.YesArgs(ask)...)
	}
	return d
}

// drainShown is how long a drain's last line stays after its end.
const drainShown = time.Minute

// drainRows are the drain's rows under the alert line: what it does, then a
// line for each agent while it runs; its last line for a while after.
func (m Model) drainRows() []Line {
	v := m.snap.drain
	head := func(text string, role Role) []Line {
		return []Line{{{Text: " Drain ", Role: role, Bold: true}, {Text: text, Role: RoleText}}}
	}
	if !v.running {
		since := m.now.Sub(time.UnixMilli(v.run.At))
		switch {
		case m.ui.drain.own:
			return head("starting"+GlyphEllipsis, RoleAccent)
		case len(m.ui.drain.ask) > 0:
			return head(textfmt.Count(len(m.ui.drain.ask), "agent")+" left for your yes: asked once the screen is free and large enough", RoleAttention)
		case v.run.Ended && since >= 0 && since < drainShown:
			return head(Preview(strings.TrimPrefix(v.run.Summary, "holder drain: ")), RoleMuted)
		}
		return nil
	}
	var out []Line
	switch {
	case v.run.Asking:
		out = head("the drain waits for your answer in the shell where it runs", RoleAttention)
	case len(v.run.Agents) == 0:
		out = head("making sure of the holder and the dispatcher first", RoleAccent)
	default:
		out = head("moving the agents to the current build", RoleAccent)
	}
	for _, l := range v.run.Agents {
		role := RoleMuted
		switch l.State {
		case holderdrain.StateMoved:
			role = RoleOK
		case holderdrain.StateFailed:
			role = RoleError
		case holderdrain.StateMoving:
			role = RoleAccent
		}
		out = append(out, Line{{Text: "   " + l.Role + ": ", Role: RoleText}, {Text: Preview(l.Text), Role: role}})
	}
	return out
}

// cutDrainRows is rows in n lines, how many it leaves out on the last one.
func cutDrainRows(rows []Line, n int) []Line {
	if len(rows) <= n || n <= 0 {
		return rows[:min(max(n, 0), len(rows))]
	}
	if n == 1 {
		return rows[:1]
	}
	return append(slices.Clone(rows[:n-1]), Line{{Text: fmt.Sprintf("   +%d more", len(rows)-n+1), Role: RoleDim}})
}

// withDrain is the layout lay gives at h rows less those the drain takes under
// the header: a quarter of the screen at most, and never so many that the
// panels lose their tier.
func withDrain(rows, h int, lay func(h int) shellLayout) shellLayout {
	full := lay(h)
	for n := min(rows, h/4); n > 0; n-- {
		l := lay(h - n)
		if l.Tier != full.Tier {
			continue
		}
		top := l.belowHeader()
		for _, r := range []*Rect{&l.Tabs, &l.Agents, &l.Lower, &l.Input, &l.Footer, &l.Side} {
			if r.H > 0 && r.Y >= top {
				r.Y += n
			}
		}
		l.Drain = Rect{0, top, l.Header.W, n}
		return l
	}
	return full
}
