package codeintel

// Positions (code-intel §3.1): the relay's line and column count from 1, the
// column in Unicode code points, what an agent sees in a file; the server's
// count from 0, the character in UTF-16 units (gopls v0.24.0 negotiates no
// other encoding). Both ways go through the line's text on disk.

import (
	"fmt"
	"os"
	"unicode/utf8"
)

// pos is an LSP position: 0-based line, UTF-16 character.
type pos struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// span is an LSP range.
type span struct {
	Start pos `json:"start"`
	End   pos `json:"end"`
}

// text is one file's content split into lines as LSP splits them: at
// "\n", "\r\n" or "\r". starts[i] is line i's byte offset; a text ending in
// a line break has an empty last line.
type text struct {
	data   []byte
	starts []int
	ends   []int // line i's end, its break excluded
}

func newText(data []byte) text {
	t := text{data: data, starts: []int{0}}
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '\n':
			t.ends = append(t.ends, i)
			t.starts = append(t.starts, i+1)
		case '\r':
			t.ends = append(t.ends, i)
			if i+1 < len(data) && data[i+1] == '\n' {
				i++
			}
			t.starts = append(t.starts, i+1)
		}
	}
	t.ends = append(t.ends, len(data))
	return t
}

// readText reads path as UTF-8 text; any other content is refused.
func readText(path string) (text, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return text{}, refusal(fmt.Sprintf("code-intel: %s unreadable: %v", path, err))
	}
	if !utf8.Valid(b) {
		return text{}, refusal(fmt.Sprintf("code-intel: %s is not UTF-8", path))
	}
	return newText(b), nil
}

func (t text) lines() int { return len(t.starts) }

func (t text) line(i int) []byte { return t.data[t.starts[i]:t.ends[i]] }

// toLSP is line and column, from 1, as the server's position; a line past
// the file's end or a column past the line's end is refused (the end of the
// line itself is a position).
func (t text) toLSP(line, column int) (pos, error) {
	if line < 1 || line > t.lines() {
		return pos{}, refusal(fmt.Sprintf("the file has %d lines", t.lines()))
	}
	l := t.line(line - 1)
	n := utf8.RuneCount(l)
	if column < 1 || column > n+1 {
		return pos{}, refusal(fmt.Sprintf("line %d has %d characters", line, n))
	}
	u := 0
	for _, r := range string(l) {
		if column == 1 {
			break
		}
		u += utf16Len(r)
		column--
	}
	return pos{Line: line - 1, Character: u}, nil
}

// fromLSP is the server's position as line and column from 1; a position
// past the text is clamped to its end, one inside a surrogate pair to the
// pair's start.
func (t text) fromLSP(p pos) (line, column int) {
	if p.Line < 0 {
		return 1, 1
	}
	if p.Line >= t.lines() {
		last := t.lines() - 1
		return last + 1, utf8.RuneCount(t.line(last)) + 1
	}
	col, u := 1, 0
	for _, r := range string(t.line(p.Line)) {
		if u+utf16Len(r) > p.Character {
			break
		}
		u += utf16Len(r)
		col++
	}
	return p.Line + 1, col
}

// offset is p's byte offset in the text, or false when p lies outside it:
// past the last line, or past its line's end, or inside a surrogate pair.
func (t text) offset(p pos) (int, bool) {
	if p.Line < 0 || p.Line >= t.lines() || p.Character < 0 {
		return 0, false
	}
	l := t.line(p.Line)
	u := 0
	for i, r := range string(l) {
		if u == p.Character {
			return t.starts[p.Line] + i, true
		}
		u += utf16Len(r)
		if u > p.Character {
			return 0, false
		}
	}
	if u == p.Character {
		return t.ends[p.Line], true
	}
	return 0, false
}

func utf16Len(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}
