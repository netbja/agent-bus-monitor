package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestGlyphsAreSingleCell(t *testing.T) {
	if len(UIGlyphs) != 80 { // GlyphMinus (merge-box §4.2, the lines deleted); GlyphUpdate (drain-line §4, the row of the agents' update); GlyphCardFocus and GlyphOpened (redesign build plan §6.1, the agents' line); GlyphLight and GlyphDark (ui-theme-toggle, the header's switch); GlyphProgFull and GlyphProgEmpty (board-plan-chat-r3 D§PR5, the progress bar); GlyphStale (board-plan-chat-r3 §1.1, the stale card); GlyphMove and GlyphCapsuleL removed with the strip and the shuttle (board-plan-chat-r3 §1.3); GlyphUnread (unread-envelope, the unread mark is an envelope); the chat's working mark is the agents' LED, GlyphWorking, already listed (chat-led-spinner-2); GlyphChatPrompt (chat-ui-v2-plan C4, the composer's ❯); GlyphChipCard (board-plan-refinements §7, the chat's card chip); GlyphCopyright (busmon-about-modal, About's licence line); GlyphShadeDark and GlyphShadeMid (board-plan-refinements §6.1, the Plan bars); GlyphMove, GlyphChallenge, GlyphCapsuleL (board-plan-refinements §8, the motion); GlyphSvcBus, GlyphSvcHealth, GlyphSvcDispatch, GlyphSvcMissions (busmon-kanban §7.1); GlyphGear gone (agents-footer-dots: a dot per service); GlyphEnDash (plan-lifecycle §B5), GlyphSmallDot and GlyphSquare (plan-lifecycle §B7, the timeline), GlyphCross (code-intel §8, and the timeline's reject), GlyphTreeMid and GlyphTreeLast (plan-lifecycle §B2.2, the chains), GlyphGear (agents-services-footer), GlyphSources (status-summary §5.3), GlyphPause (views-redesign §4.2), GlyphClock and GlyphAtLeast (background-work-visible step 3), GlyphWarn (views-redesign §3), GlyphThinBar and GlyphThinMark joined (usage-bars), GlyphChoiceL and GlyphSet (settings-panels), GlyphUpperHalf (about-design), GlyphOpenHere (projects-admin), GlyphIdea (requests-plan-redesign)
		t.Fatal(len(UIGlyphs))
	}
	seen := map[string]bool{}
	for _, g := range UIGlyphs {
		if Width(g) != 1 || seen[g] {
			t.Errorf("invalid glyph %q", g)
		}
		seen[g] = true
	}
}

// Every literal busmon draws may hold ASCII and the closed UI glyph set only
// (spec §5.1): a glyph outside it could be two cells wide, or turn into an
// emoji, and push a frame's right border out of its column.
func TestNoStrayNonASCIILiterals(t *testing.T) {
	allowed := map[rune]bool{}
	for _, g := range append(append([]string{}, UIGlyphs...), IconGlyphs...) { // busmon-icons: the icons join the closed set
		for _, r := range g {
			allowed[r] = true
		}
	}
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if p == "theme.go" || strings.HasSuffix(p, "_test.go") {
			continue
		}
		fs := token.NewFileSet()
		f, err := parser.ParseFile(fs, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || (lit.Kind != token.STRING && lit.Kind != token.CHAR) {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Error(err)
				return true
			}
			for _, r := range s {
				if r > 127 && !allowed[r] {
					t.Errorf("%s: %q is outside the UI glyph set", fs.Position(lit.Pos()), r)
					break
				}
			}
			return true
		})
	}
}

func TestResolveTheme(t *testing.T) {
	for _, tt := range []struct {
		flag, env, bg string
		none          bool
		colors        int
		want          Palette
	}{
		{"light", "", "", false, 1 << 24, PaletteLight}, {"", "dark", "", false, 1 << 24, PaletteDark},
		{"light", "dark", "", false, 1 << 24, PaletteLight}, {"auto", "light", "0;15", false, 1 << 24, PaletteLight},
		{"auto", "", "15;0", false, 1 << 24, PaletteDark}, {"", "", "", false, 1 << 24, PaletteDark},
		{"auto", "", "0;7", false, 1 << 24, PaletteLight}, {"light", "", "", true, 1 << 24, PaletteNone},
		{"dark", "", "", false, 16, Palette16}, {"light", "", "", false, 256, Palette16},
	} {
		got, err := ResolveTheme(tt.flag, tt.env, tt.bg, tt.none, tt.colors)
		if err != nil || got.Palette() != tt.want {
			t.Errorf("%+v: %v %v", tt, got, err)
		}
	}
	for _, v := range []string{"blue", "DARK", " "} {
		if _, err := ResolveTheme(v, "", "", true, 16); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
}

func TestStyleRoles(t *testing.T) {
	dark, _ := ResolveTheme("dark", "", "", false, 1<<24)
	light, _ := ResolveTheme("light", "", "", false, 1<<24)
	none, _ := ResolveTheme("dark", "", "", true, 1<<24)
	fg, bg, _ := dark.Style(RoleOK).Decompose()
	if fg != getColor("#7EE2A8") || bg != colorDefault {
		t.Fatal(fg, bg)
	}
	fg, _, _ = light.Style(RoleError).Decompose()
	if fg != getColor("#E45649") { // board-v3-plan §2.3: One Light's red, the brief's Error on light
		t.Fatal(fg)
	}
	fg, bg, _ = none.Style(RoleError).Decompose()
	if fg != colorDefault || bg != colorDefault {
		t.Fatal(fg, bg)
	}
	for thm, want := range map[*Theme]string{dark: "#22324A", light: "#DDF4FF"} {
		if _, bg, _ := thm.Selected(RoleText).Decompose(); bg != getColor(want) {
			t.Fatal("selection background", bg, want)
		}
	}
	for _, colors := range []int{16, 1 << 24} {
		for _, n := range []bool{false, true} {
			thm, _ := ResolveTheme("dark", "", "", n, colors)
			_, bg, attrs := thm.Selected(RoleText).Decompose()
			if n || colors == 16 {
				if attrs&attrReverse == 0 || bg != colorDefault {
					t.Fatal("missing reverse", bg, attrs)
				}
			}
			if n {
				_, _, attrs = thm.Border(true).Decompose()
				if attrs&attrBold == 0 {
					t.Fatal("focused border not bold")
				}
			}
		}
	}
}

// busmon-agy-p2-7: every panel's frame is its own colour, on every palette
// with colour: unfocused Agents and focused Plan no longer share the blue.
func TestPanelHuesDistinct(t *testing.T) {
	for _, c := range []struct {
		name   string
		colors int
	}{{"dark", 1 << 24}, {"light", 1 << 24}, {"dark", 16}} {
		th, err := ResolveTheme(c.name, "", "", false, c.colors)
		if err != nil {
			t.Fatal(err)
		}
		// The Board is Agents' blue, one colour for the two (the person,
		// 2026-12-16); every other panel keeps its own.
		if a, b := th.tags[panelHue[PanelNow]], th.tags[panelHue[PanelAgents]]; a != b {
			t.Errorf("%s/%d: the Board is %s, Agents %s: want one blue", c.name, c.colors, a, b)
		}
		seen := map[string]PanelID{}
		for p, r := range panelHue {
			if p == PanelNow {
				continue
			}
			if q, ok := seen[th.tags[r]]; ok {
				t.Errorf("%s/%d: %s and %s share %s", c.name, c.colors, panelNames[p], panelNames[q], th.tags[r])
			}
			seen[th.tags[r]] = p
		}
	}
}
