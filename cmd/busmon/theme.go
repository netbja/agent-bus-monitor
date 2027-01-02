package main

import (
	"fmt"
	"strings"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

type Role int

const (
	RoleText Role = iota
	RoleMuted
	RoleDim
	RoleAccent
	RoleOK
	RoleAttention
	RoleError
	RoleDone
	RoleDispatch
	RoleLine
	// RoleGauge is an account gauge's low level, below 80 % (usage-green, the
	// person's choice: a deep green; amber and red keep the alert roles).
	RoleGauge
	// The chat's kinds (chat-v3-plan §6): a report cyan, a question violet
	// (RolePlan's value, kept apart so the Plan can move alone), a merge
	// orange. Before the providers, so the block contrast loop checks them.
	RoleChatReport
	RoleChatAsk
	RoleChatMerge
	// RoleCode is a word of inline code in Markdown (board-plan-chat-r3 §1.6,
	// Q2 A): its own colour, a warm tan.
	RoleCode
	// The providers' own colours (busmon-llm-colors): their names and models
	// wherever written. providerHues is the table; providerRole picks one.
	RoleProvAnthropic
	RoleProvOpenAI
	RoleProvGoogle
	RoleProvMoonshot
	RoleProvXAI
	RoleProvDeepSeek
	RoleProvXiaomi
	RoleProvLocal
	// RoleIdea is the Work tab's Ideas column, a dim violet
	// (work-view-polish §1); purple on 16 colours.
	RoleIdea
	// RolePlan is the Plan tab's frame, a violet (busmon-agy-p2-7; rose until board-v3-plan §2.3): its own,
	// so unfocused Agents (blue) and focused Plan no longer share a hue.
	RolePlan
	// RolePlanReview is Review drawn inside Plan (board-v3-plan §2.3, Q2 A):
	// a blue-violet apart from Plan's violet frame, and its own role so Done,
	// which Plan also draws, can move without moving it.
	RolePlanReview
	// RolePlanReady is a ready task drawn inside Plan, in its bars, counts and
	// state word (board-plan-chat-r3 §1.5, D§PR7): cyan, the report's value,
	// its own role; green is done's there.
	RolePlanReady
	// RoleStepFirst and RoleStepLast are the two ends of a card's progress bar
	// (dev-review §A.1 rule 6): a light green on the first step, a dark one on
	// "merged"; in 16 colours the bar is RoleOK's green.
	RoleStepFirst
	RoleStepLast
	roleCount
)

// providerHues: each provider's colour on dark and on light backgrounds, and
// on 16 colours a hand-picked ANSI name (both reviews of busmon-llm-colors:
// the nearest colour collided). No two providers share a 16-colour value,
// none is an alert role's colour (attention olive, error red, maroon) or the
// text roles' gray, silver or teal, and openai keeps the terminal's own
// foreground ("-"), readable whatever the background. The no-colour palette
// takes none.
var providerHues = []struct {
	provider          string
	role              Role
	dark, light, ansi string
}{
	{"anthropic", RoleProvAnthropic, "#CC785C", "#B9654A", "yellow"}, // light: a shade darker, 3:1 on the selection
	{"openai", RoleProvOpenAI, "#E5E7EB", "#202123", "-"},
	{"google", RoleProvGoogle, "#34A853", "#2E9449", "green"}, // light: a shade darker, 3:1 on the selection
	{"moonshot", RoleProvMoonshot, "#1677FF", "#1677FF", "blue"},
	{"xai", RoleProvXAI, "#7B6FD6", "#7B6FD6", "fuchsia"},
	{"deepseek", RoleProvDeepSeek, "#5B77FE", "#4D6BFE", "aqua"}, // dark: a shade lighter, 3:1 on the selection
	{"xiaomi", RoleProvXiaomi, "#FF6900", "#E05A00", "lime"},     // light: a shade darker, 3:1 on white
	// The local-llm peer's endpoint on this machine: no maker's colour; purple
	// is the one 16-colour name left that reads on dark and light and is no
	// forbidden role's (it is RoleDispatch's too, as blue is RoleDone's).
	{"local", RoleProvLocal, "#F472B6", "#DB2777", "purple"},
}

// providerRole is the provider's role, or fallback for one the table lacks
// (today's colour).
func providerRole(provider string, fallback Role) Role {
	for _, h := range providerHues {
		if h.provider == provider {
			return h.role
		}
	}
	return fallback
}

type Palette int

const (
	PaletteDark Palette = iota
	PaletteLight
	Palette16
	PaletteNone
)

// Theme is immutable after resolution.
type Theme struct {
	palette   Palette
	light     bool // light was asked for, or found by auto, whatever the terminal's colours
	colors    [roleCount]Color
	tags      [roleCount]string
	selection Color
	// bg is the background every cell is painted with: the terminal's own
	// (ColorDefault) but on the light palette, which paints lightBG so its dark
	// text reads on a dark terminal too (light-theme contrast, 2026-11-18).
	bg Color
	// depth is the terminal's colour depth (tui-rendering §3): a 256-colour
	// terminal keeps the 16-colour roles but shows a fine bar's track.
	depth finedraw.Depth
	// hues are the dark or light palette's true colours whatever the depth:
	// a ramp's stops (tui-rendering §2), which a 256-colour terminal draws
	// downsampled while its roles stay the 16 colours.
	hues [roleCount]Color
}

// lightBG is the light palette's painted background: the one its text roles
// are checked against (theme_contrast_test.go).
var lightBG = getColor("#FFFFFF")

func ResolveTheme(flagVal, envVal, colorfgbg string, noColor bool, colors int) (*Theme, error) {
	name := flagVal
	if name == "" {
		name = envVal
	}
	if name == "" {
		name = "auto"
	}
	if name != "auto" && name != "dark" && name != "light" {
		return nil, fmt.Errorf("invalid theme %q (want auto, dark or light)", name)
	}
	if name == "auto" {
		name = "dark"
		parts := strings.Split(colorfgbg, ";")
		bg := strings.TrimSpace(parts[len(parts)-1])
		if bg == "7" || bg == "15" {
			name = "light"
		}
	}
	t := &Theme{palette: PaletteDark, selection: getColor("#22324A"), bg: colorDefault, depth: finedraw.DepthOf(colors, noColor)}
	copy(t.tags[:], []string{"#E6EDF3", "#929AA5", "#717B87", "#61AFEF", "#7EE2A8", "#E5C07B", "#E06C75", "#9DA7F5", "#D7A6F5", "#46505E", "#39C69E"})
	for _, h := range providerHues {
		t.tags[h.role] = h.dark
	}
	t.tags[RoleIdea] = "#8B7FC7"
	t.tags[RolePlan] = "#A78BFA"
	t.tags[RolePlanReview] = "#9DA7F5"
	t.tags[RolePlanReady] = "#74DCE8"
	t.tags[RoleStepFirst], t.tags[RoleStepLast] = "#B5F5CF", "#2E9E5B"
	t.tags[RoleChatReport], t.tags[RoleChatAsk], t.tags[RoleChatMerge] = "#74DCE8", "#A78BFA", "#F0A35E"
	t.tags[RoleCode] = "#D9B08C"
	if name == "light" {
		t.palette, t.light = PaletteLight, true
		t.selection = getColor("#DDF4FF")
		t.bg = lightBG
		copy(t.tags[:], []string{"#1F2328", "#5A6572", "#808992", "#4078F2", "#1A7F37", "#986801", "#E45649", "#5A4FCF", "#8250DF", "#D0D7DE", "#0B7D60"})
		for _, h := range providerHues {
			t.tags[h.role] = h.light
		}
		t.tags[RoleIdea] = "#6D5BB5"
		t.tags[RolePlan] = "#7C3AED"
		t.tags[RolePlanReview] = "#5A4FCF"
		t.tags[RolePlanReady] = "#0E7490"
		t.tags[RoleStepFirst], t.tags[RoleStepLast] = "#349854", "#0B4A1E"
		t.tags[RoleChatReport], t.tags[RoleChatAsk], t.tags[RoleChatMerge] = "#0E7490", "#7C3AED", "#C2410C"
		t.tags[RoleCode] = "#8A4B16"
	}
	for r, name := range t.tags {
		t.hues[r] = getColor(strings.ToLower(name))
	}
	if colors < 1<<24 {
		t.palette = Palette16
		t.bg = colorDefault
		copy(t.tags[:], []string{"-", "silver", "gray", "teal", "green", "olive", "red", "blue", "purple", "gray", "green"})
		for _, h := range providerHues {
			t.tags[h.role] = h.ansi
		}
		t.tags[RoleIdea] = "purple"
		t.tags[RolePlan] = "fuchsia"
		t.tags[RolePlanReview] = "blue"
		t.tags[RolePlanReady] = "aqua"
		t.tags[RoleStepFirst], t.tags[RoleStepLast] = "green", "green"
		t.tags[RoleChatReport], t.tags[RoleChatAsk], t.tags[RoleChatMerge] = "aqua", "purple", "yellow"
		t.tags[RoleCode] = "fuchsia"
	}
	if noColor {
		t.palette = PaletteNone
		t.bg = colorDefault
	}
	for r, name := range t.tags {
		t.tags[r] = strings.ToLower(name)
		if t.palette == PaletteNone || name == "-" {
			t.colors[r] = colorDefault
		} else {
			t.colors[r] = getColor(name)
		}
	}
	return t, nil
}

func (t *Theme) Palette() Palette { return t.palette }

// Depth is the terminal's colour depth (finedraw.Caps).
func (t *Theme) Depth() finedraw.Depth { return t.depth }

func themeRole(r Role) Role {
	if r < RoleText || r >= roleCount {
		return RoleText
	}
	return r
}

func (t *Theme) Style(r Role) Style {
	return styleDefault.Foreground(t.colors[themeRole(r)]).Background(t.bg)
}

// Faded is r's colour at pct percent of the way from the frame line colour
// (close to the background) to r: a fade. Without true colour there are no
// shades to step through, so the colour stays whole (no animation).
func (t *Theme) Faded(r Role, pct int) Color {
	c := t.colors[themeRole(r)]
	if t.palette != PaletteDark && t.palette != PaletteLight {
		return c
	}
	pct = max(0, min(100, pct))
	r1, g1, b1 := t.colors[RoleLine].RGB()
	r2, g2, b2 := c.RGB()
	mix := func(a, b int32) int32 { return a + (b-a)*int32(pct)/100 }
	return newRGBColor(mix(r1, r2), mix(g1, g2), mix(b1, b2))
}

// Lifted is r's colour pct percent of the way to the text colour: lighter
// on the dark palette, darker on the light one (a sliding bar's leading
// cell). Without true colour the colour stays whole.
func (t *Theme) Lifted(r Role, pct int) Color {
	c := t.colors[themeRole(r)]
	if !t.Animated() {
		return c
	}
	pct = max(0, min(100, pct))
	r1, g1, b1 := c.RGB()
	r2, g2, b2 := t.colors[RoleText].RGB()
	mix := func(a, b int32) int32 { return a + (b-a)*int32(pct)/100 }
	return newRGBColor(mix(r1, r2), mix(g1, g2), mix(b1, b2))
}

// Tinted is a background pct percent of the way from the painted background
// (black on the dark palette, whose background is the terminal's own) to a
// third of r's colour: a moved card's fading tint, light enough for the text over it
// to read. Without true colour the background stays the terminal's.
func (t *Theme) Tinted(r Role, pct int) Color {
	if !t.Animated() {
		return colorDefault
	}
	pct = max(0, min(100, pct))
	var r1, g1, b1 int32
	if t.bg != colorDefault {
		r1, g1, b1 = t.bg.RGB()
	}
	r2, g2, b2 := t.colors[themeRole(r)].RGB()
	mix := func(a, b int32) int32 { return a + (b-a)*int32(pct)/300 }
	return newRGBColor(mix(r1, r2), mix(g1, g2), mix(b1, b2))
}

// Hue is r's true colour in the dark or light palette (Theme.hues), faded
// pct percent of the way from the line colour as Faded does (100 = whole).
func (t *Theme) Hue(r Role, pct int) finedraw.RGB {
	r1, g1, b1 := t.hues[RoleLine].RGB()
	r2, g2, b2 := t.hues[themeRole(r)].RGB()
	pct = max(0, min(100, pct))
	mix := func(a, b int32) uint8 { return uint8(a + (b-a)*int32(pct)/100) }
	return finedraw.RGB{R: mix(r1, r2), G: mix(g1, g2), B: mix(b1, b2)}
}

// Animated: the palette has the shades a fade needs.
func (t *Theme) Animated() bool { return t.palette == PaletteDark || t.palette == PaletteLight }

func (t *Theme) Selected(r Role) Style {
	s := t.Style(r)
	if t.palette == PaletteNone || t.palette == Palette16 {
		return s.Reverse(true)
	}
	return s.Background(t.selection)
}

// FrameBorder is a panel frame in its own colour: whole when the panel has
// the focus, faded towards the background when it does not (true colour;
// the 16-colour and no-colour palettes keep the plain line).
func (t *Theme) FrameBorder(hue Role, focused bool) Style {
	if focused {
		s := t.Style(hue)
		if t.palette == PaletteNone {
			s = s.Bold(true)
		}
		return s
	}
	if t.Animated() {
		return styleDefault.Foreground(t.Faded(hue, frameFade)).Background(t.bg)
	}
	return t.Style(RoleLine)
}

// frameFade is how much of its colour an unfocused frame keeps.
const frameFade = 35

// Pill is text on its role's colour: a focused frame's title. Without true
// colour it is the reverse of the role's colour.
func (t *Theme) Pill(r Role) Style {
	switch t.palette {
	case PaletteDark:
		return styleDefault.Foreground(getColor("#0D1117")).Background(t.colors[themeRole(r)]).Bold(true)
	case PaletteLight:
		return styleDefault.Foreground(getColor("#FFFFFF")).Background(t.colors[themeRole(r)]).Bold(true)
	}
	return t.Style(r).Reverse(true).Bold(true)
}

// Block is a chat block's background (chat-ui-v2-plan C2, T§3, T§11): the
// person's messages and the composer, one pair. It is a plain style, never
// an animation: display.animations does not touch it (master's directive).
type Block int

const (
	BlockNone Block = iota
	BlockPerson
	BlockComposer
	BlockCode // a Markdown code block (board-plan-chat-r3 §1.6)
)

// blockShades are the blocks' true colours, dark and light. The person's is
// chat v3's approved #23456B (chat-v3-plan §6), on which muted and dim take
// blockInk's foregrounds; light's a tint strong enough to see whose
// message it is, every role keeping its contrast (TestChatBlockBackgrounds).
var blockShades = map[Palette][4]Color{
	PaletteDark:  {colorDefault, getColor("#23456b"), getColor("#1d2128"), getColor("#1b2230")},
	PaletteLight: {colorDefault, getColor("#e6effa"), getColor("#f3f4f6"), getColor("#eef1f5")},
}

// blockInk: the foregrounds a role takes on a block whose shade its own
// colour fails: on dark's person block, muted at 5.13:1 and dim at 3.40:1
// (theirs, #929AA5 and #717B87, measured 3.46 and 2.29).
var blockInk = map[Palette]map[Block]map[Role]Color{
	PaletteDark: {BlockPerson: {RoleMuted: getColor("#b4bcc6"), RoleDim: getColor("#8f99a5")}},
}

// OnBlock is style on block b's background. Without true colour there is no
// shade to draw: the style is kept, and the block's left bar marks it.
func (t *Theme) OnBlock(style Style, r Role, b Block) Style {
	shades, ok := blockShades[t.palette]
	if !ok || b <= BlockNone || int(b) >= len(shades) {
		return style
	}
	if ink, ok := blockInk[t.palette][b][r]; ok {
		style = style.Foreground(ink)
	}
	return style.Background(shades[b])
}

// Tab backgrounds: an inactive tab is a block a shade off the screen's
// background, as a terminal draws its tabs.
var (
	tabOffDark  = getColor("#1A212A")
	tabOffLight = getColor("#E3E6EA")
)

// Surface is style on a dialog's background, a raised shade of the
// screen's (busmon-confirm-dialog): the tab background in true colour; the
// 16-colour and no-colour palettes keep the style (the dialog's cells are
// still all its own, so nothing behind shows through).
func (t *Theme) Surface(style Style) Style {
	switch t.palette {
	case PaletteDark:
		return style.Background(tabOffDark)
	case PaletteLight:
		return style.Background(tabOffLight)
	}
	return style
}

// TabOff is an inactive tab: muted text on the tab background. Without true
// colour it is plain muted text.
func (t *Theme) TabOff() Style {
	switch t.palette {
	case PaletteDark:
		return t.Style(RoleMuted).Background(tabOffDark)
	case PaletteLight:
		return t.Style(RoleMuted).Background(tabOffLight)
	}
	return t.Style(RoleMuted)
}

// termStyle is a cell's style in the theme's colours (lipStyle draws it).
func (t *Theme) termStyle(c cellStyle) Style {
	if c.Border {
		return t.FrameBorder(c.Role, c.Focused)
	}
	style := t.Style(c.Role)
	if c.Selected {
		style = t.Selected(c.Role)
	}
	if c.Block != BlockNone && !c.Selected { // a chat block's background (C2): the selection's own wins
		style = t.OnBlock(style, c.Role, c.Block)
	}
	if c.Fade > 0 {
		style = style.Foreground(t.Faded(c.Role, c.Fade))
	}
	if c.Ink != colorDefault && t.palette != PaletteNone { // a ramp's cell (finedraw.Caps.Shade gives none without colour)
		style = style.Foreground(c.Ink)
	}
	if c.Lift > 0 && t.Animated() {
		style = style.Foreground(t.Lifted(c.Role, c.Lift))
	}
	if c.Tint > 0 && t.Animated() { // a moved card's fade back to the background (board-plan-chat-r3 §1.3)
		style = style.Background(t.Tinted(c.TintRole, c.Tint))
	}
	if c.Track && t.palette != PaletteNone { // a fine bar's track: from 256 colours up (finedraw.Caps.BarMode)
		style = style.Background(t.colors[RoleLine])
	}
	if c.Bold {
		style = style.Bold(true)
	}
	if c.Italic {
		style = style.Italic(true)
	}
	if c.Reverse {
		style = style.Reverse(true)
	}
	if c.Off { // an inactive tab replaces the style whole
		style = t.TabOff()
	}
	if c.Surface { // a dialog's fill: its text on a raised background
		style = t.Surface(style)
	}
	if c.QR { // a camera reads dark on light only: black on white whatever the theme; NO_COLOR reverses the terminal's own
		if t.palette == PaletteNone {
			return styleDefault.Reverse(true)
		}
		return styleDefault.Foreground(getColor("black")).Background(getColor("white"))
	}
	if c.Pill { // replaces the style whole; NO_COLOR keeps its reverse in Pill
		style = t.Pill(c.Role)
		if c.Fade > 0 && t.Animated() { // the active tab of an unfocused panel: dimmed like its frame
			style = style.Background(t.Faded(c.Role, c.Fade))
		}
		if c.Soft && !t.Animated() { // no fade to show: a reverse block would look focused
			style = t.Style(RoleText).Bold(true)
		}
	}
	return style
}

func (t *Theme) Border(focused bool) Style {
	if focused {
		s := t.Style(RoleAccent)
		if t.palette == PaletteNone {
			s = s.Bold(true)
		}
		return s
	}
	return t.Style(RoleLine)
}

var th *Theme

func init() { th, _ = ResolveTheme("dark", "", "", false, 1<<24) }

const (
	GlyphWorking   = "●"
	GlyphIdle      = "○"
	GlyphBlocked   = "▲"
	GlyphDown      = "▼"
	GlyphDone      = "✓"
	GlyphNone      = "·"
	GlyphSelect    = "▶"
	GlyphCardFocus = "▸" // folded: a report or a long message in the chat, a Board group
	GlyphOpened    = "▾" // unfolded, of GlyphCardFocus: the agents' strip
	GlyphArrowR    = "→"
	GlyphArrowL    = "←"
	GlyphUp        = "↑"
	GlyphDownArrow = "↓"
	GlyphEllipsis  = "…"
	GlyphFocusBar  = "━" // settings-focus-bar: heavy, unlike the light rules
	GlyphOpenHere  = "◂" // projects (M): the project busmon has open
	GlyphDash      = "—"
	GlyphWarn      = "⚠" // the Board's alert column (views-redesign §3); text presentation, one cell

	// The header's services when display.icons is not nerd (busmon-kanban §7.1).
	GlyphSvcBus      = "⇄"
	GlyphSvcHealth   = "♥"
	GlyphSvcDispatch = "⇉"
	GlyphSvcMissions = "⚑"
	GlyphTreeMid     = "├" // the Plan tab's chain inside a run (plan-lifecycle §B2.2), box drawing, one cell
	GlyphTreeLast    = "└" // the chain's last row
	GlyphSmallDot    = "◦" // the Plan timeline's "requested" (plan-lifecycle §B7)
	GlyphSquare      = "■" // the Plan timeline's "merged"
	GlyphEnDash      = "–" // a count that does not exist (the Releases list, plan-lifecycle §B5), never 0
	GlyphMinus       = "−" // the lines a merge deletes (merge-box §4.2)
	GlyphBarFull     = finedraw.Full
	GlyphBarEmpty    = finedraw.Empty
	GlyphShadeDark   = finedraw.Shade3 // the Plan's bars: merge queue (board-plan-refinements §6.1)
	GlyphShadeMid    = finedraw.Shade2 // the Plan's bars: review
	GlyphGauge       = finedraw.Gauge
	// The lower blocks of a sparkline or a bar chart (the U page), with
	// GlyphGauge and GlyphBarFull its two highest steps.
	GlyphSpark1 = finedraw.Spark1
	GlyphSpark2 = finedraw.Spark2
	GlyphSpark3 = finedraw.Spark3
	GlyphSpark4 = finedraw.Spark4
	GlyphSpark5 = finedraw.Spark5
	GlyphSpark6 = finedraw.Spark6
	// The upper half block: with GlyphSpark4 (the lower half) and GlyphBarFull
	// it draws About's two-row wordmark (about-design).
	GlyphUpperHalf = "▀"
	// GlyphCopyright is About's licence line (busmon-about-modal, the mockup's words).
	GlyphCopyright = "©"
	// A gauge's partial cell in true colour, one to seven eighths filled from
	// the left (busmon-bars); GlyphBarFull is the whole cell.
	GlyphEighth1 = finedraw.Eighth1
	GlyphEighth2 = finedraw.Eighth2
	GlyphEighth3 = finedraw.Eighth3
	GlyphEighth4 = finedraw.Eighth4
	GlyphEighth5 = finedraw.Eighth5
	GlyphEighth6 = finedraw.Eighth6
	GlyphEighth7 = finedraw.Eighth7
	// The Board's selected card (busmon-kanban §4.1): its bar is the left
	// half block, a gauge's half cell.
	GlyphCardBar = GlyphEighth4
	// The header's thin account gauge (usage-bars): a heavy line, filled in
	// the level colour on itself in the track colour; ─ is its track without
	// colour.
	GlyphThinBar = finedraw.Thin
	// The pace mark where it falls inside the fill: the line crossed, so the
	// cell still reads filled without colour (foureyes on usage-bars).
	GlyphThinMark = finedraw.ThinMark
	// The updated column's freshness gauge: the same two dots as working/idle.
	GlyphDotFull  = GlyphWorking
	GlyphDotEmpty = GlyphIdle
	// An unread line for the person (unread-envelope, chat-unread-access §2):
	// an envelope, never the working LED; U+2709, text presentation, one cell.
	GlyphUnread   = "\u2709"
	GlyphHalfDot  = "◐" // Now's In progress section (busmon-three-tabs §4.3)
	GlyphPrompt   = "›"
	GlyphStage    = "›" // between a request's stages, build › review › merge (work-view-polish §1)
	GlyphHuman    = "♙" // a person on the bus (busmon), never an agent
	GlyphNotEqual = "≠" // model≠: the running model is not the configured one
	GlyphGate     = "◆" // a 4-eyes gate waiting on a verdict (For you); ▲ means blocked
	GlyphSources  = "↳" // a report's sources line, folded (status-summary §5.3, concierge §4.2)
	GlyphIdea     = "◇" // an idea not decided yet (the Work page's IDEAS), and the Plan timeline's "PR opened" (plan-lifecycle §B7)
	GlyphReturn   = "↵" // an expansion's last line: Enter again opens the full text
	GlyphTimes    = "×" // a repeat count: a subject reviewed three times reads `a ×3`
	GlyphCross    = "✗" // code-intel's cell when it serves nothing (code-intel §8), as GlyphDone when it serves
	GlyphUpdate   = "↻" // the update of the agents, on its row (drain-line §4)
	// An agent's scheduled wakeups (background-work-visible Q2, the person's
	// ⏰): the clock face, one cell, as ⏰ is an emoji two cells wide.
	GlyphClock = "◷"
	// The header's light or dark switch: the theme on screen (ui-theme-toggle).
	// Not the emoji sun and moon: these two are text, one cell each.
	GlyphLight = "☼"
	GlyphDark  = "☾"
	// A tracked card's progress bar (board-plan-chat-r3 D§PR5): a step done,
	// a step not yet; # and - without UTF-8.
	GlyphProgFull  = "▰"
	GlyphProgEmpty = "▱"
	// A card blocked past boardStaleAfter (board-plan-chat-r3 §1.1 "Stale"):
	// the hourglass by its red age; staleASCII without UTF-8.
	GlyphStale = "⧗"
	staleASCII = "!"
	// A lower bound: the process source's "bg ≥1?" (background-work-visible Q5).
	GlyphAtLeast = "≥"
	// A task that waits on another (the Plan r2, views-redesign §4.2: the person's
	// ⏸, an emoji two cells wide, drawn one cell).
	GlyphPause = "‖"
	// The settings page (settings-panels): a choice reads ‹ value ›, and •
	// marks a key config.toml sets to other than its default.
	GlyphChoiceL = "‹"
	// ✕ a challenge or a reject (the strip that drew » and the shuttle's ▐
	// went with them, board-plan-chat-r3 §1.3).
	GlyphChallenge   = "✕"
	GlyphChipCard    = "⌗"            // the chat's card chip (board-plan-refinements §7) leads with it
	GlyphChatPrompt  = "❯"            // the chat composer's prompt (chat-ui-v2-plan C4, T§8); one cell, text presentation
	GlyphChatBar     = glyphVertical  // the composer's left border: U+2502, thin (chat v2.1 §1)
	GlyphChatBarOn   = glyphThumb     // the bar at the left of the chat's pane with the keyboard: heavy (busmon-chat-ease §2)
	GlyphSaidHere    = glyphThumb     // in the chat's last cell: busmon's own words (busmon-chat-simple §3.3)
	GlyphSaidYou     = GlyphChoiceL   // there: the person's, with no background
	GlyphRemove      = GlyphChallenge // ✕ on the card chip removes it (§7)
	GlyphChoiceR     = GlyphPrompt
	GlyphSet         = "•"
	glyphVertical    = "│"
	glyphThumb       = "┃"
	glyphHorizontal  = "─"
	glyphTopLeft     = "╭"
	glyphTopRight    = "╮"
	glyphBottomLeft  = "╰"
	glyphBottomRight = "╯"
)

// Icons (busmon-icons, spec docs/superpowers/specs/2026-11-02-busmon-icons-design.md):
// drawn only when display.icons asks for them, from fixed tables keyed by
// client and provider; never read from bus text. Each is one Private Use rune,
// one cell, always followed by a blank cell busmon writes (iconPair).
const (
	iconsOff  = "off"
	iconsNerd = "nerd"
	iconsFont = "agent-font"

	// The agent font (Herdr Agent Icons Max): the makers' logos.
	fontClaude   = "\ue1a0"
	fontCodex    = "\ue1a1"
	fontKimi     = "\ue1a6"
	fontDeepSeek = "\ue1ad"
	fontGemini   = "\ue1ae"
	fontGrok     = "\ue1b1"
	fontAgy      = "\ue1b2"

	// Nerd Fonts has no makers' logos: a lettered box per provider (Material Design).
	nfAlphaA = "\U000f0b08"
	nfAlphaD = "\U000f0b0b"
	nfAlphaG = "\U000f0b0e"
	nfAlphaK = "\U000f0b12"
	nfAlphaL = "\U000f0b13"
	nfAlphaM = "\U000f0b14"
	nfAlphaO = "\U000f0b16"
	nfAlphaX = "\U000f0b1f"

	// The header's services in nerd mode (busmon-kanban §7.1, Material Design).
	nfBus         = "\U000f00e7" // nf-md-bus
	nfHeartPulse  = "\U000f05f6" // nf-md-heart_pulse
	nfCallSplit   = "\U000f00fb" // nf-md-call_split (dispatch; Nerd Fonts v3.5.1 glyphnames.json, header-icons-swap)
	nfCalendarClk = "\U000f00f0" // nf-md-calendar_clock (missions; the same)

	// The person and their decisions in nerd mode (busmon-human-bell-icons, Font Awesome).
	nfUser = "\uf007" // nf-fa-user: the person, in humanInk, no circle
	nfBell = "\uf0f3" // nf-fa-bell: the header's decisions, in the attention colour

	// The header's light or dark switch in nerd mode (Material Design): full
	// shapes, where ☾ and ☼ come from another font, in a thin line.
	nfMoon = "\U000f0f65" // nf-md-moon_waning_crescent
	nfSun  = "\U000f05a8" // nf-md-white_balance_sunny
)

// IconGlyphs is every icon, beside UIGlyphs in the closed set.
var IconGlyphs = []string{fontClaude, fontCodex, fontKimi, fontDeepSeek, fontGemini, fontGrok, fontAgy,
	nfAlphaA, nfAlphaD, nfAlphaG, nfAlphaK, nfAlphaL, nfAlphaM, nfAlphaO, nfAlphaX,
	nfBus, nfHeartPulse, nfCallSplit, nfCalendarClk, nfUser, nfBell, nfMoon, nfSun}

var (
	fontByClient   = map[string]string{"claude-code": fontClaude, "codex": fontCodex, "kimi-cli": fontKimi, "grok": fontGrok, "agy": fontAgy}
	fontByProvider = map[string]string{"anthropic": fontClaude, "openai": fontCodex, "moonshot": fontKimi, "xai": fontGrok,
		"google": fontGemini, "deepseek": fontDeepSeek}
	nerdByProvider = map[string]string{"anthropic": nfAlphaA, "openai": nfAlphaO, "moonshot": nfAlphaK, "xai": nfAlphaX,
		"google": nfAlphaG, "deepseek": nfAlphaD, "xiaomi": nfAlphaM, "local": nfAlphaL}
)

// agentIcon is an agent's icon in mode: agent-font the client's logo, else the
// provider's; nerd the provider's box only; "" for off or none known.
func agentIcon(mode, client, provider string) string {
	switch mode {
	case iconsFont:
		if g, ok := fontByClient[client]; ok {
			return g
		}
		return fontByProvider[provider]
	case iconsNerd:
		return nerdByProvider[provider]
	}
	return ""
}

// providerIcon is an account's icon: keyed by provider in every mode (a window
// belongs to the subscription, not a client).
func providerIcon(mode, provider string) string { return agentIcon(mode, "", provider) }

// humanInk is the person's silhouette colour (soft cyan), drawn by personInk.
var humanInk = getColor("#55d6d0")

// personInk is humanInk where the caps draw RGB, as a ramp's cell (fine, 256
// colours up); otherwise none, so the role's colour: never a 24-bit escape
// in 16 colours, nor any colour under NO_COLOR (foureyes r1).
func personInk() Color {
	if !drawCaps().Shade(finedraw.Ramp{{R: 0x55, G: 0xd6, B: 0xd0}}, 0, nil).UseRGB {
		return colorDefault
	}
	return humanInk
}

// iconMode is display.icons for the rows that take no settings (the Activity
// feed), set at start and when the setting changes, as renderMode is.
var iconMode = iconsOff

// humanGlyph is the person: nerd's silhouette, else GlyphHuman.
func humanGlyph(mode string) string {
	if mode == iconsNerd {
		return nfUser
	}
	return GlyphHuman
}

// decisionGlyph heads the header's count of decisions the person owes: nerd's
// bell, else GlyphHuman as before.
func decisionGlyph(mode string) string {
	if mode == iconsNerd {
		return nfBell
	}
	return GlyphHuman
}

// humanSegs is the person's glyph, its own run in humanInk, then the rest.
func humanSegs(mode, rest string, role Role) Line {
	return Line{{Text: humanGlyph(mode), Ink: personInk(), Role: role}, {Text: " " + rest, Role: role}}
}

// The header's services (busmon-kanban §7.1).
const (
	svcBus      = "bus"
	svcHealth   = "health"
	svcDispatch = "dispatch"
	svcMissions = "missions"
)

var (
	nerdByService = map[string]string{svcBus: nfBus, svcHealth: nfHeartPulse, svcDispatch: nfCallSplit, svcMissions: nfCalendarClk}
	fontByService = map[string]string{svcBus: GlyphSvcBus, svcHealth: GlyphSvcHealth, svcDispatch: GlyphSvcDispatch, svcMissions: GlyphSvcMissions}
)

// serviceIcon is a header service's icon: nerd its Material Design glyph,
// agent-font (which has none) a plain fallback, "" off: the dot and the name.
func serviceIcon(mode, svc string) string {
	switch mode {
	case iconsNerd:
		return nerdByService[svc]
	case iconsFont:
		return fontByService[svc]
	}
	return ""
}

var UIGlyphs = []string{
	GlyphWorking, GlyphIdle, GlyphBlocked, GlyphDown, GlyphDone, GlyphNone,
	GlyphSelect, GlyphArrowR, GlyphArrowL, GlyphUp, GlyphDownArrow, GlyphEllipsis,
	GlyphDash, GlyphBarFull, GlyphBarEmpty, GlyphShadeDark, GlyphShadeMid, GlyphGauge, glyphVertical, glyphThumb,
	glyphHorizontal, glyphTopLeft, glyphTopRight, glyphBottomLeft, glyphBottomRight, GlyphPrompt, GlyphHuman,
	GlyphNotEqual, GlyphGate, GlyphReturn, GlyphTimes, GlyphSpark1, GlyphSpark2, GlyphSpark3, GlyphSpark4, GlyphSpark5, GlyphSpark6, GlyphUpperHalf, GlyphCopyright,
	GlyphEighth1, GlyphEighth2, GlyphEighth3, GlyphEighth4, GlyphEighth5, GlyphEighth6, GlyphEighth7, GlyphThinBar, GlyphThinMark, GlyphChoiceL, GlyphSet, GlyphOpenHere, GlyphIdea, GlyphWarn, GlyphChatPrompt,
	GlyphClock, GlyphAtLeast, GlyphPause, GlyphSources, GlyphTreeMid, GlyphTreeLast, GlyphCross,
	GlyphSmallDot, GlyphSquare, GlyphEnDash, GlyphSvcBus, GlyphSvcHealth, GlyphSvcDispatch, GlyphSvcMissions,
	GlyphChallenge, GlyphChipCard, GlyphUnread, GlyphStale, GlyphProgFull, GlyphProgEmpty,
	GlyphLight, GlyphDark, GlyphCardFocus, GlyphOpened, GlyphUpdate, GlyphMinus,
}

// pulseLevels are the chat pulse's LED levels, in percent, brightest first
// (chat-pulse-leds: the person's directive 1797701836185-0).
var pulseLevels = [4]int{100, 70, 40, 15}

// pulseHues are each palette's colours for pulseLevels: dark, the
// directive's values; light, the same steps from the light OK green towards
// white; 16 colours, the greens there are and gray for the two dim levels.
var pulseHues = map[Palette][4]string{
	PaletteDark:  {"#7EE2A8", "#4EAD7B", "#307553", "#204534"},
	PaletteLight: {"#1A7F37", "#5FA573", "#A3CCAF", "#DDECE1"},
	Palette16:    {"lime", "green", "gray", "gray"},
}

// pulseInk is a chat pulse LED's colour at level percent (one of
// pulseLevels; another takes the nearest below it, 15 the floor). None
// without colour: NO_COLOR draws the levels as glyphs (chatPulseGlyph).
func (t *Theme) pulseInk(level int) Color {
	hues, ok := pulseHues[t.palette]
	if !ok {
		return colorDefault
	}
	i := len(pulseLevels) - 1
	for j, l := range pulseLevels {
		if level >= l {
			i = j
			break
		}
	}
	return getColor(strings.ToLower(hues[i]))
}
