package main

import (
	"context"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	guardian "github.com/netbja/agent-bus-monitor/health"
)

// Board round 2 item 1 (the person's answer to "Pas prêt"): a For you card
// for an agent that waits in its terminal (a stuck screen, or its client's
// prompt) shows the terminal's last lines, read live from this machine's
// holder through the agent page's read-only path (termpreview.go), and t
// attaches. The text is kept in this busmon's memory for the draw only:
// never written to the bus, a file or the log.

// waitScreenLines is how many of the screen's last non-blank lines a card
// shows.
const waitScreenLines = 3

// waitScreenRead bounds one poll's reads of the waiting agents' terminals.
const waitScreenRead = 2 * time.Second

// waitScreensMsg is one poll's reads, by agent.
type waitScreensMsg struct{ views map[string]termView }

// waitItemAgent is the agent of a For you item that waits in its terminal
// (attention's stuck and prompt items), "" for any other item.
func waitItemAgent(key, agent string) string {
	if strings.HasPrefix(key, "stuck:") || strings.HasPrefix(key, "prompt:") {
		return agent
	}
	return ""
}

// waitAgents are the agents For you shows waiting in their terminals, sorted.
func (m *Model) waitAgents() []string {
	var out []string
	for _, it := range m.forYou {
		if a := waitItemAgent(it.Key, it.Agent); a != "" && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	slices.Sort(out)
	return out
}

// readWaitScreens drops the reads of agents no longer waiting and reads the
// terminals of those who are, in one command; nil when none waits or no
// holder is on this machine.
func (m *Model) readWaitScreens() tea.Cmd {
	agents := m.waitAgents()
	for a := range m.ui.waitScreens {
		if !slices.Contains(agents, a) {
			delete(m.ui.waitScreens, a)
		}
	}
	h, project := m.cfg.terms, m.cfg.project
	if len(agents) == 0 || h == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), waitScreenRead)
		defer cancel()
		views := map[string]termView{}
		for _, a := range agents {
			views[a] = readTermView(ctx, h, project, a, termPageRows)
		}
		return waitScreensMsg{views: views}
	}
}

// applyWaitScreens keeps the reads of the agents still waiting.
func (m *Model) applyWaitScreens(msg waitScreensMsg) {
	agents := m.waitAgents()
	if m.ui.waitScreens == nil {
		m.ui.waitScreens = map[string]termView{}
	}
	for a, v := range msg.views {
		if slices.Contains(agents, a) {
			v.procs = nil // the card draws the screen only
			m.ui.waitScreens[a] = v
		}
	}
}

// cardWaitAgent is the agent a card waits on in its terminal, "" none.
func cardWaitAgent(c boardCard) string {
	for _, r := range c.Row.Records {
		if r.Kind == "foryou" {
			if a := waitItemAgent(r.ID, r.From); a != "" { // the item's own agent, never the card's owner (§3.4)
				return a
			}
		}
	}
	return ""
}

// waitScreenText is a wait card's screen lines: the last non-blank ones,
// redacted and through Preview; a line saying why when there are none.
func (m *Model) waitScreenText(agent string) []string {
	if m.cfg.terms == nil {
		return []string{"screen not readable here: no holder on this machine"}
	}
	v, ok := m.ui.waitScreens[agent]
	switch {
	case !ok:
		return nil // not read yet
	case v.err != nil:
		return []string{"screen not read: " + Preview(v.err.Error())}
	case !v.found:
		return []string{"no live terminal on this machine's holder"}
	}
	var out []string
	for _, l := range lastNonBlank(v.lines, waitScreenLines) {
		out = append(out, "│ "+Preview(guardian.Redact(l)))
	}
	return out
}
