package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
)

// fidelity states how much of a message's original text is actually in hand.
// The operator has to be able to tell four situations apart, because each one
// calls for a different next move: the text is all here; it was cut short when
// it was published (asking the author to resend is the only way back); only the
// one-line preview was ever stored; or the entry has aged out of the stream.
// Label is the claim, Tone colours it, Caveat is what weakens it.
type fidelity struct {
	Label  string
	Tone   string
	Caveat string
}

// unmarked is the caveat carried by every entry published before the
// Coordination v1 completeness marker existed. Per that contract an entry with
// no marker is explicitly *unknown*, even when nothing suggests it was cut —
// so busmon says "unverified" rather than quietly promising completeness.
const unmarked = "completeness not marked on this entry — published before the marker existed"

// classify maps an entry's stored text to what can honestly be said about it.
// textComplete is the Coordination v1 marker: "yes" complete, "no" truncated at
// publish, "" unmarked/legacy. preview is the bounded one-line field every entry
// carries; full is the retained multi-line text (reports only, and only when it
// says more than the preview).
func classify(kind, preview, full, textComplete string) fidelity {
	switch textComplete {
	case "yes":
		if full != "" {
			return fidelity{Label: fmt.Sprintf("complete — full text retained (%d chars)", runeLen(full)), Tone: "green"}
		}
		return fidelity{Label: "complete — this is the whole message as published", Tone: "green"}
	case "no":
		return fidelity{Label: "truncated at publish — the rest was never stored", Tone: "yellow"}
	}
	// No marker: the entry is from before Coordination v1. A trailing "…" is
	// NOT evidence of a cut — SanitizeReportMessage writes one when it
	// truncates, but an author may also simply have ended a sentence with it,
	// so reading it as proof would turn a guess into a claim. Unmarked entries
	// report what is stored and admit the rest is unknown.
	switch {
	case full != "":
		return fidelity{Label: fmt.Sprintf("retained text, %d chars", runeLen(full)), Tone: "yellow", Caveat: unmarked}
	case kind == "report":
		return fidelity{Label: "one-line preview, no further text retained", Tone: "yellow", Caveat: unmarked}
	default:
		return fidelity{Label: "the single text field this stream stores", Tone: "yellow", Caveat: unmarked}
	}
}

// missingFidelity is the fourth state: an id somebody still points at reads back
// empty. That is all it means — an empty range cannot tell a trimmed entry from
// a deleted one or from an id that never existed, so the label stops at "not
// retained" and does not name a cause.
func missingFidelity() fidelity {
	return fidelity{Label: "not retained — this id reads back empty (cause unknown)", Tone: "red"}
}

// eventFidelity classifies one feed event against the Coordination v1
// completeness marker: "yes" complete, "no" truncated at publish, and empty for
// every entry published before the marker existed — which classify reports as
// unverified rather than guessing from the text.
func eventFidelity(e bus.Event) fidelity {
	return classify(e.Kind, e.Message, e.Full, e.TextComplete)
}

// messageBody is the most complete text busmon holds for an entry: the retained
// full text when there is one, else the stored preview. Newlines are kept — the
// flat feed collapses them, this view is where they come back.
func messageBody(e bus.Event) string {
	if e.Full != "" {
		return e.Full
	}
	return e.Message
}

func runeLen(s string) int { return len([]rune(s)) }

// threadState is what busmon knows about a cmd entry's thread at render time.
// Loaded false means the read has not come back yet — rendered as "loading",
// never as "no replies", which would read as an answered request.
type threadState struct {
	ID      string
	Entries []bus.Event
	Loaded  bool
	Err     error
}

// detailKind names the stream and, where the stream has a sub-type, that too.
func detailKind(e bus.Event) string {
	switch e.Kind {
	case "report":
		if e.RKind != "" {
			return "report · " + e.RKind
		}
		return "report"
	case "cmd":
		if e.Type != "" {
			return "cmd · " + e.Type
		}
		return "cmd"
	case "":
		return "(unknown)"
	}
	return e.Kind
}

// detailFrom is the author: status/report carry an agent, notify/cmd a sender.
func detailFrom(e bus.Event) string {
	switch {
	case e.Agent != "":
		return e.Agent
	case e.From != "":
		return e.From
	}
	return "(unknown)"
}

// detailTo is the addressee: a cmd entry's target, a report's addressees
// (report --to, busmon-reply-target); anything else is a broadcast, and
// saying so is more useful than an empty field.
func detailTo(e bus.Event) string {
	if e.Target != "" {
		return e.Target
	}
	if e.Kind == "report" && e.To != "" {
		return strings.ReplaceAll(e.To, ",", ", ")
	}
	return "(broadcast — every reader of this project)"
}

