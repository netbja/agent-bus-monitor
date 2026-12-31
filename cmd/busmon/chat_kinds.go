package main

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// How a message of the chat's thread is drawn (busmon-chat-simple-design §3):
// whole, with no name and no time on its row. Where it stands says whose it is:
// the person's own at the right, an agent's at the left, busmon's words on what
// the person did at the right, with a sign in a cell no agent's text reaches
// (signW).

// chatGapMin is the silence after which the time is said again.
const chatGapMin = 15 * time.Minute

// notFromHere is said of an entry in the person's name this busmon did not
// send: any agent can write one, and it is also their own from another machine.
const notFromHere = "not sent from this busmon"

// rightWidth is the most the words at the person's side take of w, their sign
// not counted.
func rightWidth(w int) int { return max(1, w*78/100) }

// signW is the end of every row that no text of anyone else reaches, blank
// there (§3.3): blank glyphs or a code block can put such a text at any other
// place, busmon's own lines' too. Its last cell says whose words a row at the
// right holds: GlyphSaidHere busmon's, GlyphSaidYou the person's.
const signW = 2

// plainEnd is l, drawn in w cells, with nothing of its own after its text: a
// row is filled in the style of its last cell, so a code block's background
// would run to the end.
func plainEnd(l Line, w int) Line {
	if pad := w - l.Width(); pad > 0 && len(l) > 0 {
		return append(slices.Clone(l), Seg{Text: strings.Repeat(" ", pad)})
	}
	return l
}

// theirW is what a row of anyone else's text has of w cells.
func theirW(w int) int { return max(1, w-signW) }

// signed is l at the right of w cells, sign after it; "": its place blank.
func signed(l Line, w int, sign string) Line {
	l = atRight(FitLine(l, min(l.Width(), theirW(w))), theirW(w))
	if sign == "" {
		return l
	}
	return append(l, Seg{Text: " "}, Seg{Text: sign, Role: RoleDim})
}

// signedLeft is l at the left of w cells, sign in the last of them.
func signedLeft(l Line, w int, sign string) Line {
	return append(plainEnd(FitLine(l, theirW(w)), theirW(w)), Seg{Text: " "}, Seg{Text: sign, Role: RoleDim})
}

// atRight is l at the right end of w cells.
func atRight(l Line, w int) Line {
	return append(Line{{Text: strings.Repeat(" ", max(0, w-l.Width()))}}, l...)
}

// didRows are busmon's words on what the person did here, muted, at the right.
// Only the first row, which starts with busmon's own, has its sign: the rest
// may quote an option an agent wrote.
func didRows(words string, w int) []Line {
	out := wrapPlain(words, rightWidth(w), RoleMuted, false)
	sign := GlyphSaidHere
	for i := range out {
		out[i] = signed(out[i], w, sign)
		sign = ""
	}
	return out
}

// yourRows are the person's own words, body, at the right: a block on its own
// background, or › before them and ‹ after each row where there is none.
func (m *Model) yourRows(body []Line, w int) []Line {
	block := BlockNone
	if m.cfg.settings.ChatBackgrounds && th.Palette() != PaletteNone && th.Palette() != Palette16 {
		block = BlockPerson
	}
	in := 0
	for _, l := range body {
		in = max(in, l.Width())
	}
	in = min(in, max(1, rightWidth(w)-2))
	out := make([]Line, 0, len(body))
	for i, l := range body {
		l = FitLine(slices.Clone(l), in)
		lead := Seg{Text: "  "}
		switch {
		case block != BlockNone:
			lead.Text = " "
		case i == 0:
			lead = Seg{Text: GlyphPrompt + " ", Role: RoleAccent, Bold: true}
		}
		l = append(Line{lead}, l...)
		if pad := in + 2 - l.Width(); pad > 0 {
			l = append(l, Seg{Text: strings.Repeat(" ", pad)})
		}
		if block == BlockNone {
			out = append(out, signed(l, w, GlyphSaidYou))
		} else {
			out = append(out, atRight(onBlock(l, in+2, block), w))
		}
	}
	return out
}

// claimRows say that name's entry was not sent from here: whole, never cut.
func claimRows(name string, w int) []Line {
	out := wrapPlain(Preview(name)+"? "+notFromHere, max(1, theirW(w)-2), RoleMuted, true)
	for i := range out {
		out[i] = indented(out[i])
	}
	return out
}

// theirRows are an agent's words: plain, or an update, muted with · in front.
func theirRows(body []Line, update bool, w int) []Line {
	out := make([]Line, 0, len(body))
	for i, l := range body {
		lead := Seg{Text: "  "}
		if update {
			l = slices.Clone(l)
			for j := range l {
				if l[j].Link == "" && l[j].Block == BlockNone {
					l[j].Role = RoleMuted
				}
			}
			if i == 0 {
				lead = Seg{Text: "· ", Role: RoleMuted}
			}
		}
		out = append(out, FitLine(append(Line{lead}, l...), theirW(w)))
	}
	return out
}

