package holderdrain

import (
	"regexp"
	"testing"
	"time"
)

// Step dl2 (docs/superpowers/specs/2027-01-01-drain-line-design.md §4.2): the
// one amber reason that is not in the record, busmon's own question. The rest of
// the row is held by tests/acceptance/busmon.

// needsYes is the row while busmon's question about the two of askedTeam waits
// or is open.
const needsYes = `! Update .*1 of 3 moved.*coder: needs your yes, \+1 more`

// askedTeam is a team whose drain leaves coder and docs for the person's yes,
// and the busmon that starts it.
func askedTeam(t *testing.T, step string) (*World, *Panel) {
	w := NewWorld(t, step)
	w.Updated(team, noDispatch)
	w.Free("master", "coder") // docs reports nothing
	w.LoseSession("coder")
	p := w.Busmon()
	p.Palette("drain")
	p.Asks()
	p.Type("y")
	w.Until(20*time.Second, "the drain starts", func() bool { return len(w.Drains()) > 0 })
	return w, p
}

// staysAsked fails the test unless the row asks for the yes for the next d.
func (p *Panel) staysAsked(d time.Duration) {
	p.w.t.Helper()
	m := regexp.MustCompile(`(?m)` + needsYes)
	p.w.Never(d, "the row no longer says that it needs the yes", func() bool { return !m.MatchString(p.Text()) })
}

// The row asks for the yes as long as the question is open, well over the 8 s of
// an end; a no ends it.
func TestDl2TheRowAsksUntilTheAnswer(t *testing.T) {
	w, p := askedTeam(t, "dl2")
	w.Drained()
	p.Asks()
	p.Until("the yes is asked for", needsYes)
	p.staysAsked(12 * time.Second)
	p.Type("n")
	w.Until(3*time.Second, "after a no nothing is asked", func() bool {
		return !regexp.MustCompile(`needs your yes`).MatchString(p.Text())
	})
}
