package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The compose window (v0.16, spec 2026-10-17-busmon-compose-window-design.md):
// a multi-line editor over the screen. One instance, created at startup; it
// writes a message (with a recipient) or a free answer to one question.

type composeKind int

const (
	composeMessage composeKind = iota
	composeAnswer
	composeIdea   // a new idea (a on F6): the first line its title, the rest its text
	composeMemory // the person's words to remember (a on F7): the first line topic type importance, the rest the words
)

// answerMaxRunes is the free answer's cap (the question panel's, before v0.16).
const answerMaxRunes = 2000

// recipientCompletions is the one completion of the line and the compose
// window: "@<name> " for all, then every name in order, starting with what
// follows the "@". Nothing once a space is typed (the body has started).
func recipientCompletions(text string, names []string) []string {
	if !strings.HasPrefix(text, "@") || strings.ContainsAny(text, " \t\n") {
		return nil
	}
	sorted := slices.Sorted(slices.Values(names))
	var out []string
	for _, n := range append([]string{"all"}, sorted...) {
		if strings.HasPrefix(n, text[1:]) {
			out = append(out, "@"+n+" ")
		}
	}
	return out
}

// toCompletions is the to: field's completion: the field holds only a
// recipient, so a bare prefix ("ma") completes too (the line needs the "@":
// there plain text is a message). An empty field opens no list: Tab there
// moves to the text, and an open list would take the Tab instead.
func toCompletions(text string, names []string) []string {
	if text == "" {
		return nil
	}
	if !strings.HasPrefix(text, "@") {
		text = "@" + text
	}
	return recipientCompletions(text, names)
}

// cutRunes keeps the first n runes of s.
func cutRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}

