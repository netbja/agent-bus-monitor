package main

import (
	"bytes"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The attach bar (docs/superpowers/specs/2026-12-31-attach-bar-design.md):
// agentbus attach keeps the last row of the person's terminal and says there
// how to leave. The program is told it has one row less, and its output is
// rewritten where it would reach that row.

// Below this size there is no bar: the banner and the title say it (§4.5).
const (
	barMinRows = 10
	barMinCols = 30
)

func barFits(cols, rows int) bool { return rows >= barMinRows && cols >= barMinCols }

// barScreen is what one of the terminal's two screens holds: the program's
// scroll region, and whether its saved cursor is one it has yet to restore.
type barScreen struct {
	top, bot int
	saved    bool
}

// barSeqMax bounds a CSI kept while it is read; a longer one passes as it is.
const barSeqMax = 256

const (
	barGround = iota
	barEsc    // after ESC, and its intermediate bytes
	barCSI
	barStr    // inside an OSC, DCS, APC, PM or SOS: passed as it comes
	barStrEsc // ESC inside a string
	barLong   // a CSI past barSeqMax: passed to its final byte
)

// attachBar rewrites the program's output and draws the bar. An escape
// sequence is held until it is whole, so a drawing never lands inside one.
type attachBar struct {
	cols, rows int // the person's terminal; the program has rows-1
	text       string
	off        bool // too small a terminal: the output is only followed, and passes as it is

	// loose: hidden, the terminal still has the bar's margins, for they could
	// not be reset there. reset is where they can, in the output being read.
	loose bool
	reset string
	at    int

	state   int
	strKind byte // the string's kind (]: an OSC, which BEL ends too)
	seq     []byte
	sent    int // of seq, the bytes already on the terminal (show): no drawing until it ends
	utf8    int // continuation bytes still to come

	scr    [2]barScreen // the normal and the alternate screen
	alt    int          // the one shown
	origin bool         // DECOM: the program addresses rows from its region's top
	g0     string       // the character set the program put in G0 ("" the default)
	pixels bool         // ?1016: the mouse is told in pixels, not in rows
	due    bool         // the bar must be drawn at the next safe place

	resized bool // the size changed on the alternate screen: the normal one's cursor may be on the bar's row
}

func newAttachBar(cols, rows int, text string) *attachBar {
	b := &attachBar{text: text}
	b.resize(cols, rows)
	return b
}

// resize takes the terminal's new size. Terminals reset their margins then,
// so the program's region is the whole screen again.
func (b *attachBar) resize(cols, rows int) {
	b.cols, b.rows, b.due = cols, rows, true
	b.resized = b.resized || b.alt == 1
	for i := range b.scr {
		b.scr[i].top, b.scr[i].bot = 1, rows-1
	}
}

const barFree = "\x1b7\x1b[r\x1b8" // the margins reset, the cursor where it was

// hide takes the bar away, and its margins: here, or where the output next
// allows it, as a drawing would (never between a program's save of the
// cursor and its restore, nor inside a sequence or a character). A sequence
// held goes on.
func (b *attachBar) hide() []byte {
	b.off = true
	held := bytes.Clone(b.seq[min(b.sent, len(b.seq)):])
	b.sent = 0
	if b.safe() {
		return []byte(barFree)
	}
	b.loose = true
	if b.state == barEsc || b.state == barCSI {
		return held
	}
	return nil
}

// safe: what attach writes here breaks nothing of the program's.
func (b *attachBar) safe() bool {
	return b.state == barGround && b.utf8 == 0 && !b.screen().saved
}

// show brings it back. What came of an open sequence is already on the
// terminal: the rest of it follows as it is.
func (b *attachBar) show() {
	if b.off && (b.state == barEsc || b.state == barCSI) {
		b.sent = len(b.seq)
	}
	b.off, b.loose = false, false
}

// set changes what the bar says, to be drawn by the next draw or feed.
func (b *attachBar) set(text string) {
	if text != b.text {
		b.text, b.due = text, true
	}
}

func (b *attachBar) screen() *barScreen { return &b.scr[b.alt] }

func (b *attachBar) region() string {
	s := b.screen()
	return "\x1b[" + strconv.Itoa(s.top) + ";" + strconv.Itoa(s.bot) + "r"
}

// draw is the bar, when it is due and may be drawn here: outside a sequence
// and a character, and never between a program's save of the cursor and its
// restore, for the terminal has one place for both. Else nil: it stays due.
func (b *attachBar) draw() []byte {
	if b.off || !b.due || b.sent > 0 || b.utf8 > 0 || b.screen().saved || b.state == barStr || b.state == barStrEsc || b.state == barLong {
		return nil
	}
	b.due = false
	// one column short of the width: no line left waiting to wrap
	return b.onRow(b.region(), ansi.Truncate(b.text, b.cols-1, "…")+"\x1b[0m")
}

// onRow writes text on the bar's row, the row cleared first, and gives the
// cursor, the style, the character set and origin mode back.
func (b *attachBar) onRow(before, text string) []byte {
	var o strings.Builder
	o.WriteString("\x1b7" + before + "\x1b[?6l\x1b[" + strconv.Itoa(b.rows) + ";1H\x1b[0m")
	if b.g0 != "" {
		o.WriteString("\x1b(B")
	}
	o.WriteString("\x1b[2K" + text)
	if b.g0 != "" {
		o.WriteString("\x1b(" + b.g0)
	}
	if b.origin { // not every terminal's ESC 8 restores it
		o.WriteString("\x1b[?6h")
	}
	o.WriteString("\x1b8")
	return []byte(o.String())
}

// feed is the program's output as the person's terminal gets it, the bar
// drawn again where the program erased it.
func (b *attachBar) feed(p []byte) []byte {
	b.reset = ""
	out := b.follow(p)
	switch {
	case !b.off:
		return out
	case b.reset != "":
		return slices.Concat(p[:b.at], []byte(b.reset), p[b.at:])
	}
	return p
}

// free notes that the bar's margins can be reset after the i-th byte.
func (b *attachBar) free(i int, reset string) {
	b.loose, b.reset, b.at = false, reset, i+1
}

func (b *attachBar) follow(p []byte) []byte {
	out := make([]byte, 0, len(p)+64)
	pass := func() { // the held sequence as it is
		out = append(out, b.seq[b.sent:]...)
		b.seq, b.sent = b.seq[:0], 0
	}
	ended := func(read func()) { // the sequence is whole: read it, and pass what it became
		if b.sent == 0 {
			read()
			pass()
			return
		}
		rest := bytes.Clone(b.seq[b.sent:]) // begun on the terminal: too late to rewrite it
		read()
		out = append(out, rest...)
		b.seq, b.sent, b.due = b.seq[:0], 0, true // the margins with the bar, for it may have changed them
	}
	for i, c := range p {
		if b.loose && i > 0 && b.safe() {
			b.free(i-1, barFree)
		}
		if b.state != barGround && b.state != barStr && b.state != barStrEsc && (c == 0x18 || c == 0x1a) { // CAN, SUB: the sequence is given up
			b.seq = append(b.seq, c)
			pass()
			b.state = barGround
			continue
		}
		switch b.state {
		case barGround:
			if c == 0x1b {
				b.state, b.seq, b.utf8 = barEsc, append(b.seq[:0], c), 0
				continue
			}
			out = append(out, c)
			b.char(c)
		case barEsc:
			if c == 0x1b { // the first one stands alone
				pass()
				b.seq = append(b.seq, c)
				continue
			}
			b.seq = append(b.seq, c)
			switch {
			case len(b.seq) == 2 && c == '[':
				b.state = barCSI
			case len(b.seq) == 2 && strings.IndexByte("]P_^X", c) >= 0:
				b.state, b.strKind = barStr, c
				pass()
			case c >= 0x20 && c <= 0x2f && len(b.seq) < barSeqMax: // an intermediate byte: ESC ( waits for its B
			default:
				b.state = barGround
				ended(b.escape)
			}
		case barCSI:
			if c == 0x1b { // never ended: the terminal drops it too
				pass()
				b.state, b.seq = barEsc, append(b.seq, c)
				continue
			}
			b.seq = append(b.seq, c)
			switch {
			case c >= 0x40 && c <= 0x7e:
				b.state = barGround
				if b.loose {
					switch s := string(b.seq[2:]); {
					case s == "H": // the cursor goes where the reset puts it: no need to save it
						b.free(i, "\x1b[r")
					case c == 'r' && s[0] != '?': // the program's own margins
						b.loose = false
					}
				}
				ended(b.csi)
			case len(b.seq) >= barSeqMax:
				pass()
				b.state = barLong
			}
		case barLong:
			out = append(out, c)
			if c >= 0x40 && c <= 0x7e {
				b.state = barGround
			}
		case barStr:
			out = append(out, c)
			switch {
			case c == 0x1b:
				b.state = barStrEsc
			case c == 0x07 && b.strKind == ']', c == 0x18, c == 0x1a:
				b.state = barGround
			}
		case barStrEsc:
			out = append(out, c)
			switch c {
			case '\\':
				b.state = barGround
			case 0x1b:
			default:
				b.state = barStr
			}
		}
		if b.due && b.state == barGround {
			out = append(out, b.draw()...)
		}
	}
	if b.loose && len(p) > 0 && b.safe() {
		b.free(len(p)-1, barFree)
	}
	return append(out, b.draw()...)
}

// char follows the UTF-8 characters of the text.
func (b *attachBar) char(c byte) {
	switch {
	case c&0xc0 == 0x80:
		b.utf8 = max(b.utf8-1, 0)
	case c&0xe0 == 0xc0:
		b.utf8 = 1
	case c&0xf0 == 0xe0:
		b.utf8 = 2
	case c&0xf8 == 0xf0:
		b.utf8 = 3
	default:
		b.utf8 = 0
	}
}

// whole is the region of a screen no program has set one on.
func (b *attachBar) whole() barScreen { return barScreen{top: 1, bot: b.rows - 1} }

// escape reads the whole sequence in seq, ESC and no bracket.
func (b *attachBar) escape() {
	switch s := string(b.seq[1:]); {
	case s == "7":
		b.screen().saved = true
	case s == "8":
		b.screen().saved = false
	case s == "c": // RIS
		b.scr = [2]barScreen{b.whole(), b.whole()}
		b.alt, b.origin, b.g0, b.due, b.resized, b.pixels, b.loose = 0, false, "", true, false, false, false
	case s == "#8": // DECALN fills the screen
		b.due = true
	case strings.HasPrefix(s, "("):
		b.g0 = s[1:]
		if b.g0 == "B" {
			b.g0 = ""
		}
	}
}

// csi reads the whole CSI in seq, and rewrites it where it would reach the
// bar's row.
func (b *attachBar) csi() {
	body, final := b.seq[2:len(b.seq)-1], b.seq[len(b.seq)-1]
	if bytes.ContainsFunc(body, func(r rune) bool { return r < 0x20 }) {
		return // a control inside a sequence: the terminal's to read
	}
	params := string(body)
	last := b.rows - 1
	switch final {
	case 'r':
		n, ok := csiNumbers(params, 2)
		if !ok {
			return
		}
		top, bot := max(n[0], 1), n[1]
		if bot == 0 || bot > last {
			bot = last
		}
		if top >= bot { // no region: a terminal ignores it
			b.seq = b.seq[:0]
			return
		}
		b.screen().top, b.screen().bot = top, bot
		b.seq = append(b.seq[:0], b.region()...)
	case 'H', 'f', 'd':
		n, ok := csiNumbers(params, 2)
		if !ok || n[0] <= last {
			return
		}
		b.seq = append(b.seq[:0], "\x1b["+strconv.Itoa(last)...)
		if final != 'd' {
			b.seq = append(b.seq, ";"+strconv.Itoa(max(n[1], 1))...)
		}
		b.seq = append(b.seq, final)
	case 'J': // to the end, or all of it (3 is the history); ? leaves protected cells, and the bar is none
		switch strings.TrimPrefix(params, "?") {
		case "2": // some terminals keep the erased screen in their history: not the bar with it
			if !b.screen().saved {
				b.seq = append(b.onRow("", ""), b.seq...)
			}
			b.due = true
		case "", "0":
			b.due = true
		}
	case 's':
		if params == "" {
			b.screen().saved = true
		}
	case 'u':
		if params == "" {
			b.screen().saved = false
		}
	case 'p':
		if params == "!" { // DECSTR
			*b.screen() = b.whole()
			b.origin, b.g0, b.due = false, "", true
		}
	case 'h', 'l':
		if modes, ok := strings.CutPrefix(params, "?"); ok {
			for _, m := range strings.Split(modes, ";") {
				b.mode(m, final == 'h')
			}
		}
	}
}

func (b *attachBar) mode(m string, on bool) {
	switch m {
	case "6":
		b.origin = on
	case "1016":
		b.pixels = on
	case "1048":
		b.screen().saved = on
	case "3": // 80 or 132 columns: the screen is cleared
		*b.screen() = b.whole()
		b.due = true
	case "47", "1047", "1049":
		if !on && b.resized {
			// Up one row, then down one within the region: from the bar's row
			// that is the row above it, from any other the same row (but the
			// first, which gives the second). tmux resets the margins here.
			b.resized, b.alt = false, 0
			b.seq = append(b.seq, "\x1b7"+b.region()+"\x1b8\x1b[A\x1b[B"...)
		}
		if on && b.alt == 0 && !b.off && !b.screen().saved {
			// The terminal keeps the normal screen aside, and a change of size
			// could bring it back with this bar anywhere: not the bar with it.
			b.seq = append(b.onRow("", ""), b.seq...)
		}
		switch {
		case on && b.alt == 0:
			b.alt, b.scr[1] = 1, b.whole()
		case !on:
			b.alt = 0
		}
		b.due = true
	}
}

// csiNumbers reads up to n parameters; an absent one is 0. ok is false for
// anything but digits and ;.
func csiNumbers(params string, n int) ([]int, bool) {
	out := make([]int, n)
	for i, p := range strings.Split(params, ";") {
		if p == "" {
			continue
		}
		v := 0
		for _, c := range []byte(p) {
			if c < '0' || c > '9' {
				return nil, false
			}
			v = min(v*10+int(c-'0'), 1<<20)
		}
		if i < n {
			out[i] = v
		}
	}
	return out, true
}

// barState is what the bar says something about.
type barState struct {
	agent, prefix string
	warn          string // a prefix not verified for the client
	pending       bool   // the prefix is pressed
	held          int    // keys the holder holds, holding set
	holding       bool
}

// text is the bar's line (§5): the way out first, for the rest may be cut.
func (s barState) text() string {
	k := keyLabel(s.prefix)
	block := func(t string) string { return " \x1b[1;7m " + t + " \x1b[0m " }
	key := func(t string) string { return "\x1b[1m" + t + "\x1b[0m" }
	const sep = " \x1b[2m·\x1b[0m "
	keys := strconv.Itoa(s.held) + " keys held"
	switch {
	case s.pending && s.holding:
		return block(k+" …") + key("d") + " leave" + sep + key("r") + " send the " + keys + sep + key("x") + " drop them" + sep + "another key: back"
	case s.pending:
		return block(k+" …") + key("d") + " leave" + sep + key(k) + " send " + k + " to " + s.agent + sep + "another key: back"
	}
	leave := block(k+" then d") + "leave" + sep
	switch {
	case s.holding:
		return leave + keys + ": " + k + " r sends, " + k + " x drops"
	case s.warn != "":
		return leave + s.agent + sep + s.warn
	}
	return leave + "\x1b[2m" + s.agent + " · Ctrl-C goes to the agent\x1b[0m"
}
