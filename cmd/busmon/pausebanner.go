package main

import (
	"slices"
	"strings"
)

// The pause banner (busmon-suspended-banner, the person 2026-11-22): a
// suspended or paused project says so on a full-width row under the header,
// on every page (the Projects page included), /resume named. It takes the
// stopped-project banner's row: a suspended project reached by a switch is
// suspended first, its way back still named.

// bannerShown: the row under the header holds an alert (busmon-future §3):
// the pause's, the stopped project's, a health alert, or the update's row.
func (m Model) bannerShown() bool {
	out, at := m.alertsDrain()
	return len(out) > 0 || at == 0
}

// pauseBannerLine is the band: the word and /resume first (a narrow screen
// keeps them), then since when, by whom and why, filled to width on the
// attention colour. A paused project reached stopped by a switch names S
// instead: resume lifts a pause, it starts no service.
func (m Model) pauseBannerLine(width int) Line {
	return FitLine(m.pauseBannerSegs(), width) // its padding keeps the band's colour
}

// pauseBannerSegs is the band's words, unfitted: the alert line's first
// candidate (busmon-future §3).
func (m Model) pauseBannerSegs() Line {
	p := m.snap.pause
	word, what := " PAUSED", "/resume ends it now"
	switch {
	case p.Suspended():
		word, what = " SUSPENDED", "/resume brings it back"
	case m.stoppedBanner(): // read-only, and resume is no way back for a pause: S is
		what = "stopped project, read-only " + GlyphNone + " S start services"
	case m.servicesDown(): // opened directly with the services down: S, not read-only
		what = "services down " + GlyphNone + " S start services"
	}
	sep := " " + GlyphNone + " "
	// the header's words without their own first word: "since 21:40 · by
	// dana · reboot", "resumes in 1h52 (lunch)"
	rest := strings.TrimPrefix(pauseSeg(p, m.now)[0].Text, "suspended ")
	rest = strings.TrimPrefix(rest, "paused "+GlyphNone+" ")
	text := what + sep + rest
	if !p.Suspended() && p.By != "" {
		text += sep + "by " + p.By
	}
	if m.cfg.from != "" {
		text += sep + "B back to " + m.cfg.from
	}
	return Line{{Text: word, Role: RoleAttention, Bold: true, Pill: true}, {Text: sep + Preview(text), Role: RoleAttention, Pill: true}}
}

// resumeQuestion is /resume's confirmation, as Z words it: what comes back.
func (m Model) resumeQuestion() (title, body string) {
	body = "The pause lifted: the agents are woken again."
	if m.snap.pause != nil && m.snap.pause.Suspended() {
		body = "Services, missing agents, then the pause lifted."
	}
	return "Resume " + m.cfg.project + "?", body
}

// isResume is the open suspended project's resume run (Z's or /resume's):
// allowed while read-only, as S is, since a suspended project reached by a
// switch is stopped and resume is its way back (a pause's is S).
func (m Model) isResume(args []string) bool {
	return m.snap.pause != nil && m.snap.pause.Suspended() && slices.Equal(args, []string{"--project", m.cfg.project, "resume", "--yes"})
}
