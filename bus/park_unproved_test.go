package bus

import "testing"

// Which registration is a relaunch's that never proved itself: the one in a
// terminal the relaunch started, or, when no terminal is known, any until a
// person's own start.
func TestUnprovedReplacement(t *testing.T) {
	p := Park{PID: 1, PIDStart: 1, At: 7, Parked: true}
	ep, other := "park:7:100", "park:6:90"
	at := func(event, episode, pane, err string) SwapEvent {
		return SwapEvent{Event: event, Episode: episode, NewPane: pane, Error: err}
	}
	begin := at(SwapBegin, ep, "", "")
	hand := SwapEvent{Event: SwapRelaunched, Kind: SwapKindPop, NewPane: "k/t5"}
	refused := SwapEvent{Event: SwapBegin, Kind: SwapKindPop}
	snap := AgentSnapshot{PID: 2, PIDStart: 2, Pane: "k/t2"}
	for name, c := range map[string]struct {
		evs  []SwapEvent // newest first
		snap AgentSnapshot
		want bool
	}{
		"nothing tried":             {nil, snap, false},
		"failed, in its terminal":   {[]SwapEvent{at(SwapFailed, ep, "k/t2", "x"), begin}, snap, true},
		"failed, in another":        {[]SwapEvent{at(SwapFailed, ep, "k/t9", "x"), begin}, snap, false},
		"an older try's terminal":   {[]SwapEvent{at(SwapFailed, "park:7:200", "k/t9", "x"), at(SwapFailed, ep, "k/t2", "x")}, snap, true},
		"stopped before the proof":  {[]SwapEvent{at(SwapWarning, ep, "k/t2", "x"), begin}, snap, true},
		"a start of unknown end":    {[]SwapEvent{at(SwapFailed, ep, "", "x"), begin}, snap, true},
		"never ended":               {[]SwapEvent{begin}, snap, true},
		"never ended, then by hand": {[]SwapEvent{hand, begin}, snap, false},
		"by hand, refused":          {[]SwapEvent{refused, begin}, snap, true},
		"nothing started":           {[]SwapEvent{at(SwapWarning, ep, "", ParkWakeNotStarted+"held"), begin}, snap, false},
		"proved":                    {[]SwapEvent{at(SwapRelaunched, ep, "k/t2", ""), begin}, snap, false},
		"another park's":            {[]SwapEvent{at(SwapFailed, other, "k/t2", "x")}, snap, false},
		"the parked process":        {[]SwapEvent{begin}, AgentSnapshot{PID: 1, PIDStart: 1, Pane: "k/t2"}, false},
		"no verified process":       {[]SwapEvent{begin}, AgentSnapshot{Pane: "k/t2"}, false},
	} {
		if got := p.unproved(c.snap, c.evs); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	p.Parked = false
	if p.unproved(snap, []SwapEvent{begin}) {
		t.Error("an intent not parked yet has no replacement")
	}
}