// threadID is the identity of an entry's thread: its ref when it carries one,
// else its own id (it is then the root). Only cmd entries thread; the other
// streams carry no correlation id and must not be given a made-up one.
func threadID(e bus.Event) string {
	if e.Kind != "cmd" {
		return ""
	}
	if e.Ref != "" {
		return e.Ref
	}
	return e.ID
}

// detailThread renders the thread row: the id, whether this entry is the root
// or a reply, and how much of the thread survives in the stream.
func detailThread(e bus.Event, th threadState) Line {
	id := threadID(e)
	if id == "" {
		return Line{S(RoleMuted, "— (this stream carries no thread id)")}
	}
	// A ref is whatever the sender chose to correlate on — `agentbus challenge`
	// refs are subjects like "pr-42", not stream ids — so "root" is only a
	// meaningful word when the thread id could name an entry at all.
	pos := "in thread"
	switch {
	case id == e.ID:
		pos = "thread root"
	case looksLikeStreamID(id):
		pos = "reply in thread"
	}
	out := Line{S(RoleText, Preview(id)), S(RoleText, "  "), S(RoleMuted, "("+pos+")")}
	switch {
	case th.Err != nil:
		out = append(out, S(RoleText, "  "), S(RoleError, "[thread unreadable: "+Preview(th.Err.Error())+"]"))
	case !th.Loaded:
		out = append(out, S(RoleText, "  "), S(RoleMuted, "[reading…]"))
	default:
		word := "entries"
		if len(th.Entries) == 1 {
			word = "entry"
		}
		out = append(out, S(RoleText, "  "), S(RoleMuted, fmt.Sprintf("[%d retained %s]", len(th.Entries), word)))
	}
	return out
}

// detailText renders the whole overlay: a metadata block, the full body, and —
// for a cmd — the thread transcript. Everything it claims is read from the
// entry; nothing is inferred from silence.
func detailText(e bus.Event, at, now time.Time, th threadState) []Line {
	return detailTextOf(e, at, now, th, nil, false)
}

// detailTextOf is detailText with a report's ids as links, a name a link
// when isTask says it is a board task, and its sources line folded or open
// (status-summary §5.2, §5.3); any other entry's text is drawn as written. The technical block below links nothing: the
// entry's own id is no page to open.
func detailTextOf(e bus.Event, at, now time.Time, th threadState, isTask func(string) bool, sourcesOpen bool) []Line {
	var b body
	var rows fields // the technical block, after the body
	row := rows.add

	// One attribution line, then the body with what can honestly be said about
	// its completeness right under it; the technical block follows.
	who := detailFrom(e)
	if e.Target != "" {
		who += " → " + e.Target
	}
	b.text(Preview(who)).text("  ").
		seg(RoleMuted, at.Format("2006-01-02 15:04:05")+" ("+humanAge(now.Sub(at))+" ago)").text("\n\n")
	if text := messageBody(e); text != "" && e.Kind == "report" { // a report's text: ids as links, sources folded (§5.2, §5.3)
		text, src := splitSources(text)
		b.join(linkLines(renderMarkdown(text, mdWidth), isTask))
		if src != nil {
			b.text("\n").join(sourcesLines(src, sourcesOpen, isTask))
		}
		if acts := shownActions(e); len(acts) > 0 { // the bar under the report: its number keys run them (§5.4)
			b.text("\n\n").join([]Line{actionBar(acts, mdWidth)})
		}
	} else if text != "" {
		b.join(renderMarkdown(text, mdWidth))
	} else {
		b.seg(RoleMuted, "(no text)")
	}
	b.text("\n\n")
	f := eventFidelity(e)
	row("text", S(colorRole(f.Tone), f.Label))
	if f.Caveat != "" {
		row("", S(RoleMuted, f.Caveat))
	}
	if e.Kind == "status" && e.State != "" {
		row("state", S(colorRole(stateColor(e.State)), Preview(e.State)), S(RoleText, "  "), S(RoleMuted, "(as declared by the agent)"))
	}
	rows.gap()
	row("kind", S(RoleText, Preview(detailKind(e))))
	row("from", S(RoleText, Preview(detailFrom(e))))
	row("to", S(RoleText, Preview(detailTo(e))))
	row("when", S(RoleText, at.Format("2006-01-02 15:04:05")+"  "), S(RoleMuted, "("+humanAge(now.Sub(at))+" ago)"))
	row("id", S(RoleText, Preview(e.ID)))
	row("thread", detailThread(e, th)...)
	b.fields(&rows, mdWidth)

	if threadID(e) != "" {
		b.text("\n").join(threadSection(e, th, now))
	}
	return b.Lines()
}

