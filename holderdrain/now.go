package holderdrain

import (
	"encoding/json"
	"io"
	"os"
	"slices"
	"syscall"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/files"
)

// NowFile, beside the record, is what runs now under the agents the drain waits
// for (drain-line §3.2): the record has one line for a wait, whatever its
// programs. It is for display alone, and ends with the drain.
const NowFile = "drain.now"

const (
	maxWork  = 64 << 10 // what is read of NowFile
	maxNames = 40       // the names an agent has there
)

// Work is NowFile: what the run of PID saw, at At.
type Work struct {
	PID    int                          `json:"pid"`
	At     int64                        `json:"at"` // ms
	Agents map[string][]agentstate.Work `json:"work"`
}

// sayWork writes what runs under those of waiting that wait for it (sight.work),
// at most once per Window. A write that fails stops no drain.
func (a *Action) sayWork(waiting []sight) {
	r := a.Record
	now := a.Now()
	if r == nil || !a.worked.IsZero() && now.Sub(a.worked) < a.Window {
		return
	}
	a.worked = now
	for n := maxNames; n > 0; n /= 2 { // fewer names rather than a file its reader refuses
		w := Work{PID: os.Getpid(), At: now.UnixMilli(), Agents: map[string][]agentstate.Work{}}
		for _, s := range waiting {
			if len(s.work) > 0 {
				w.Agents[s.term.Name] = atMost(s.work, n)
			}
		}
		if b, err := json.Marshal(w); err == nil && len(b) <= maxWork {
			_ = files.WriteAtomic(r.work, b)
			return
		}
	}
}

// atMost is ws with its n most frequent names, the others in one group.
func atMost(ws []agentstate.Work, n int) []agentstate.Work {
	var out, named []agentstate.Work
	for _, w := range ws {
		if w.Name == "" {
			out = append(out, w)
		} else {
			named = append(named, w)
		}
	}
	slices.SortStableFunc(named, func(x, y agentstate.Work) int { return y.N - x.N })
	out = append(out, named[:min(n, len(named))]...)
	others := agentstate.Work{What: agentstate.WorkOthers}
	for _, w := range named[min(n, len(named)):] {
		others.N += w.N
	}
	if others.N > 0 {
		out = append(out, others)
	}
	return out
}

// ReadWork reads NowFile at path, zero when it cannot be read or is too long.
// Like the record it is not trusted: a name that is no role's, a what that is
// none and a count under 1 are dropped, and a text is one plain line.
func ReadWork(path string) Work {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe there is not waited on
	if err != nil {
		return Work{}
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > maxWork {
		return Work{}
	}
	var w Work
	b, err := io.ReadAll(io.LimitReader(f, maxWork))
	if err != nil || json.Unmarshal(b, &w) != nil {
		return Work{}
	}
	for role, gs := range w.Agents {
		gs = slices.DeleteFunc(gs, func(g agentstate.Work) bool { return g.N < 1 || !agentstate.ValidWork(g.What) })
		if !bus.ValidName(role) || len(gs) == 0 {
			delete(w.Agents, role)
			continue
		}
		for i := range gs {
			gs[i].Name = Plain(gs[i].Name)
		}
		w.Agents[role] = gs
	}
	return w
}
