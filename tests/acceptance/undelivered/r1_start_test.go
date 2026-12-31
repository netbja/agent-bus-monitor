package undelivered

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Rule R1: a start that the broker refuses is recorded like a declined one, tried
// again after a minute, and delays nobody else.

// began counts the dispatcher's tries to start role, in its own log.
func (w *World) began(role string) (n int) {
	w.t.Helper()
	for _, l := range strings.Split(w.read("state/agentbus/"+w.Project+"/dispatch.log"), "\n") {
		var e struct{ Action, Agent string }
		if json.Unmarshal([]byte(l), &e) == nil && e.Action == "start" && e.Agent == role {
			n++
		}
	}
	return n
}

// logged says whether the dispatcher logged an error that matches re.
func (w *World) logged(re string) bool {
	w.t.Helper()
	want := regexp.MustCompile(re)
	for _, l := range strings.Split(w.read("state/agentbus/"+w.Project+"/dispatch.log"), "\n") {
		var e struct{ Error string }
		if json.Unmarshal([]byte(l), &e) == nil && want.MatchString(e.Error) {
			return true
		}
	}
	return false
}

// record is role's last auto-pop record.
func (w *World) record(role string) (r bus.AutoPopRecord) {
	w.t.Helper()
	st, err := w.Bus.AutoPop(context.Background(), role)
	if err != nil {
		w.t.Fatal(err)
	}
	return st.Record
}

func TestR1ARefusedStart(t *testing.T) {
	w := NewWorld(t, "urR1")
	w.Team("docs")
	id := w.Request("write-notes", "docs", time.Minute)
	w.Refuse("swaps") // the start writes the ledger; the record of a declined one does not
	w.Dispatch()
	w.Until(20*time.Second, "the refusal is recorded", func() bool { return w.record("docs").State == bus.AutoPopDeclined })
	r := w.record("docs")
	w.has(r.Reason, `^the start was refused: .*NOPERM`)
	if r.Trigger != id || r.Waiting != 1 {
		t.Errorf("the record does not name what waits: %+v, want entry %s and 1 waiting", r, id)
	}

	// Another agent's work, sent once a failing loop would wait 16 s and more
	// between two passes, wakes it at once.
	time.Sleep(33 * time.Second)
	if n := w.began("docs"); n > 1 {
		t.Errorf("%d tries in the first 33 s, want one a minute", n)
	}
	sent := w.Send(bus.CmdDirective, "coder", 0)
	w.Until(8*time.Second, "coder is woken", func() bool {
		rec, ok, err := w.Bus.Wake(context.Background(), "coder")
		return err == nil && ok && rec.HighID == sent
	})

	// The right is back: the next try starts it.
	w.Refuse("")
	w.Until(pass, "docs starts", func() bool { return len(w.Live("docs")) == 1 })
}
