package screen

import (
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// repFilter expands REP (CSI n b, "repeat the previous character") before
// x/vt, which records the previous character only when it is one byte long
// (handleGrapheme, v0.1.0 and v0.1.2): "─" CSI 9 b repeated the last ASCII
// letter written before the rule, or nothing. Claude Code 2.1.352 to 2.1.354
// asks at start-up whether the terminal repeats, by the cursor's move alone,
// which x/vt passes; it then draws its rules so, "─ggggg", and its ready
// signature (a rule above ❯) no longer matched: the agent read unknown.
//
// It follows the stream with its own parser, in any chunking. The sequence's
// bytes before its final reach x/vt as they come; in place of the final goes
// CAN, which aborts the sequence there, then the copies.
type repFilter struct {
	p     *ansi.Parser
	last  []rune // the end of the current run of printed characters
	ended bool   // a control followed last: the next character starts a run
	rep   int    // the REP the byte just parsed ended, 0 when none
}

// repRunMax bounds the run kept: longer than any grapheme cluster clients
// draw.
const repRunMax = 32

const can = 0x18

func (f *repFilter) init() {
	f.p = ansi.NewParser()
	f.p.SetHandler(ansi.Handler{
		Print: func(r rune) {
			if f.ended {
				f.last, f.ended = f.last[:0], false
			}
			if len(f.last) == repRunMax {
				f.last = f.last[:copy(f.last, f.last[1:])]
			}
			f.last = append(f.last, r)
		},
		Execute: func(byte) { f.ended = true },
		HandleCsi: func(cmd ansi.Cmd, params ansi.Params) {
			f.ended = true
			if cmd.Final() == 'b' && cmd.Prefix() == 0 && cmd.Intermediate() == 0 {
				n, _, _ := params.Param(0, 1)
				f.rep = max(n, 1)
			}
		},
		HandleEsc: func(cmd ansi.Cmd) {
			f.ended = true
			if cmd.Final() == 'c' && cmd.Intermediate() == 0 { // RIS: nothing to repeat
				f.last = f.last[:0]
			}
		},
	})
}

// filter is p with each REP expanded, at most most copies each: a screenful,
// past which copies only scroll.
func (f *repFilter) filter(p []byte, most int) []byte {
	if f.p == nil {
		f.init()
	}
	out := make([]byte, 0, len(p))
	for _, b := range p {
		f.p.Advance(b)
		if f.rep == 0 {
			out = append(out, b)
			continue
		}
		n := min(f.rep, most)
		f.rep = 0
		out = append(out, can)
		c := f.cluster()
		for ; n > 0 && len(c) > 0; n-- {
			out = append(out, c...)
		}
	}
	return out
}

// cluster is the last character printed, a whole grapheme cluster, in UTF-8;
// empty when nothing was.
func (f *repFilter) cluster() []byte {
	var run []byte
	for _, r := range f.last {
		run = utf8.AppendRune(run, r)
	}
	for len(run) > 0 {
		c, _ := ansi.FirstGraphemeCluster(run, ansi.GraphemeWidth)
		if len(c) == 0 || len(c) == len(run) {
			break
		}
		run = run[len(c):]
	}
	return run
}
