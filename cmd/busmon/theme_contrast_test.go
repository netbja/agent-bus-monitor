package main

import (
	"math"
	"strings"
	"testing"
)

// luminance is a colour's relative luminance (WCAG 2).
func luminance(c Color) float64 {
	r, g, b := c.RGB()
	lin := func(v int32) float64 {
		x := float64(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

// contrast is the WCAG contrast ratio of two colours, 1 to 21.
func contrast(a, b Color) float64 {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

// minContrast is the contrast rule: the body text roles read as body text
// (4.5:1), every other role but the frame line as large text or a mark (3:1).
func minContrast(r Role) float64 {
	switch r {
	case RoleText, RoleMuted:
		return 4.5
	case RoleLine:
		return 1 // a frame line, not something to read
	}
	return 3
}

// A theme forced to light on a dark terminal: light's dark text on the
// terminal's own dark background was unreadable (the person's screenshot,
// 2026-11-18). The light palette paints its background on every cell, so its
// text has the background it was chosen for whatever the terminal's.
func TestLightThemePaintsItsBackground(t *testing.T) {
	lt, err := ResolveTheme("light", "", "", false, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	white := getColor("#ffffff")
	for r := RoleText; r < roleCount; r++ {
		if _, bg, _ := lt.Style(r).Decompose(); bg != white {
			t.Errorf("light Style(%d) background %v, want the painted %v", r, bg, white)
		}
		if _, bg, _ := lt.FrameBorder(r, false).Decompose(); bg != white {
			t.Errorf("light FrameBorder(%d) background %v, want %v", r, bg, white)
		}
	}
	// A blank screen is painted too: every cell, not only the text.
	g := newGrid(4, 2)
	if out := g.render(newPainter(lt)); strings.Count(out, "48;2;255;255;255") != 2 {
		t.Errorf("a blank light grid paints each row's background: %q", out)
	}
}

// The dark palette keeps the terminal's own background (its transparency and
// colour); only light paints, and the 16-colour and no-colour palettes never.
func TestOnlyLightPaintsTheBackground(t *testing.T) {
	cases := []struct {
		name    string
		colors  int
		noColor bool
	}{{"dark", 1 << 24, false}, {"light", 256, false}, {"light", 1 << 24, true}}
	for _, c := range cases {
		th, err := ResolveTheme(c.name, "", "", c.noColor, c.colors)
		if err != nil {
			t.Fatal(err)
		}
		for r := RoleText; r < roleCount; r++ {
			if _, bg, _ := th.Style(r).Decompose(); bg != colorDefault {
				t.Errorf("%s colors=%d noColor=%v: Style(%d) background %v, want the terminal's", c.name, c.colors, c.noColor, r, bg)
			}
		}
	}
}

// Every role keeps the rule's contrast against the background it is drawn
// on: light's painted white, and for dark the background its palette was
// chosen for (the dark pill's text colour), in true colour.
func TestThemeContrast(t *testing.T) {
	for _, c := range []struct{ name, bg string }{{"dark", "#0D1117"}, {"light", "#FFFFFF"}} {
		th, err := ResolveTheme(c.name, "", "", false, 1<<24)
		if err != nil {
			t.Fatal(err)
		}
		bg := getColor(c.bg)
		for r := RoleText; r < roleCount; r++ {
			fg, _, _ := th.Style(r).Decompose()
			if got := contrast(fg, bg); got < minContrast(r) {
				t.Errorf("%s: role %d (%s) on %s: contrast %.2f, want at least %.1f", c.name, r, th.tags[r], c.bg, got, minContrast(r))
			}
		}
		// The selected row and an inactive tab bring their own background.
		fg, sel, _ := th.Selected(RoleText).Decompose()
		if got := contrast(fg, sel); got < 4.5 {
			t.Errorf("%s: text on the selection: contrast %.2f, want 4.5", c.name, got)
		}
		fg, off, _ := th.TabOff().Decompose()
		if got := contrast(fg, off); got < 4.5 {
			t.Errorf("%s: an inactive tab: contrast %.2f, want 4.5", c.name, got)
		}
	}
}

// chat-ui-v2-plan C2 (T§3, T§11, Q2 A): the person's block and the composer,
// one pair of backgrounds, each a true-colour shade every text and alert
// role keeps its contrast on (the providers' colours are never drawn on
// them: an agent's block has none). Neither waits on display.animations:
// the style alone carries it.
func TestChatBlockBackgrounds(t *testing.T) {
	for _, c := range []struct{ name, person, composer, code string }{{"dark", "#23456B", "#1D2128", "#1B2230"}, {"light", "#E6EFFA", "#F3F4F6", "#EEF1F5"}} {
		th, err := ResolveTheme(c.name, "", "", false, 1<<24)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range []struct {
			block Block
			want  string
		}{{BlockPerson, c.person}, {BlockComposer, c.composer}, {BlockCode, c.code}} {
			want := getColor(strings.ToLower(b.want))
			for r := RoleText; r < RoleProvAnthropic; r++ {
				fg, bg, _ := th.termStyle(cellStyle{Role: r, Block: b.block}).Decompose()
				if bg != want {
					t.Fatalf("%s: block %d role %d background %v, want %s", c.name, b.block, r, bg, b.want)
				}
				if got := contrast(fg, bg); got < minContrast(r) {
					t.Errorf("%s: role %d (%s) on %s: contrast %.2f, want %.1f", c.name, r, th.tags[r], b.want, got, minContrast(r))
				}
			}
		}
		if c.person == c.composer {
			t.Errorf("%s: the pair is one colour", c.name)
		}
	}
	// 16 colours and no colour: no shade to draw, the bar alone marks the block.
	for _, p := range []struct {
		colors  int
		noColor bool
	}{{256, false}, {1 << 24, true}} {
		th, _ := ResolveTheme("dark", "", "", p.noColor, p.colors)
		for _, b := range []Block{BlockPerson, BlockComposer, BlockCode} {
			if _, bg, _ := th.termStyle(cellStyle{Role: RoleText, Block: b}).Decompose(); bg != colorDefault {
				t.Errorf("colors=%d noColor=%v: block %d background %v, want the terminal's", p.colors, p.noColor, b, bg)
			}
		}
	}
}

// board-v3-plan §2.3 (Q2 A): a selected row stays readable. Every role's
// text on the selection colour keeps the contrast rule, on the two true-colour
// palettes (16 colours and no colour reverse the row instead).
func TestThemeContrastOnTheSelection(t *testing.T) {
	for _, name := range []string{"dark", "light"} {
		th, err := ResolveTheme(name, "", "", false, 1<<24)
		if err != nil {
			t.Fatal(err)
		}
		for r := RoleText; r < roleCount; r++ {
			fg, sel, _ := th.Selected(r).Decompose()
			if sel != th.selection {
				t.Fatalf("%s: Selected(%d) background %v, want the selection %v", name, r, sel, th.selection)
			}
			if got := contrast(fg, sel); got < minContrast(r) {
				t.Errorf("%s: role %d (%s) on the selection: contrast %.2f, want at least %.1f", name, r, th.tags[r], got, minContrast(r))
			}
		}
	}
}

// board-v3-plan §2.3 (Q2 A): the brief's dark values (B§ global) are the dark
// palette's roles; OK and Text were already equal. Plan turns violet, and
// Review drawn inside Plan takes the blue-violet #9DA7F5.
func TestBoardV3DarkValues(t *testing.T) {
	th, err := ResolveTheme("dark", "", "", false, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		role Role
		want string
	}{
		{RoleText, "#e6edf3"}, {RoleOK, "#7ee2a8"},
		{RoleAccent, "#61afef"}, {RoleAttention, "#e5c07b"}, {RoleError, "#e06c75"},
		{RoleMuted, "#929aa5"}, {RoleLine, "#46505e"},
		{RolePlan, "#a78bfa"}, {RolePlanReview, "#9da7f5"},
	} {
		if got := th.tags[c.role]; got != c.want {
			t.Errorf("dark role %d = %s, want %s", c.role, got, c.want)
		}
	}
}

// board-v3-plan §2.3 (Q2 A): Review inside Plan never takes Plan's own colour,
// on any palette with colour: a review row inside the violet frame stays
// apart from it.
func TestPlanReviewIsNotPlan(t *testing.T) {
	for _, c := range []struct {
		name   string
		colors int
	}{{"dark", 1 << 24}, {"light", 1 << 24}, {"dark", 16}, {"light", 16}} {
		th, err := ResolveTheme(c.name, "", "", false, c.colors)
		if err != nil {
			t.Fatal(err)
		}
		if a, b := th.tags[RolePlanReview], th.tags[RolePlan]; a == b {
			t.Errorf("%s/%d: Review in Plan is Plan's own %s", c.name, c.colors, a)
		}
	}
}

// chat-v3-plan §6: the person's block keeps the approved #23456B; muted and
// dim, which fail on it, get their own foreground there, and only there:
// not on the composer, not for another role, not on light.
func TestChatPersonBlockForegrounds(t *testing.T) {
	dark, _ := ResolveTheme("dark", "", "", false, 1<<24)
	for _, c := range []struct {
		role  Role
		block Block
		want  string
	}{
		{RoleMuted, BlockPerson, "#b4bcc6"},
		{RoleDim, BlockPerson, "#8f99a5"},
		{RoleText, BlockPerson, "#e6edf3"},
		{RoleMuted, BlockComposer, "#929aa5"},
		{RoleDim, BlockComposer, "#717b87"},
		{RoleMuted, BlockNone, "#929aa5"},
	} {
		fg, _, _ := dark.termStyle(cellStyle{Role: c.role, Block: c.block}).Decompose()
		if fg != getColor(c.want) {
			t.Errorf("dark: role %d on block %d: foreground %v, want %s", c.role, c.block, fg, c.want)
		}
	}
	light, _ := ResolveTheme("light", "", "", false, 1<<24)
	for _, r := range []Role{RoleMuted, RoleDim} {
		on, _, _ := light.termStyle(cellStyle{Role: r, Block: BlockPerson}).Decompose()
		off, _, _ := light.termStyle(cellStyle{Role: r}).Decompose()
		if on != off {
			t.Errorf("light: role %d changes on the person's block: %v, want %v", r, on, off)
		}
	}
}

// chat-v3-plan §6: three new roles, each with a dark, a light and a
// 16-colour value, inside the range TestChatBlockBackgrounds checks. Ask has
// Plan's violet but is its own role, so the Plan can move alone.
func TestChatRoles(t *testing.T) {
	want := map[Role][3]string{
		RoleChatReport: {"#74dce8", "#0e7490", "aqua"},
		RoleChatAsk:    {"#a78bfa", "#7c3aed", "purple"},
		RoleChatMerge:  {"#f0a35e", "#c2410c", "yellow"},
	}
	for r, w := range want {
		if r >= RoleProvAnthropic {
			t.Errorf("role %d is past the block contrast loop's range", r)
		}
		for i, tc := range []struct {
			name   string
			colors int
		}{{"dark", 1 << 24}, {"light", 1 << 24}, {"dark", 256}} {
			th, _ := ResolveTheme(tc.name, "", "", false, tc.colors)
			if th.tags[r] != w[i] {
				t.Errorf("role %d, %s at %d colours: %q, want %q", r, tc.name, tc.colors, th.tags[r], w[i])
			}
		}
	}
	if RoleChatAsk == RolePlan {
		t.Error("the ask shares the Plan's role")
	}
}
