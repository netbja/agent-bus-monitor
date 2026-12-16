package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// cluster is one visit of lineClusters: its text, width and owning segment.
type cluster struct {
	text  string
	width int
	seg   Seg
}

func clustersOf(walk func(Line, func(string, int, Seg) bool), l Line) []cluster {
	var out []cluster
	walk(l, func(text string, width int, seg Seg) bool {
		out = append(out, cluster{text, width, seg})
		return true
	})
	return out
}

// segmentations cuts s into Lines several ways (one segment, every byte its
// own, cuts at a stride with empty segments between) so a cluster's owning
// segment is checked across boundaries, not only on a single segment.
func segmentations(s string) []Line {
	out := []Line{{{Text: s, Role: RoleText}}}
	var each Line
	for i := 0; i < len(s); i++ {
		each = append(each, Seg{Text: s[i : i+1], Role: Role(i % 3), Bold: i%2 == 0})
	}
	out = append(out, each)
	for _, stride := range []int{2, 5, 7} {
		var l Line
		for i := 0; i < len(s); i += stride {
			end := min(i+stride, len(s))
			l = append(l, Seg{Text: s[i:end], Role: Role(i % 4)}, Seg{Role: RoleLine})
		}
		out = append(out, l)
	}
	return out
}

// compose-input-latency C: lineClusters, ASCII path or not, visits exactly
// what uniseg's segmentation visits, over every golden line and generated
// lines (every printable byte, controls, CR LF, combining marks).
func TestLineClustersEqualUniseg(t *testing.T) {
	var lines []string
	seen := map[string]bool{}
	files, err := filepath.Glob("testdata/golden/*")
	if err != nil || len(files) == 0 {
		t.Fatalf("no golden files: %v", err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range strings.Split(ansi.Strip(string(b)), "\n") {
			// The row, and each of its printable-ASCII runs: the text
			// between a frame's glyphs, what the ASCII path draws.
			for _, r := range append([]string{s}, asciiRuns(s)...) {
				if !seen[r] {
					seen[r] = true
					lines = append(lines, r)
				}
			}
		}
	}
	var printable strings.Builder
	for c := byte(0x20); c <= 0x7e; c++ {
		printable.WriteByte(c)
	}
	seed := uint32(7)
	for n := 0; n < 200; n++ {
		var b strings.Builder
		for i := 0; i < int(seed%90); i++ {
			seed = seed*1664525 + 1013904223
			b.WriteByte(byte(0x20 + seed>>24%95))
		}
		lines = append(lines, b.String())
	}
	lines = append(lines, "", printable.String(), "a\tb", "a\r\nb", "x\x7fy", "\x1b[0m",
		"été", "ok ✓ done", "\U0001F468‍\U0001F469 hi", "abc̀")

	ascii := 0
	for _, s := range lines {
		if s != "" && isPrintableASCII(s) {
			ascii++
		}
		for _, l := range segmentations(s) {
			want := clustersOf(unisegClusters, l)
			if got := clustersOf(lineClusters, l); !reflect.DeepEqual(got, want) {
				t.Fatalf("lineClusters(%q) in %d segments:\n got %v\nwant %v", s, len(l), got, want)
			}
		}
	}
	if ascii < 2000 {
		t.Fatalf("only %d printable-ASCII lines checked: the goldens no longer feed the ASCII path", ascii)
	}
}

func asciiRuns(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r < 0x20 || r > 0x7e })
}

func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// The ASCII path segments nothing: no join of the line, no uniseg state.
func TestLineClustersASCIINoAlloc(t *testing.T) {
	l := Line{{Text: "agent-bus-monitor   ", Role: RoleText}, {Text: "coder2 working 12s", Role: RoleLine, Bold: true}}
	n := 0
	visit := func(string, int, Seg) bool { n++; return true }
	if a := testing.AllocsPerRun(100, func() { lineClusters(l, visit) }); a != 0 {
		t.Fatalf("lineClusters on a printable-ASCII line allocates %v times, want 0", a)
	}
	if n == 0 {
		t.Fatal("lineClusters visited nothing")
	}
}

// A visit that returns false stops the walk on the ASCII path too.
func TestLineClustersASCIIStops(t *testing.T) {
	var got []string
	lineClusters(Line{{Text: "ab"}, {Text: "cd"}}, func(s string, _ int, _ Seg) bool {
		got = append(got, s)
		return len(got) < 3
	})
	if strings.Join(got, "") != "abc" {
		t.Fatalf("visited %q, want a b c then stop", got)
	}
}
