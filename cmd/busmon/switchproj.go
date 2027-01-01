package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/projlist"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// The project switch (spec 2026-11-14-busmon-project-switch-design.md): o on
// the Projects page and /project <name> open another project of this broker
// in this busmon. busmon ends and re-executes itself on it (§2.2): the
// project is woven through the process, and a fresh one cannot show, or
// write, the wrong project's data.

// switchCheckedMsg is the target's keys, read in a command.
type switchCheckedMsg struct {
	target string
	ok     bool
	err    error
}

// projectNamesMsg is the broker's projects, read once for /project's
// completions.
type projectNamesMsg struct{ names []string }

// switchProject refuses, with the flash and nothing changed, the current
// project and an open draft (drafts are in memory only, never dropped
// silently); then it reads the target's keys and, when it has some, ends
// busmon with the target set (switchTo): main saves the cache and execs.
func (m *Model) switchProject(target string) tea.Cmd {
	m.chatDropAway() // a suspended chat's draft is saved first: the draft check below sees it (chat-v3-plan §2.1)
	switch {
	case !bus.ValidName(target):
		m.ui.flash, m.ui.flashErr = fmt.Sprintf("%q is not a project name", target), true
		return nil
	case target == m.cfg.project:
		m.ui.flash, m.ui.flashErr = "already on "+target, true
		return nil
	case m.switchDraft():
		m.ui.flash, m.ui.flashErr = "a draft is open: send it or clear it first", true
		return nil
	case m.cfg.projectHasKeys == nil:
		m.ui.flash, m.ui.flashErr = "no broker to check "+target+" on", true
		return nil
	}
	has, ctx := m.cfg.projectHasKeys, m.cfg.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		ok, err := has(c, target)
		return switchCheckedMsg{target: target, ok: ok, err: err}
	}
}

// switchDraft: a draft stands (a typed line, the compose window's text or
// held drafts, an answer being typed).
func (m *Model) switchDraft() bool {
	if strings.TrimSpace(m.ui.edit) != "" && !m.paletteOn() || strings.TrimSpace(m.ui.msgDraft) != "" || m.composeHasDraft() {
		return true
	}
	for _, d := range m.ui.askDrafts {
		if strings.TrimSpace(d) != "" {
			return true
		}
	}
	return false
}

// gotSwitchChecked ends busmon on a target with keys.
func (m *Model) gotSwitchChecked(msg switchCheckedMsg) tea.Cmd {
	switch {
	case msg.err != nil:
		m.ui.flash, m.ui.flashErr = "cannot read "+msg.target+" on this broker: "+msg.err.Error(), true
		return nil
	case !msg.ok:
		m.ui.flash, m.ui.flashErr = msg.target+" is not on this broker: agentbus up "+msg.target+" first", true
		return nil
	}
	m.switchTo = msg.target
	return tea.Quit
}

// backTarget is the project B goes back to: from, when it names a project
// other than the current one, else "" (a hand-typed --from is checked like
// any target, and again by the switch itself).
func backTarget(from, project string) string {
	if !bus.ValidName(from) || from == project {
		return ""
	}
	return from
}

// goBack is B: the switch to the project a switch left.
func (m *Model) goBack() tea.Cmd {
	if m.cfg.from == "" {
		m.ui.flash, m.ui.flashErr = "no project to go back to: B returns to the project a switch (M, o) left", true
		return nil
	}
	return m.switchProject(m.cfg.from)
}

// stoppedStates are the dispatch facts of a project whose services do not
// run (serviceFact's words); "" is unknown, never stopped.
var stoppedStates = map[string]bool{"down": true, "stopped": true, "failed": true, "gave-up": true}

// servicesDown: the open project's dispatch does not run, however busmon
// reached it; unknown ("") is never down.
func (m Model) servicesDown() bool { return stoppedStates[m.snap.dispatch] }

// stoppedBanner: the project was reached by a switch and its dispatch does
// not run (project-switch-ux item 1): read-only (readonly.go).
func (m Model) stoppedBanner() bool { return m.cfg.from != "" && m.servicesDown() }

// bannerLine is the stopped project's row under the header: what it is,
// then the keys out, the way back last.
func (m Model) bannerLine(width int) Line { return FitLine(m.stoppedBannerSegs(), width) }

// stoppedBannerSegs is bannerLine's words, unfitted (the alert line's). A
// project busmon opened on directly with its services down (busmon-start-
// services, the person 2026-12-15) offers S the same way, neither read-only
// nor a way back.
func (m Model) stoppedBannerSegs() Line {
	sep := Seg{Text: " · ", Role: RoleMuted}
	if !m.stoppedBanner() {
		return Line{{Text: " services down", Role: RoleAttention, Bold: true}, sep, {Text: "dispatch " + m.snap.dispatch, Role: RoleAttention},
			sep, {Text: "S", Role: RoleAccent, Bold: true}, {Text: " start services", Role: RoleMuted},
			sep, {Text: "M", Role: RoleAccent, Bold: true}, {Text: " projects", Role: RoleMuted}}
	}
	l := Line{{Text: " stopped project", Role: RoleAttention, Bold: true}, sep, {Text: "read-only", Role: RoleAttention},
		sep, {Text: "S", Role: RoleAccent, Bold: true}, {Text: " start services", Role: RoleMuted},
		sep, {Text: "M", Role: RoleAccent, Bold: true}, {Text: " projects", Role: RoleMuted},
		sep, {Text: "B", Role: RoleAccent, Bold: true}, {Text: " back to " + m.cfg.from, Role: RoleMuted}}
	return l
}