// normalizeCompose is the text as it is sent: newlines unified, control
// characters other than newline and tab removed, trailing spaces of each line
// and blank lines at both ends trimmed.
func normalizeCompose(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

// rect is where the window goes on a w×h screen below a header of headerH lines.
func composeRect(w, h, headerH int) Rect {
	if w < mediumMinWidth {
		top := min(headerH, h-minHeight+1)
		return Rect{0, top, w, h - top}
	}
	bw, bh := min(100, w-4), min(h-6, 16)
	bh = max(bh, min(h-2, 9)) // at least 6 text lines when the screen allows
	return Rect{(w - bw) / 2, (h - bh) / 2, bw, bh}
}

// --- the ui side ---

// splitRecipient reads the line's leading "@name" (an agent or all, with or
// without a body yet) as the window's recipient; only when the window opens.
func splitRecipient(line string) (to, body string) {
	if !strings.HasPrefix(line, "@") {
		return "", line
	}
	name, rest, _ := strings.Cut(line[1:], " ")
	if name != "all" && !bus.ValidName(name) {
		return "", line
	}
	return "@" + name, strings.TrimSpace(rest)
}

// The context chip's key (status-summary §4.1): compose.context_key, one
// of contextKeys; Ctrl+O unless the person chose another.
var contextKey = keyCtrlO

// contextKeys are the keys compose.context_key may name: Ctrl+O, and two
// for a terminal that swallows it. None is bound in the compose window.
var contextKeys = map[string]struct {
	code  KeyCode
	label string
}{"ctrl+o": {keyCtrlO, "Ctrl+O"}, "ctrl+g": {keyCtrlG, "Ctrl+G"}, "ctrl+k": {keyCtrlK, "Ctrl+K"}}

// setContextKey makes name the chip's key, its help and hint showing it;
// an unknown name keeps Ctrl+O.
func setContextKey(name string) {
	k, ok := contextKeys[name]
	if !ok {
		k = contextKeys["ctrl+o"]
	}
	contextKey = k.code
	for i := range composeBindings {
		if composeBindings[i].Act == ActComposeContext {
			composeBindings[i].Keys = k.label
		}
	}
}

// Compose modes (status-summary §4.2): "" is a directive.
var composeModes = []string{"", bus.IntentQuestion, bus.IntentNote}

// modeWord is the mode as the frame shows it.
func modeWord(mode string) string {
	if mode == "" {
		return "directive"
	}
	return mode
}

// nextMode is the mode after mode on Ctrl+N.
func nextMode(mode string) string {
	i := slices.Index(composeModes, mode)
	return composeModes[(i+1)%len(composeModes)]
}

// contextChip is one attached row (§4.1): its <kind>:<id>, sent as the
// field context, and its label, drawn in the text's first line. A Board
// card's chip (board-plan-refinements §7) has card instead: its words,
// "task · agent · column · last step", drawn on a row of its own above the
// chat's input. Label and card stay local: only ctx is sent.
type contextChip struct{ ctx, label, card string }

// cardChip is the chip c on a Board card attaches, ok false when the card
// names nothing ValidContext accepts. Its words are agent-written: each part
// is scrubbed of ids and cut to one line, as the card draws them.
func cardChip(c boardCard) (contextChip, bool) {
	ch, ok := chipOf(PanelNow, c.Row.Key)
	if !ok {
		return contextChip{}, false
	}
	parts := []string{cardLine(Preview(nowScrub(c.Row.Subject)))}
	if c.Owner != "" {
		parts = append(parts, cardLine(Preview(c.Owner)))
	}
	parts = append(parts, c.Col.String())
	if step := cmp.Or(nowDetail(c.Row.State, c.Row.Phrase), c.Row.State); step != "" {
		parts = append(parts, cardLine(Preview(nowScrub(step))))
	}
	ch.card = strings.Join(parts, " "+GlyphNone+" ")
	return ch, true
}

// cardKeyOfContext is the Board card a chip's context names, chipOf read
// back for the kinds a card is drawn for (a task, a PR, a request, a
// thread); "" for any other context.
func cardKeyOfContext(ctx string) string {
	if !bus.ValidContext(ctx) {
		return ""
	}
	kind, id, _ := strings.Cut(ctx, ":")
	switch kind {
	case "task":
		return "task:" + id
	case "pr":
		return "merge:pr:" + id
	case "board":
		return "req:" + id
	case "thread":
		return "thr:" + id
	}
	return ""
}

// chipOf is the chip for the row keyed key on panel p, ok false for a row
// that names nothing to attach: a PR, a Now task (a request is its
// task), an ask, a plan task, a thread or a gate's challenge, an agent.
func chipOf(p PanelID, key string) (contextChip, bool) {
	mk := func(kind, id, label string) (contextChip, bool) {
		c := contextChip{ctx: kind + ":" + id, label: "[" + label + "]"}
		return c, bus.ValidContext(c.ctx)
	}
	if task, ok := strings.CutPrefix(key, "task:"); p == PanelNow && ok { // a Now task row (busmon-three-tabs §9)
		return mk("task", task, "task: "+task)
	}
	if p == PanelAgents && key != "" {
		return mk("agent", key, "agent "+key)
	}
	return chipOfKey(key)
}

// chipOfKey is the chip a key names by its prefix alone: a page's key, or a
// row of a panel whose rows need no panel to read (chipOf).
func chipOfKey(key string) (contextChip, bool) {
	mk := func(kind, id, label string) (contextChip, bool) {
		c := contextChip{ctx: kind + ":" + id, label: "[" + label + "]"}
		return c, bus.ValidContext(c.ctx)
	}
	switch {
	case strings.HasPrefix(key, "merge:pr:"):
		n := strings.TrimPrefix(key, "merge:pr:")
		return mk("pr", n, "PR #"+n)
	case strings.HasPrefix(key, "ask:"):
		id, _, _ := strings.Cut(strings.TrimPrefix(key, "ask:"), ":")
		return mk("ask", id, "ask "+id)
	case strings.HasPrefix(key, "req:"):
		t := strings.TrimPrefix(key, "req:")
		return mk("board", t, "board: "+t)
	case strings.HasPrefix(key, planTabTask):
		t := strings.TrimPrefix(key, planTabTask)
		return mk("plan", t, "plan "+t)
	case strings.HasPrefix(key, "thr:"):
		id := strings.TrimPrefix(key, "thr:")
		return mk("thread", id, "thread "+id)
	case strings.HasPrefix(key, "gate:"):
		parts := strings.SplitN(key, ":", 3)
		if len(parts) == 3 {
			return mk("challenge", parts[2], "challenge "+parts[2])
		}
	}
	return contextChip{}, false
}

// groupDigits writes n with a space between each group of three digits:
// 58 912.
func groupDigits(n int) string {
	s := strconv.Itoa(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// composeCounter is the window's counter (§4.4): the line count, and the
// rune count against the limit only from 90 % of it, warn true then.
func composeCounter(text string, limit int) (string, bool) {
	lines := 0
	if text != "" {
		lines = strings.Count(text, "\n") + 1
	}
	s := groupDigits(lines) + " lines"
	if lines == 1 {
		s = "1 line"
	}
	n := utf8.RuneCountInString(text)
	if limit > 0 && n*10 >= limit*9 {
		return s + " " + GlyphNone + " " + groupDigits(n) + " / " + groupDigits(limit), true
	}
	return s, false
}
