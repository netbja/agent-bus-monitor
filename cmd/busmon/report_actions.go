package main

import (
	"context"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// A report's suggested actions (status-summary §5.4): a bar under the
// report, on its page and in For you, [1] open #841  [2] reply "yes, merge
// #841". Only the number keys on its page run them; Enter never does. open
// just opens. reply shows its text, its sender and its target once more and
// sends only on y, as a directive with human=yes and draft_by=<sender>,
// never typed=yes: the receiver reads it as the person's press of the
// sender's own words. Each press is audited.

// shownActions are the actions busmon offers for ev: open always; reply
// only on a report whose sender (its entry's agent field, the positional
// report <self>) is master. Any agent can write a report, so another's
// reply is never offered (foureyes r1).
func shownActions(ev bus.Event) []bus.ReportAction {
	var out []bus.ReportAction
	for _, a := range ev.Actions() {
		if a.Kind == bus.ActionReply && ev.Agent != "master" {
			continue
		}
		out = append(out, a)
	}
	return out
}

// actionBar is the bar on a report's page, cut to width.
func actionBar(acts []bus.ReportAction, width int) Line {
	var l Line
	for i, a := range acts {
		if i > 0 {
			l = append(l, S(RoleText, "  "))
		}
		l = append(l, S(RoleAccent, "["+strconv.Itoa(i+1)+"]"), S(RoleText, " "+Preview(a.Label)))
	}
	return FitLine(l, width)
}

// actionBarText is the bar as one string: For you's row carries it.
func actionBarText(acts []bus.ReportAction) string {
	parts := make([]string, len(acts))
	for i, a := range acts {
		parts[i] = "[" + strconv.Itoa(i+1) + "] " + Preview(a.Label)
	}
	return strings.Join(parts, "  ")
}

// actionRef is an open action's id as a link's ref (links.go): a PR, an
// entry or ask, else a board task.
func actionRef(arg string) string {
	switch {
	case strings.HasPrefix(arg, "#"):
		return "pr:" + arg[1:]
	case strings.Contains(arg, "-") && arg[0] >= '0' && arg[0] <= '9':
		return "id:" + arg
	}
	return "task:" + arg
}

// runAction runs a pressed action of report ev.
func (m *Model) runAction(ev bus.Event, a bus.ReportAction) tea.Cmd {
	if a.Kind == bus.ActionOpen {
		return tea.Batch(m.openLink(actionRef(a.Arg)), m.auditOpenCmd(ev.ID, a.Arg))
	}
	if a.Kind != bus.ActionReply || ev.Agent != "master" { // shownActions' rule, again at the press
		return nil
	}
	from := ev.Agent
	m.openConfirm(&confirmDialog{Title: "send " + from + "'s drafted reply?",
		Body: []string{`"` + Preview(a.Arg) + `"`, "draft by " + from + " " + GlyphArrowR + " " + from,
			"sent as your press of its words (human=yes), never as typed"},
		Yes: "Send", No: "Cancel",
		OnYes: func(m *Model) tea.Cmd { return m.draftReplyCmd(from, a.Arg, ev.ID) },
		OnNo: func(m *Model) tea.Cmd {
			m.ui.flash, m.ui.flashErr = "nothing sent", false
			return nil
		}})
	return nil
}

// draftReplyMsg is a sent reply action's outcome.
type draftReplyMsg struct {
	target string
	err    error
}

func (m *Model) draftReplyCmd(target, text, ref string) tea.Cmd {
	w, ctx, self := m.cfg.w, m.cfg.ctx, m.cfg.self
	if w == nil {
		m.ui.flash, m.ui.flashErr = "reply not sent: no bus", true
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		_, err := w.DraftReply(c, self, target, text, target, ref)
		return draftReplyMsg{target: target, err: err}
	}
}

func (m *Model) gotDraftReply(msg draftReplyMsg) tea.Cmd {
	if msg.err != nil {
		m.ui.flash, m.ui.flashErr = "reply not sent: "+Preview(msg.err.Error()), true
		return nil
	}
	m.ui.flash, m.ui.flashErr = GlyphDone+" reply sent to "+Preview(msg.target)+" (drafted by it)", false
	return nil
}

// auditOpenCmd writes an open press's audit line; a failure leaves the page
// open (a trail never fails the act it records) and says nothing.
func (m *Model) auditOpenCmd(reportID, arg string) tea.Cmd {
	w, ctx, self := m.cfg.w, m.cfg.ctx, m.cfg.self
	if w == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		_ = w.AuditOpen(c, self, reportID, arg)
		return nil
	}
}