// palProject is /project <name>.
func (m *Model) palProject(args []string) tea.Cmd { return m.switchProject(args[0]) }

// projectNamesCmd reads the broker's projects once (the palette's /project
// completions).
func (m *Model) projectNamesCmd() tea.Cmd {
	list, ctx := m.cfg.listProjects, m.cfg.ctx
	if list == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		names, _ := list(c)
		return projectNamesMsg{names: names}
	}
}

// cacheSnapshot is the cache as saveCache writes it.
func (m *Model) cacheSnapshot() busmonCache {
	c := *m.cache_()
	c.Snoozes = make(map[string]int64, len(m.sig.cache.Snoozes))
	for k, v := range m.sig.cache.Snoozes {
		c.Snoozes[k] = v
	}
	c.Read = append([]string(nil), m.sig.cache.Read...)
	c.Answered = append([]string(nil), m.sig.cache.Answered...)
	c.Sent = append([]string(nil), m.sig.cache.Sent...)
	c.Acts = append([]sentAct(nil), m.sig.cache.Acts...)
	c.ChatHidden = maps.Clone(m.sig.cache.ChatHidden)
	return c
}

// execFn is how main re-executes busmon (a test replaces it).
var execFn = func(path string, argv, env []string) error { return syscallExec(path, argv, env) }

// finishSwitch is main's end of a switch, after the program quit and the
// terminal was restored: the old project's cache written synchronously (the
// model's saveCache is an asynchronous command that tea.Quit may outrun),
// then busmon re-executed on the target. A cache that cannot be written, or
// an exec that fails, stops with the command to type.
func finishSwitch(fm Model, opts busmonOpts, set map[string]bool, stderr io.Writer) int {
	argv := switchArgv(opts, set, fm.cfg.project, fm.switchTo)
	again := "busmon " + strings.Join(argv, " ")
	if path := fm.cfg.cachePath; path != "" {
		c := fm.cacheSnapshot()
		if err := c.save(path); err != nil {
			fmt.Fprintf(stderr, "error: %s's read marks not saved: %v\nopen %s with: %s\n", fm.cfg.project, err, fm.switchTo, again)
			return 1
		}
	}
	exe, err := os.Executable()
	if err == nil {
		err = execFn(exe, append([]string{exe}, argv...), os.Environ())
	}
	fmt.Fprintf(stderr, "error: cannot open %s: %v\nopen it with: %s\n", fm.switchTo, err, again)
	return 1
}

// newOpenHerePick is the picker's screen as busmon's start fallback (§2.5):
// the same list and the same check on the broker, but Enter records the
// project in chosen, for this busmon to open, instead of running agentbus up.
func newOpenHerePick(ctx context.Context, dir string, rows []projlist.Row, listErr error, keys projlist.KeysFunc, chosen *string) pickShell {
	m := newPickShell(ctx, dir, rows, listErr, keys, func(name string) error { *chosen = name; return nil })
	m.verb = "opening"
	return m
}

// runOpenHerePick is main's entry to it (a test replaces it): the project
// chosen ("" none) and the exit code when none was.
var runOpenHerePick = pickToOpen

// pickToOpen runs the open-here picker full screen.
func pickToOpen(host, theme string) (string, int) {
	dir := rolecfg.ProjectsDir(os.Getenv)
	rows, listErr := projlist.Templates(dir)
	_, noColor := os.LookupEnv("NO_COLOR")
	t, err := ResolveTheme(theme, "", os.Getenv("COLORFGBG"), noColor, terminalColors())
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return "", 2
	}
	th = t
	conn := dialBroker(host)
	defer conn.shutdown()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var chosen string
	m := newOpenHerePick(ctx, dir, rows, listErr, conn.keys, &chosen)
	m.connFailed = conn.failed
	m.status, m.statusErr = "no project named (--project, AGENT_BUS_PROJECT, none used before): choose one to open", false
	if _, err := tea.NewProgram(m, tea.WithContext(ctx)).Run(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return "", 1
	}
	return chosen, 0
}

// openPicked opens the picked project by the same exec as a switch.
func openPicked(project string, opts busmonOpts, set map[string]bool, stderr io.Writer) int {
	argv := switchArgv(opts, set, "", project)
	exe, err := os.Executable()
	if err == nil {
		err = execFn(exe, append([]string{exe}, argv...), os.Environ())
	}
	fmt.Fprintf(stderr, "error: cannot open %s: %v\nopen it with: busmon %s\n", project, err, strings.Join(argv, " "))
	return 1
}