// chatOurs: this busmon sent entry e of the person's.
func (m *Model) chatOurs(e chatEntry) bool {
	c := m.cache_()
	switch {
	case !e.person:
		return false
	case e.pending:
		return true
	case e.qid != "":
		return c.sentAnswer(e.ref, e.qid, e.said)
	}
	_, merge := c.sentMerge(e.id)
	return e.stream == "cmd" && (merge || slices.Contains(c.Sent, e.id))
}

// chatUpdates are the thread's reports that ask nothing: all but one with a
// need, one with actions, and the first after an entry this busmon sent.
func (m *Model) chatUpdates(ch *chatView) map[string]bool {
	out, asked := map[string]bool{}, false
	for _, e := range ch.entries {
		switch {
		case m.chatOurs(e):
			asked = true
		case e.stream == "report" && e.ev.ID != "":
			if !asked && e.ev.Needs == "" && len(shownActions(e.ev)) == 0 {
				out[e.id] = true
			}
			asked = false
		}
	}
	return out
}

// chatReportRows draws report ev whole at w cells, a long one folded under key.
// An agent other than the thread's is named. outcome is its cleared card's word
// ("resolved 09:27"), busmon's, so at the right.
func (m *Model) chatReportRows(ch *chatView, key string, ev bus.Event, update bool, outcome string, w int) (out []Line, long bool) {
	if ev.Agent != ch.agent {
		out = append(out, FitLine(indented(Line{{Text: Preview(ev.Agent), Role: m.chatAgentRole(ev.Agent), Bold: true}}), theirW(w)))
	}
	body, long := ch.folded(key, m.cache.markdown("chat:report:"+ev.ID, reportFullText(ev), max(1, theirW(w)-2)))
	out = append(out, theirRows(body, update, w)...)
	if outcome != "" {
		out = append(out, didRows(GlyphDone+" "+outcome, w)...)
	}
	return out, long
}

// chatTimeRows are the thread's times: one in the middle at each new day, with
// its date, and after chatGapMin without a message; else none.
func (m *Model) chatTimeRows(last, at time.Time, w int) []Line {
	words := m.chatTime(at)
	if d := at.Local(); last.IsZero() || d.Format(time.DateOnly) != last.Local().Format(time.DateOnly) {
		if words != "" {
			words = " " + d.Format("15:04") // not "relative"'s words, which may name the day again
		}
		words = d.Format("Mon 01-02") + words
	} else if at.Sub(last) < chatGapMin {
		words = ""
	}
	if words == "" {
		return nil
	}
	return []Line{FitLine(Line{{Text: strings.Repeat(" ", max(0, w-Width(words))/2)}, {Text: words, Role: RoleDim}}, w)}
}

// chatPicked is what the selected message is: who wrote it, when, whether this
// busmon sent it, and its text as it was written.
type chatPicked struct {
	who, says, text string
	at              time.Time
	ev              bus.Event // an agent's message, to reply to
}

// chatPickedOf is the message of row key; ok false when the key names none.
func (m *Model) chatPickedOf(ch *chatView, key string) (chatPicked, bool) {
	const claim = "sender not verified"
	if id, ok := chatReportOfKey(key); ok {
		ev, ok := m.chatReportEvent(ch, id)
		return chatPicked{who: ev.Agent, says: claim, text: reportFullText(ev), at: bus.IDTime(id), ev: ev}, ok
	}
	for _, a := range m.chatAskMarks(ch) {
		if a.key == key {
			qs := []string{}
			for _, q := range a.ask.Questions {
				qs = append(qs, q.Question)
			}
			return chatPicked{who: a.ask.From, says: claim, text: strings.Join(qs, "\n"), at: a.at}, true
		}
	}
	for _, e := range ch.entries {
		if chatEntryKey(e) != key {
			continue
		}
		p := chatPicked{who: ch.agent, says: claim, text: cmp.Or(e.said, e.text), at: e.at}
		switch {
		case m.chatOurs(e):
			p.who, p.says = "you", "sent from this busmon"
		case e.person:
			p.who, p.says = m.cfg.self+"?", notFromHere
		default:
			p.ev = bus.Event{Kind: "cmd", ID: e.id, From: ch.agent, Target: m.cfg.self, Message: e.text}
		}
		return p, true
	}
	return chatPicked{}, false
}

// chatPickedHeader is the header's row while a message is selected: "master ·
// 15:47 · sender not verified". The name and the time are cut before the words.
func chatPickedHeader(p chatPicked, w int) Line {
	says := Seg{Text: p.says, Role: RoleMuted}
	lead := Preview(p.who) + " · " + p.at.Local().Format("15:04") + " · "
	if room := w - Width(says.Text); room < Width(lead) {
		lead = Fit(lead, max(0, room-1))
		if lead != "" {
			lead += " "
		}
	}
	return FitLine(Line{{Text: lead, Role: RoleText, Bold: true}, says}, w)
}
