package main

import "testing"

// header-icons-swap (the person's directive): missions is nf-md-calendar_clock
// (U+F00F0) with ⚑ as the no-Nerd-Font fallback; dispatch is nf-md-call_split
// (U+F00FB) with ⇉. The codepoints are Nerd Fonts v3.5.1's glyphnames.json
// ("md-calendar_clock": f00f0, "md-call_split": f00fb).
func TestHeaderServiceIconsSwapped(t *testing.T) {
	for _, c := range []struct{ mode, svc, want string }{
		{iconsNerd, svcMissions, "\U000f00f0"},
		{iconsNerd, svcDispatch, "\U000f00fb"},
		{iconsFont, svcMissions, "⚑"},
		{iconsFont, svcDispatch, "⇉"},
	} {
		if got := serviceIcon(c.mode, c.svc); got != c.want {
			t.Errorf("%s %s: %q (%U), want %q (%U)", c.mode, c.svc, got, []rune(got), c.want, []rune(c.want))
		}
	}
}