// threadSection lists the thread's retained entries oldest→newest. A root that
// is no longer in the stream is called out rather than hidden: "the rest of this
// exchange is gone" is the fact the operator needs when reconstructing a
// request, and an absent root is not an answered one.
func threadSection(e bus.Event, th threadState, now time.Time) []Line {
	id := threadID(e)
	var b body
	b.seg(RoleMuted, "── thread ──").text("\n")
	switch {
	case th.Err != nil:
		b.seg(RoleError, "thread could not be read: "+Preview(th.Err.Error())).text("\n")
		return b.Lines()
	case !th.Loaded:
		b.seg(RoleMuted, "reading the thread…").text("\n")
		return b.Lines()
	case len(th.Entries) == 0:
		b.seg(RoleAttention, "no entry of this thread is in the retained cmd stream").text("\n")
		b.seg(RoleMuted, missingFidelity().Label).text("\n")
		return b.Lines()
	}
	rootHere := false
	for _, t := range th.Entries {
		if t.ID == id {
			rootHere = true
		}
		// The opened entry's own text is above; another entry's text that does
		// not fit its line follows it as written, and leaves the line.
		if text := threadBody(t); text != nil && t.ID != e.ID {
			head := t
			head.Message, head.Full = "", ""
			b.join(threadLine(head, now, false)).text("\n").join(text)
			continue
		}
		b.join(threadLine(t, now, t.ID == e.ID)).text("\n")
	}
	// Only a stream-id thread names an entry that could be missing. A subject
	// ref ("pr-42") has no root entry to lose, and reporting one as absent
	// would invent a gap in an exchange that is whole.
	if !rootHere && looksLikeStreamID(id) {
		b.seg(RoleAttention, "the thread root "+Preview(id)+" is "+missingFidelity().Label).text("\n")
	}
	return b.Lines()
}

// threadPrefix is the width of a transcript row before its text: marker, time,
// type and sender→target with their separators (clip adds one cell, its ellipsis).
const threadPrefix = 2 + 8 + 1 + 9 + 1 + 16 + 1

// threadBody is a thread entry's text as written (Markdown, its paragraphs and
// lists), indented under its line, ending with an empty line; nil when it fits
// on that line already.
func threadBody(e bus.Event) []Line {
	text := messageBody(e)
	if !strings.Contains(strings.TrimSpace(text), "\n") && runeLen(text) <= mdWidth-threadPrefix-1 {
		return nil
	}
	md := renderMarkdown(text, max(20, mdWidth-4))
	if len(md) == 0 {
		md = []Line{nil}
	}
	var b body
	for _, l := range md {
		b.text("    ").segs(l...).text("\n")
	}
	return b.Lines()
}

// threadLine is one transcript row: time, type, sender→target, text. The entry
// the operator opened is marked so it can be found in its own thread. Too
// narrow, it takes two lines.
func threadLine(e bus.Event, now time.Time, self bool) []Line {
	marker := S(RoleText, "  ")
	if self {
		marker = S(RoleAccent, GlyphSelect+" ")
	}
	at := entryTime(e.ID)
	typ := Preview(e.Type)
	if typ == "" {
		typ = "cmd"
	}
	who := Preview(e.From) + "→" + Preview(e.Target)
	text := textfmt.OneLine(Preview(e.Message))
	stamp := Line{marker, S(RoleMuted, at.Format("15:04:05")), S(RoleText, " "), S(RoleDispatch, Fit(typ, 9))}
	if avail := mdWidth - threadPrefix - 1; avail >= 20 {
		return []Line{append(stamp, S(RoleText, " "), S(RoleMuted, Fit(who, 16)), S(RoleText, " "+Truncate(text, avail+1)))}
	}
	// Too narrow for the text beside its metadata (20 cells): who and the text
	// go on their own indented line, still inside the width.
	return []Line{stamp, {S(RoleText, "    "+Truncate(who+"  "+text, max(1, mdWidth-4)))}}
}

// detailPlain is what `y` copies: the message text exactly as stored, newlines
// intact, no colour tags, no metadata framing.
func detailPlain(e bus.Event) string { return CopyText(messageBody(e)) }

// threadPlain is what `Y` copies: the whole retained exchange as plain text, so
// a request interrupted halfway can be pasted somewhere else in one piece.
func threadPlain(e bus.Event, th threadState) string {
	if !th.Loaded || len(th.Entries) == 0 {
		return detailPlain(e)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "thread %s\n", threadID(e))
	for _, t := range th.Entries {
		fmt.Fprintf(&sb, "\n[%s] %s %s → %s\n%s\n",
			entryTime(t.ID).Format("2006-01-02 15:04:05"),
			CopyText(t.Type), CopyText(t.From), CopyText(t.Target), CopyText(messageBody(t)))
	}
	return sb.String()
}

// detailTitle names the overlay after what is open; the overlay frame adds
// the keys that work in it.
func detailTitle(e bus.Event) string { return "Message " + GlyphNone + " " + detailKind(e) }
