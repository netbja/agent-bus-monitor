package main

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// busmon-human-bell-icons: in nerd mode the person is nf-fa-user in soft
// cyan and the header's decisions a bell; without nerd icons the old ♙.
func TestHumanGlyphByIconMode(t *testing.T) {
	for _, c := range []struct{ mode, human, bell string }{
		{iconsNerd, nfUser, nfBell},
		{iconsOff, GlyphHuman, GlyphHuman},
		{iconsFont, GlyphHuman, GlyphHuman},
		{"", GlyphHuman, GlyphHuman},
	} {
		if g := humanGlyph(c.mode); g != c.human {
			t.Errorf("humanGlyph(%q) = %q, want %q", c.mode, g, c.human)
		}
		if g := decisionGlyph(c.mode); g != c.bell {
			t.Errorf("decisionGlyph(%q) = %q, want %q", c.mode, g, c.bell)
		}
	}
	if nfUser != "" || nfBell != "" {
		t.Fatalf("nf-fa-user %q, nf-fa-bell %q", nfUser, nfBell)
	}
}

func TestHeaderHumanHasNoHumanTag(t *testing.T) {
	d := headerData{project: "p", self: "charlie", icons: iconsNerd, health: health{ok: true}}
	for _, pilot := range []string{"", "charlie"} {
		d.pilot = pilot
		var got Line
		for _, l := range headerRows(d, 200, TierWide, 2) {
			got = append(got, l...)
		}
		text := got.text()
		if strings.Contains(text, "[human") || !strings.Contains(text, nfUser+" Charlie") {
			t.Fatalf("pilot %q: header = %q", pilot, text)
		}
		if pilot == "charlie" && !strings.Contains(text, "Charlie · pilot") {
			t.Fatalf("the pilot lease is not shown: %q", text)
		}
		var glyph *Seg
		for i := range got {
			if strings.HasPrefix(got[i].Text, nfUser) {
				glyph = &got[i]
			}
		}
		if glyph == nil || glyph.Ink != humanInk || strings.Contains(glyph.Text, "Charlie") {
			t.Fatalf("the silhouette is not its own soft-cyan run: %+v", glyph)
		}
	}
}

func TestHeaderDecisionsBell(t *testing.T) {
	for _, c := range []struct {
		n    int
		want string
	}{{1, nfBell + " 1 decision"}, {3, nfBell + " 3 decisions"}} {
		d := headerData{project: "p", icons: iconsNerd, asks: c.n, health: health{ok: true}}
		text := headerRows(d, 200, TierWide, 1)[0].text()
		if !strings.Contains(text, c.want) || strings.Contains(text, "waiting for you") {
			t.Fatalf("asks %d: %q, want %q", c.n, text, c.want)
		}
		// the shell's strip chip says the same
		d = headerData{project: "p", icons: iconsNerd, shell: true, strip: queueStrip{decide: c.n}, health: health{ok: true}}
		text = headerRows(d, 200, TierWide, 2)[0].text()
		if !strings.Contains(text, c.want) {
			t.Fatalf("strip %d: %q, want %q", c.n, text, c.want)
		}
	}
	if got := stripLine(queueStrip{decide: 2}, iconsNerd, false).text(); got != nfBell+"2" {
		t.Fatalf("narrow chip = %q", got)
	}
}

func TestActivityHumanSilhouette(t *testing.T) {
	defer func(m string) { iconMode = m }(iconMode)
	iconMode = iconsNerd
	ev := bus.Event{Kind: "cmd", Type: "directive", From: "charlie", Target: "codex", Message: "x", Human: true}
	if look := lookEvent(ev); look.From != nfUser+" Charlie" {
		t.Fatalf("human from = %q", look.From)
	}
	row := activityRowAt(feedLine{ev: ev}, TierWide, 120, shellNow)
	found := false
	for _, s := range row {
		if strings.HasPrefix(s.Text, nfUser) {
			found = s.Ink == humanInk && !strings.Contains(s.Text, "Charlie")
		}
	}
	if !found || !strings.Contains(row.text(), nfUser+" Charlie") {
		t.Fatalf("activity row = %+v", row)
	}
}

// foureyes r1: the silhouette's soft cyan is an RGB Ink, drawn only where the
// caps draw RGB (as a ramp's); below 256 colours it keeps its role's colour.
func TestHumanInkOnlyWhereRGBDraws(t *testing.T) {
	defer func(m string) { iconMode = m }(iconMode)
	iconMode = iconsNerd
	withRendering(t, finedraw.ModeFine)
	ev := bus.Event{Kind: "cmd", Type: "directive", From: "charlie", Target: "codex", Message: "x", Human: true}
	for _, c := range []struct {
		colors int
		want   Color
	}{{16, colorDefault}, {256, humanInk}, {1 << 24, humanInk}} {
		withPalette(t, "dark", false, c.colors)
		if g := humanLabel(iconsNerd, "charlie", "")[0]; g.Text != nfUser || g.Ink != c.want {
			t.Errorf("%d colours: header glyph %+v, want Ink %v", c.colors, g, c.want)
		}
		for _, s := range activityRowAt(feedLine{ev: ev}, TierWide, 120, shellNow) {
			if strings.HasPrefix(s.Text, nfUser) && s.Ink != c.want {
				t.Errorf("%d colours: activity glyph %+v, want Ink %v", c.colors, s, c.want)
			}
		}
	}
}
