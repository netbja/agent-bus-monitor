package busmon

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"
	"unicode"
)

// cc3 (2027-01-02-code-of-card-design.md §6): the code read at ease.

// easeWorld has one Go file with a comment, a text, a number and a keyword in
// lines added, removed, changed in one word and left as they are.
func easeWorld(t *testing.T) *codeWorld {
	w := newCodeWorld(t, "cc3")
	body := func(n int, word, last string) string {
		b := "package a\n\n// Sum adds the numbers of a list.\nfunc Sum(list []int) int {\n\ttotal := " + fmt.Sprint(n) + " // where it starts\n\tname := \"" + word + "\"\n\treturn total + len(name)\n}\n"
		for i := range 60 {
			b += fmt.Sprintf("var Far%02d = %d\n", i, i)
		}
		return b + last
	}
	w.g.put("a.go", body(1, "first", "// the old end\nvar End = \"old\"\n"))
	w.first = w.g.commit("the file")
	w.toOrigin(w.first)
	h := w.change("coder/ease",
		"a.go", body(2, "second", "// the new end\nvar End = \"new\"\nfunc Last() bool { return true }\n"),
		"b.go", "package a\n\nvar B = 1\n",
		"big.go", "package a\n"+strings.Repeat("var _ = \"a line of a file that is over the limit of the colours\"\n", 4400)) // over 256 KiB
	w.inReview("ease", "coder", h, nil)
	return w
}

// inks are the colours of the letters of the text, by what is written there.
func inks(t *testing.T, s *Screen, needle string) string {
	t.Helper()
	x, y := cellOf(t, s, needle)
	return hexOf(s.Fg(x, y))
}

// TestCc3Colours: a keyword, a text, a number and a comment have four colours, in
// a changed line too, and a file over the limit has none (§6).
func TestCc3Colours(t *testing.T) {
	w := easeWorld(t)
	s := w.Launch(160, 50)
	openCode(t, s, "ease")
	s.Press("]") // big.go is the biggest: the first
	s.Until(5*time.Second, "a.go", func() bool { return strings.Contains(right(s), "func Sum") })
	s.WaitFor(3*time.Second, func(string) bool { return inks(t, s, "func Sum") != inks(t, s, "Sum(list") })
	for _, c := range [][2]string{{"func Sum", "list []int"}, {`"second"`, "name := "}, {"// where it starts", "total := 2"}, {"// Sum adds", "Sum(list"}} {
		if a, b := inks(t, s, c[0]), inks(t, s, c[1]); a == b {
			t.Errorf("%q and %q have one colour, %s", c[0], c[1], a)
		}
	}
	if a, b := inks(t, s, "func Sum"), inks(t, s, `"second"`); a == b {
		t.Errorf("a keyword and a text have one colour, %s", a)
	}
	s.Press("[")
	s.Until(5*time.Second, "big.go", func() bool { return strings.Contains(right(s), "var _ = ") })
	s.Settle(time.Second, 4*time.Second)
	if a, b := inks(t, s, "var _"), inks(t, s, `"a line of`); a != b {
		t.Errorf("a file over 256 KiB has colours, %s and %s", a, b)
	}
}

// TestCc3EveryLetterIsRead: each letter of the page is at 4.5:1 at least on what
// is behind it, in both themes, in each view (§6).
func TestCc3EveryLetterIsRead(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			w := easeWorld(t)
			w.Set("display.theme", `"`+theme+`"`)
			s := w.Launch(170, 50)
			openCode(t, s, "ease")
			s.Press("]")
			s.Until(5*time.Second, "a.go", func() bool { return strings.Contains(right(s), "func Sum") })
			for _, view := range []string{"", "s", "s", "d"} {
				if view != "" {
					s.Press(view)
				}
				s.Settle(time.Second, 4*time.Second)
				seen, bad := 0, map[string]string{}
				for y := 3; y < s.rows-1; y++ {
					for x := 0; x < s.cols; x++ {
						c := s.Cell(x, y)
						if c == nil || c.Content == "" {
							continue
						}
						if r := []rune(c.Content)[0]; !unicode.IsLetter(r) && !unicode.IsDigit(r) {
							continue
						}
						fg, bg := s.Fg(x, y), s.Bg(x, y)
						if fg == nil {
							t.Fatalf("%q at %d,%d has no colour of its own", c.Content, x, y)
						}
						if bg == nil { // the terminal's own, which the dark theme leaves: One Dark's, as in TestDrAProgressBarStandsStill
							bg = color.RGBA{0x28, 0x2c, 0x34, 0xff}
						}
						seen++
						a, b := lightness(fg), lightness(bg)
						if (max(a, b)+0.05)/(min(a, b)+0.05) < 4.5 {
							bad[hexOf(fg)+" on "+hexOf(bg)] = strings.TrimSpace(s.Line(y))
						}
					}
				}
				if seen < 300 {
					t.Fatalf("setup: %d letters looked at", seen)
				}
				for c, l := range bad {
					t.Errorf("view %q: %s is under 4.5:1, in %q", view, c, l)
				}
			}
		})
	}
}

