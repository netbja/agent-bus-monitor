package dispatchsvc

import (
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// false-waiting: a declared waiting is no event of its own, and hides no
// prompt; its open ask is the event, and hides the prompt as before.
func TestNotifyDeclaredWait(t *testing.T) {
	ask := bus.Ask{ID: "1793-0", From: "coder", State: "open", CreatedAt: nfMS(-time.Hour), Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1"}}}}
	for _, c := range []struct {
		name string
		asks []bus.Ask
		want string
	}{{"no ask", nil, "prompt"}, {"an open ask", []bus.Ask{ask}, "decision"}} {
		evs := notifyEvents(notifyFacts{
			Asks:        c.asks,
			Agents:      map[string]bus.AgentSnapshot{"coder": {State: "waiting", TS: nfMS(-time.Hour), PID: 7}},
			Observed:    map[string]bus.Observation{"coder": {State: "blocked", PID: 7, Since: nfMS(-time.Minute), At: nfMS(0)}},
			PromptGrace: 30 * time.Second,
		}, nil, nfNow)
		if len(evs) != 1 || evs[0].Kind != c.want {
			t.Errorf("%s: %+v, want one %s", c.name, evs, c.want)
		}
	}
}
