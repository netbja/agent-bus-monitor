package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/quota"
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
	if ch.agent == "master" { // T§3 "Master messages": mint, whatever its provider
		role = RoleOK
	}
	marked := false // a ? drawn: the legend explains it (T§4)
	head := func(bar Role, name string, at time.Time, mark bool) Line {
		l := Line{{Text: GlyphChatBar, Role: bar}, {Text: " "}, {Text: name, Role: bar, Bold: true}}
		if t := m.chatTime(at); t != "" {
			l = append(l, Seg{Text: "  " + t, Role: RoleMuted})
		}
		if mark {
			marked = true
			l = append(l, Seg{Text: " ?", Role: RoleDim})
		}
		return l
	}
	agentHead := func(at time.Time) Line { return head(role, ch.agent, at, true) }
	// barred is l under its message's bar, in place of its first two cells.
	barred := func(bar Role, l Line) Line {
		return append(Line{{Text: GlyphChatBar, Role: bar}, {Text: " "}}, l...)
	}
	person := "you"
	if n := m.cfg.settings.PersonName; n != "" {
		person = Preview(n)
	}
	blocks := m.cfg.settings.ChatBackgrounds
	qs := m.chatAsks(ch.agent)
	newest := "" // the question Enter on an empty input acts on (chatAnswer)
	if len(qs) > 0 {
		newest = qs[len(qs)-1].key()
	}
	question := func(q chatQuestion) { // §8.4: drawn at its time, as the agent's
		cur = "q:" + q.askID + "\x00" + q.qid
		sep(q.at)
		add(FitLine(agentHead(q.at), w))
		l := Line{{Text: GlyphChatBar, Role: role}, {Text: " "}, {Text: GlyphWarn + " pending question: ", Role: RoleAttention, Bold: true}, {Text: "\"" + Preview(q.text) + "\"", Role: RoleText}}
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
				add(FitLine(barred(role, Line{{Text: "  "}, {Text: "Enter on an empty input: " + what, Role: RoleMuted}}), w))
			}
			return
		}
		for i, o := range q.options { // as the ask panel numbers them (askPanelLayout)
			add(FitLine(barred(role, Line{{Text: "  "}, {Text: Preview(askOptionLine(i, o)), Role: RoleText}}), w))
			if o.Description != "" {
				add(FitLine(barred(role, Line{{Text: "     "}, {Text: Preview(o.Description), Role: RoleMuted}}), w))
			}
		}
		hint := "type its number then Enter · any other text is your answer · Enter on an empty input folds"
		if len(q.options) > 0 {
			hint = fmt.Sprintf("1-%d then Enter answers · any other text is your answer · Enter on an empty input folds", min(len(q.options), 9))
		}
		add(FitLine(barred(role, Line{{Text: "  "}, {Text: hint, Role: RoleMuted}}), w))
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
		bar, block := role, BlockNone
		var h Line
		switch {
		case e.person && (e.pending || e.stream == "cmd" && sent[e.id]):
			bar, h = RoleAccent, head(RoleAccent, person, e.at, false)
		case e.person: // a person entry busmon did not send: the name is a claim (§5)
			bar, h = RoleAccent, head(RoleAccent, person, e.at, true)
		default:
			h = agentHead(e.at)
		}
		if e.person && blocks { // T§3, Q2 A: the person's block on its background
			block = BlockPerson
		}
		if e.pending {
			h = append(h, Seg{Text: "  sending" + GlyphEllipsis, Role: RoleDim})
		}
		var body []Line
		if e.pending || e.id == "" {
			body = renderMarkdown(e.text, max(1, w-2))
		} else {
			body = m.cache.markdown("chat:"+e.stream+":"+e.id, e.text, max(1, w-2))
		}
		add(onBlock(FitLine(h, w), w, block))
		for _, l := range body {
			add(onBlock(barred(bar, l), w, block))
		}
	}
	for _, q := range qs {
		question(q)
	}
	if marked { // T§4: the compact mark keeps its meaning on screen
		legend := FitLine(Line{{Text: "? ", Role: RoleDim, Bold: true}, {Text: "sender not verified: a bus name is not bound to who wrote it", Role: RoleDim}}, w)
		out, keys = append([]Line{legend, {}}, out...), append([]string{keys[0], keys[0]}, keys...)
	}
	return out, keys
}

// onBlock is l padded to w with every run on block's background; l as it
// is for BlockNone. A cached Markdown line is copied, never written to.
func onBlock(l Line, w int, block Block) Line {
	if block == BlockNone {
		return l
	}
	out := make(Line, 0, len(l)+1)
	for _, s := range l {
		s.Block = block
		out = append(out, s)
	}
	if pad := w - out.Width(); pad > 0 {
		out = append(out, Seg{Text: strings.Repeat(" ", pad), Block: block})
	}
	return out
}

// chatTime is a message's time as chat.timestamps writes it: clock (15:04,
// the default), relative (display.date_format's words), off ("").
func (m *Model) chatTime(at time.Time) string {
	switch m.cfg.settings.ChatTimestamps {
	case "off":
		return ""
	case "relative":
		return quota.ResetLabel(at, time.Now(), dateFormat)
	}
	return at.Local().Format("15:04")
}
