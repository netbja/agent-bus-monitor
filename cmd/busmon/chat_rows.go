package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The chat's thread drawn as lines (chat-ui-v2-plan §2).

// chatRows draws the thread at width w: day separators, then each message
// as its sender and time over its text, indented, a blank line between.
// keys name each row's message or question (a separator, the one after it):
// what a scrolled-up view is anchored on (chatLayout).
func (m *Model) chatRows(ch *chatView, w int) (out []Line, keys []string) {
	sent := map[string]bool{}
	for _, id := range m.cache_().Sent {
		sent[id] = true
	}
	role := RoleText
	if st := m.snap.agents[ch.agent]; st != nil {
		role = providerRole(st.provider, RoleText)
	}
	cur := ""
	add := func(ls ...Line) {
		for _, l := range ls {
			out, keys = append(out, l), append(keys, cur)
		}
	}
	day := ""
	sep := func(at time.Time) { // the day's separator, or the blank line between two messages
		if d := at.Local().Format("Mon 01-02"); d != day {
			day = d
			if len(out) > 0 {
				add(Line{})
			}
			label := " " + d + " "
			pad := max(0, w-Width(label))
			add(Line{{Text: strings.Repeat("─", pad/2) + label + strings.Repeat("─", pad-pad/2), Role: RoleDim}})
		} else if len(out) > 0 {
			add(Line{})
		}
	}
	agentHead := func(at time.Time) Line {
		return Line{{Text: at.Local().Format("15:04") + " ", Role: RoleMuted}, {Text: ch.agent, Role: role, Bold: true}, {Text: " (unverified)", Role: RoleDim}}
	}
	qs := m.chatAsks(ch.agent)
	newest := "" // the question Enter on an empty input acts on (chatAnswer)
	if len(qs) > 0 {
		newest = qs[len(qs)-1].key()
	}
	question := func(q chatQuestion) { // §8.4: drawn at its time, as the agent's
		cur = "q:" + q.askID + "\x00" + q.qid
		sep(q.at)
		add(FitLine(agentHead(q.at), w))
		l := Line{{Text: "  "}, {Text: GlyphWarn + " pending question: ", Role: RoleAttention, Bold: true}, {Text: "\"" + Preview(q.text) + "\"", Role: RoleText}}
		add(FitLine(l, w))
		if q.key() != ch.unfold {
			if q.key() == newest {
				what := "its options"
				if a, ok := findAsk(m.snap.asks, q.askID); ok && typedProofQuestion(a, q.qid) {
					what = "its ask page"
					if bus.PromoteQuestion(q.qid) {
						what = "the promotion's dialog"
					}
				}
				add(FitLine(Line{{Text: "    "}, {Text: "Enter on an empty input: " + what, Role: RoleMuted}}, w))
			}
			return
		}
		for i, o := range q.options { // as the ask panel numbers them (askPanelLayout)
			add(FitLine(Line{{Text: "    "}, {Text: Preview(askOptionLine(i, o)), Role: RoleText}}, w))
			if o.Description != "" {
				add(FitLine(Line{{Text: "       "}, {Text: Preview(o.Description), Role: RoleMuted}}, w))
			}
		}
		hint := "type its number then Enter · any other text is your answer · Enter on an empty input folds"
		if len(q.options) > 0 {
			hint = fmt.Sprintf("1-%d then Enter answers · any other text is your answer · Enter on an empty input folds", min(len(q.options), 9))
		}
		add(FitLine(Line{{Text: "    "}, {Text: hint, Role: RoleMuted}}, w))
	}
	for _, e := range ch.entries {
		for len(qs) > 0 && (e.pending || qs[0].at.Before(e.at)) { // the pending lines go last
			question(qs[0])
			qs = qs[1:]
		}
		cur = "e:" + e.stream + ":" + e.id
		if e.pending {
			cur = "p:" + strconv.Itoa(e.seq)
		}
		sep(e.at)
		head := Line{{Text: e.at.Local().Format("15:04") + " ", Role: RoleMuted}}
		switch {
		case e.person && (e.pending || e.stream == "cmd" && sent[e.id]):
			head = append(head, Seg{Text: "you", Role: RoleAccent, Bold: true})
		case e.person:
			head = append(head, Seg{Text: "you? (unverified)", Role: RoleAttention})
		default:
			head = agentHead(e.at)
		}
		if e.pending {
			head = append(head, Seg{Text: "  sending" + GlyphEllipsis, Role: RoleDim})
		}
		add(FitLine(head, w))
		var body []Line
		if e.pending || e.id == "" {
			body = renderMarkdown(e.text, max(1, w-2))
		} else {
			body = m.cache.markdown("chat:"+e.stream+":"+e.id, e.text, max(1, w-2))
		}
		for _, l := range body {
			add(append(Line{{Text: "  "}}, l...))
		}
	}
	for _, q := range qs {
		question(q)
	}
	return out, keys
}