// TestCc3TheWholeFile: d gives the file, its new lines marked and the removed ones
// left out, and d again its changes (§6).
func TestCc3TheWholeFile(t *testing.T) {
	w := easeWorld(t)
	s := w.Launch(160, 90)
	openCode(t, s, "ease")
	s.Press("]")
	s.Until(5*time.Second, "a.go's changes", func() bool {
		return strings.Contains(right(s), `"first"`) && !strings.Contains(right(s), "Far30")
	})
	s.Press("d")
	s.Until(5*time.Second, "d gives the whole file", func() bool {
		return strings.Contains(right(s), "Far30") && strings.Contains(right(s), "Last()") && !strings.Contains(right(s), `"first"`)
	})
	x, y := cellOf(t, s, "name := ")
	x2, y2 := cellOf(t, s, "var Far30")
	if hexOf(s.Bg(x, y)) == hexOf(s.Bg(x2, y2)) || !greenish(s.Bg(x, y)) {
		t.Errorf("a new line is on %s and another on %s: want it marked", hexOf(s.Bg(x, y)), hexOf(s.Bg(x2, y2)))
	}
	s.Press("d")
	s.Until(5*time.Second, "d gives the changes back", func() bool {
		return strings.Contains(right(s), `"first"`) && !strings.Contains(right(s), "Far30")
	})
}

// TestCc3SideBySide: from 160 columns s puts the old beside the new; under, it
// says what it needs (§6).
func TestCc3SideBySide(t *testing.T) {
	w := easeWorld(t)
	for _, cols := range []int{160, 159} {
		s := w.Launch(cols, 50)
		openCode(t, s, "ease")
		s.Press("]")
		s.Until(5*time.Second, "a.go", func() bool { return strings.Contains(right(s), `"second"`) })
		beside := func() bool {
			_, y := cellOf(t, s, `"first"`)
			return strings.Contains(s.Line(y), `"second"`) && strings.Index(s.Line(y), `"first"`) < strings.Index(s.Line(y), `"second"`)
		}
		if beside() {
			t.Fatal("setup: side by side from the start")
		}
		s.Press("s")
		if cols == 160 {
			s.Until(5*time.Second, "s puts them side by side", beside)
			s.Press("s")
			s.Until(5*time.Second, "s again, one under the other", func() bool { return !beside() })
		} else {
			s.Until(5*time.Second, "s says what it needs", func() bool { return strings.Contains(s.Text(), "side by side needs 160 columns") })
			if beside() {
				t.Error("side by side at 159 columns")
			}
		}
		s.close()
	}
}

// TestCc3Search: f goes to the words typed in the file, then to the next ones, and
// its keys are text while it is open (§6).
func TestCc3Search(t *testing.T) {
	w := easeWorld(t)
	s := w.Launch(160, 24)
	openCode(t, s, "ease")
	s.Press("]")
	s.Until(5*time.Second, "a.go", func() bool { return strings.Contains(right(s), "func Sum") })
	s.Press("d")
	s.Press("f")
	for _, k := range "Far3" {
		s.Press(string(k))
	}
	s.Press(KeyEnter)
	s.Until(5*time.Second, "f finds Far3", func() bool { return strings.Contains(right(s), "var Far30") })
	s.Press("f")
	for _, k := range "End" {
		s.Press(string(k))
	}
	s.Press(KeyEnter)
	s.Until(5*time.Second, "f finds End", func() bool { return strings.Contains(right(s), "var End") })
	s.Press("f")
	for _, k := range "nowhere" { // n, d, s, F's letters: text here
		s.Press(string(k))
	}
	s.Press(KeyEnter)
	s.Until(5*time.Second, "f says that there is none", func() bool { return strings.Contains(s.Text(), "no match") })
	if !strings.Contains(right(s), "var End") {
		t.Errorf("a search with no match moved the text:\n%s", right(s))
	}
}

// TestCc3NoColour: with NO_COLOR the signs alone say the change, and no cell has a
// colour (§6).
func TestCc3NoColour(t *testing.T) {
	w := easeWorld(t)
	w.Extra = append(w.Extra, "NO_COLOR=1")
	s := w.Launch(160, 50)
	openCode(t, s, "ease")
	s.Press("]")
	s.Until(5*time.Second, "a.go", func() bool { return strings.Contains(right(s), `"second"`) })
	for needle, sign := range map[string]string{`"first"`: "−", `"second"`: "+"} {
		_, y := cellOf(t, s, needle)
		_, r, _ := strings.Cut(s.Line(y), "│")
		if !strings.Contains(r[:strings.Index(r, needle)], sign) {
			t.Errorf("the line of %s has no %s: %q", needle, sign, r)
		}
	}
	for y := range s.rows {
		for x := range s.cols {
			if s.Fg(x, y) != nil || s.Bg(x, y) != nil {
				t.Fatalf("the cell %d,%d has a colour", x, y)
			}
		}
	}
}
