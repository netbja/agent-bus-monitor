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
	run   []byte // the end of the current run of printed characters, in UTF-8
	ended bool   // a control followed run: the next character starts another
	rep   int    // the REP the byte just parsed ended, 0 when none
}

// repRunMax bounds the run kept, in bytes: longer than any grapheme cluster
// clients draw (a kiss with two skin tones is 35).
const repRunMax = 64

var can = []byte{0x18}

func (f *repFilter) init() {
	f.p = ansi.NewParser()
	f.p.SetHandler(ansi.Handler{
		Print:   f.print,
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
				f.run = f.run[:0]
			}
		},
	})
}

// print adds r to the run. An ASCII character starts one: x/vt never joins it
// to the cluster before it (its handlePrint). A run past repRunMax is cut to
// its last cluster; one longer than that alone keeps its start.
func (f *repFilter) print(r rune) {
	if f.ended || r < utf8.RuneSelf {
		f.run, f.ended = f.run[:0], false
	}
	f.run = utf8.AppendRune(f.run, r)
	if len(f.run) <= repRunMax {
		return
	}
	f.run = append(f.run[:0], lastCluster(f.run)...)
	if len(f.run) > repRunMax {
		f.run = f.run[:len(f.run)-utf8.RuneLen(r)]
	}
}

// expand gives write p with each REP expanded, at most most copies each (a
// screenful: more would only scroll, and move the cursor along its line).
//
// The output goes out as it is made, in pieces of at most writeChunk: one
// read of the holder's can ask for gigabytes. A piece never ends inside a
// copy: x/vt drops a mark cut from its base by the end of a write.
func (f *repFilter) expand(p []byte, most int, write func([]byte) error) error {
	if f.p == nil {
		f.init()
	}
	out := make([]byte, 0, min(len(p), writeChunk))
	add := func(b []byte) error {
		if len(out)+len(b) > writeChunk {
			if err := write(out); err != nil {
				return err
			}
			out = out[:0]
		}
		out = append(out, b...)
		return nil
	}
	for i := range p {
		f.p.Advance(p[i])
		if f.rep == 0 {
			if err := add(p[i : i+1]); err != nil {
				return err
			}
			continue
		}
		n, c := min(f.rep, most), lastCluster(f.run)
		f.rep = 0
		if err := add(can); err != nil {
			return err
		}
		for ; n > 0 && len(c) > 0; n-- {
			if err := add(c); err != nil {
				return err
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return write(out)
}

// lastCluster is the last grapheme cluster of run, empty when run is.
func lastCluster(run []byte) []byte {
	for len(run) > 0 {
		c, _ := ansi.FirstGraphemeCluster(run, ansi.GraphemeWidth)
		if len(c) == 0 || len(c) == len(run) {
			break
		}
		run = run[len(c):]
	}
	return run
}
