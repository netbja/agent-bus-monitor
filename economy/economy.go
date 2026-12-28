// Package economy is the measure of context-economy step 1 (spec
// docs/superpowers/specs/2026-12-14-context-economy-design.md §4, §5):
// tokens read per task, per role and per message type, and the largest
// sources of carry. It is pure over what it is given (Measure): session
// logs already read (ReadClaude), the tasks' windows, the sessions the
// broker recorded and the bus entries. It is the one place that knows how a
// request maps to a task. It keeps and prints counts, sizes, role names,
// task ids, entry types and the classes of Class only: never a body, a tool
// result, a prompt or a command line (§5.4).
package economy

import (
	"cmp"
	"slices"
	"sort"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Request is one call to the model and its tokens.
type Request struct {
	At                   time.Time
	In, Write, Read, Out int64
}

// Context is what the request read: input + cache write + cache read.
func (r Request) Context() int64 { return r.In + r.Write + r.Read }

// ToolResult is one tool result's size, under its call's class.
type ToolResult struct {
	At    time.Time
	Class string
	Bytes int64
}

// Log is what one session's log gives, in its order.
type Log struct {
	Requests    []Request
	Tools       []ToolResult
	Compactions []time.Time
	Wakes       []time.Time
	Calls       []BusCall // the shell calls that run agentbus, no word of them kept
}

// Session is a session the broker recorded for this project ({p}:sessions)
// and its log (ReadClaude or ReadCodex); Agent is the record's, Client
// "claude" or "codex".
type Session struct {
	ID, Agent, Client string
	Log               Log
}

// Window is a task window (§1): an author's, from accepted_at to
// responded_at in the session it accepted in (Session, a claim checked
// against Recorded); a reviewer's (Reviewer), from a challenge to that
// reviewer's verdict on it, in any session of the reviewer. Rounds are the
// challenges it counts.
type Window struct {
	Task, Agent, Session string
	From, To             time.Time
	Reviewer             bool
	Rounds               int
}

// Entry is one bus entry: its time, its type ("report", "cmd, directive",
// "verdicts"...), who wrote it and to whom, and its bytes (its fields'
// values).
type Entry struct {
	At       time.Time
	Type     string
	From, To string
	Bytes    int64
}

// Unread is a role whose client's log is not read (Kimi, Grok, agy, or one
// this build does not know, "other"): what it spent is unknown, never 0.
type Unread struct {
	Role   string `json:"role"`
	Client string `json:"client"`
}

// Sources are Measure's input. Recorded is {p}:sessions: session id →
// agent, written by the dispatcher alone, fenced, from verified snapshots.
type Sources struct {
	Sessions []Session
	Windows  []Window
	Entries  []Entry
	Recorded map[string]string
	// ReviewsWithoutStart counts the verdicts in range whose challenge is
	// neither in the history nor dated by its ref: their reviews are not counted.
	ReviewsWithoutStart int
	Unread              []Unread
}

// PipeRow is one role's shell calls that run agentbus (bus-ease §3): Calls
// name a verb other than run, Piped of them pipe one, By what follows the
// pipe (pipeNames, else "other"; a call counts once under each). agentbus
// run is counted apart: cutting a test's output is no sign of a hard command.
type PipeRow struct {
	Role     string         `json:"role"`
	Calls    int            `json:"bus_calls"`
	Piped    int            `json:"piped"`
	By       map[string]int `json:"by"`
	RunCalls int            `json:"run_calls"`
	RunPiped int            `json:"run_piped"`
	RunBy    map[string]int `json:"run_by"`
	NotRead  int            `json:"not_read"` // calls whose command line the log does not show: the figures above are a floor
}

// RoleRow is §5.3's first table, one role.
type RoleRow struct {
	Role        string         `json:"role"`
	Sessions    int            `json:"sessions"`
	Requests    int            `json:"requests"`
	Boot        int64          `json:"boot"` // median context of a session's first request
	P50         int64          `json:"context_p50"`
	P90         int64          `json:"context_p90"`
	Max         int64          `json:"context_max"`
	CacheRead   int64          `json:"cache_read"`
	Wakes       int            `json:"wakes"`
	Compactions int            `json:"compactions"`
	PerWake     float64        `json:"requests_per_wake"`
	NoTask      bool           `json:"no_task,omitempty"` // no task window: the unit is the wake
	WokenBy     map[string]int `json:"woken_by,omitempty"`
	ToolBytes   int64          `json:"tool_bytes"`
}

// TaskRow is the second table: one task and role. Task "between tasks" holds
// a role's requests in no window. Shared is set when a request of it was
// split between two overlapping windows (~). NotProved: the task's session
// failed §5.2's checks, no tokens.
type TaskRow struct {
	Task      string  `json:"task"`
	Role      string  `json:"role"`
	Hours     float64 `json:"hours"`
	Requests  float64 `json:"requests"`
	Context   float64 `json:"context"`
	Output    float64 `json:"output"`
	BusRead   float64 `json:"bus_read"`
	Rounds    int     `json:"rounds"`
	Shared    bool    `json:"shared,omitempty"`
	NotProved bool    `json:"not_proved,omitempty"`
	Unread    bool    `json:"unread,omitempty"` // its client's log is not read: the tokens are unknown, not 0
}

// TypeRow is the third table: one message type and role.
type TypeRow struct {
	Type           string `json:"type"`
	Role           string `json:"role"`
	Written        int    `json:"written"`
	WrittenBytes   int    `json:"written_bytes"`
	Addressed      int    `json:"addressed"`
	AddressedBytes int    `json:"addressed_bytes"`
	ReadBytes      int64  `json:"read_bytes"`
	Unread         bool   `json:"unread,omitempty"` // its client's log is not read: ReadBytes is unknown, not 0
}

// SourceRow is one of the top sources: its carried tokens (a fresh byte, at
// 4 bytes a token, counted once for each later request of its session
// before the next compaction), its fresh bytes, its share of the cache read.
type SourceRow struct {
	Source  string  `json:"source"`
	Carried int64   `json:"carried"`
	Fresh   int64   `json:"fresh_bytes"`
	Share   float64 `json:"share"`
}

// Report is the measure over [From, To].
type Report struct {
	From      time.Time   `json:"from"`
	To        time.Time   `json:"to"`
	Roles     []RoleRow   `json:"roles"`
	Unread    []Unread    `json:"unread"` // by role: no figure of theirs is in Roles
	Pipes     []PipeRow   `json:"pipes"`
	Tasks     []TaskRow   `json:"tasks"`
	Types     []TypeRow   `json:"types"`
	Top       []SourceRow `json:"top"`
	CacheRead int64       `json:"cache_read"`
	// ReviewsWithoutStart: verdicts in range whose review could not be dated, not counted
	ReviewsWithoutStart int `json:"reviews_without_start"`
}

// BetweenTasks is the task row of a role's requests in no window.
const BetweenTasks = "between tasks"

// bytesPerToken converts fresh bytes to tokens (§2.1).
const bytesPerToken = 4

func in(t, from, to time.Time) bool { return !t.Before(from) && !t.After(to) }

// proved reports a window Measure may attribute: a reviewer's (any of its
// recorded sessions), or an author's whose session id is valid
// (tokens.ValidSessionID's rule, before anything is built from it) and
// recorded for the same agent (§5.2).
func (s Sources) proved(w Window) bool {
	if w.Reviewer {
		return true
	}
	return bus.ValidSessionID(w.Session) && s.Recorded[w.Session] == w.Agent
}

// Measure is the report over [from, to], the top sources limited to top.
func Measure(src Sources, from, to time.Time, top int) Report {
	rep := Report{From: from, To: to, ReviewsWithoutStart: src.ReviewsWithoutStart, Unread: src.Unread}
	roles := map[string]*RoleRow{}
	role := func(name string) *RoleRow {
		r := roles[name]
		if r == nil {
			r = &RoleRow{Role: name, WokenBy: map[string]int{}}
			roles[name] = r
		}
		return r
	}
	tasks := map[[2]string]*TaskRow{}
	task := func(t, r string) *TaskRow {
		k := [2]string{t, r}
		if tasks[k] == nil {
			tasks[k] = &TaskRow{Task: t, Role: r}
		}
		return tasks[k]
	}
	hasWindow := map[string]bool{}
	for _, w := range src.Windows {
		if !src.proved(w) {
			task(w.Task, w.Agent).NotProved = true
			continue
		}
		row := task(w.Task, w.Agent)
		if lo, hi := maxTime(w.From, from), minTime(w.To, to); hi.After(lo) { // the hours inside the measure
			row.Hours += hi.Sub(lo).Hours()
		}
		row.Rounds += w.Rounds
		hasWindow[w.Agent] = true
	}
	ctxs := map[string][]int64{}
	boots := map[string][]int64{}
	carried := map[string]int64{}
	fresh := map[string]int64{}
	readBytes := map[[2]string]int64{}
	pipes := map[string]*PipeRow{}
	for _, s := range src.Sessions {
		// a session's files come in any order: its requests in time order,
		// so its boot is its earliest and the carry counts later ones (foureyes r1)
		s.Log.Requests = slices.Clone(s.Log.Requests)
		slices.SortStableFunc(s.Log.Requests, func(a, b Request) int { return a.At.Compare(b.At) })
		r := role(s.Agent)
		var mine []Window // the windows this session's requests may fall in
		for _, w := range src.Windows {
			if w.Agent == s.Agent && src.proved(w) && (w.Reviewer || w.Session == s.ID) {
				mine = append(mine, w)
			}
		}
		firstSeen := false
		for _, q := range s.Log.Requests {
			if !in(q.At, from, to) {
				continue
			}
			if !firstSeen { // the boot is the session's first request, before the window too
				firstSeen = true
				boots[s.Agent] = append(boots[s.Agent], s.Log.Requests[0].Context())
				r.Sessions++
			}
			r.Requests++
			r.CacheRead += q.Read
			rep.CacheRead += q.Read
			ctxs[s.Agent] = append(ctxs[s.Agent], q.Context())
			var hold []Window
			for _, w := range mine {
				if in(q.At, w.From, w.To) {
					hold = append(hold, w)
				}
			}
			if len(hold) == 0 {
				row := task(BetweenTasks, s.Agent)
				row.Requests++
				row.Context += float64(q.Context())
				row.Output += float64(q.Out)
				continue
			}
			share := 1 / float64(len(hold))
			for _, w := range hold {
				row := task(w.Task, w.Agent)
				row.Requests += share
				row.Context += share * float64(q.Context())
				row.Output += share * float64(q.Out)
				row.Shared = row.Shared || len(hold) > 1
			}
		}
		for _, c := range s.Log.Calls {
			if in(c.At, from, to) {
				if pipes[s.Agent] == nil {
					pipes[s.Agent] = &PipeRow{Role: s.Agent, By: map[string]int{}, RunBy: map[string]int{}}
				}
				pipes[s.Agent].add(c)
			}
		}
		for _, c := range s.Log.Compactions {
			if in(c, from, to) {
				r.Compactions++
			}
		}
		for i, wk := range s.Log.Wakes {
			if !in(wk, from, to) {
				continue
			}
			r.Wakes++
			end := to
			if i+1 < len(s.Log.Wakes) {
				end = s.Log.Wakes[i+1]
			}
			for _, e := range src.Entries {
				if e.To == s.Agent && !e.At.Before(wk) && e.At.Before(end) {
					r.WokenBy[e.Type]++
				}
			}
		}
		for _, t := range s.Log.Tools {
			if !in(t.At, from, to) {
				continue
			}
			r.ToolBytes += t.Bytes
			fresh["tool: "+t.Class] += t.Bytes
			carried["tool: "+t.Class] += t.Bytes / bytesPerToken * laterRequests(s.Log, t.At, from, to)
			if kind, ok := busRead[t.Class]; ok {
				readBytes[[2]string{kind, s.Agent}] += t.Bytes
				var hold []Window
				for _, w := range mine {
					if in(t.At, w.From, w.To) {
						hold = append(hold, w)
					}
				}
				for _, w := range hold {
					task(w.Task, w.Agent).BusRead += float64(t.Bytes) / float64(len(hold))
				}
				if len(hold) == 0 {
					task(BetweenTasks, s.Agent).BusRead += float64(t.Bytes)
				}
			}
		}
		if firstSeen { // the boot is read again by every later request of the session (§2.5, rank 1)
			var n int64
			for _, q := range s.Log.Requests[1:] {
				if in(q.At, from, to) {
					n++
				}
			}
			carried["boot floor"] += s.Log.Requests[0].Context() * n
		}
	}
	for name, r := range roles {
		r.NoTask = !hasWindow[name]
		if c := ctxs[name]; len(c) > 0 {
			slices.Sort(c)
			r.P50, r.P90, r.Max = c[len(c)/2], c[len(c)*9/10], c[len(c)-1]
		}
		if b := boots[name]; len(b) > 0 {
			slices.Sort(b)
			r.Boot = b[len(b)/2]
		}
		if r.Wakes > 0 {
			r.PerWake = float64(r.Requests) / float64(r.Wakes)
		}
		rep.Roles = append(rep.Roles, *r)
	}
	sort.Slice(rep.Roles, func(i, j int) bool {
		return cmp.Or(cmp.Compare(rep.Roles[j].CacheRead, rep.Roles[i].CacheRead), cmp.Compare(rep.Roles[i].Role, rep.Roles[j].Role)) < 0
	})
	for _, r := range rep.Roles { // in the roles' order
		if p := pipes[r.Role]; p != nil {
			rep.Pipes = append(rep.Pipes, *p)
		}
	}
	unread := map[string]bool{} // the roles with no figure at all: one that was read too keeps what was read
	for _, u := range src.Unread {
		unread[u.Role] = roles[u.Role] == nil
	}
	for _, t := range tasks {
		t.Unread = unread[t.Role] && !t.NotProved
		rep.Tasks = append(rep.Tasks, *t)
	}
	sort.Slice(rep.Tasks, func(i, j int) bool {
		a, b := rep.Tasks[i], rep.Tasks[j]
		return cmp.Or(cmp.Compare(b.Context, a.Context), cmp.Compare(a.Task, b.Task), cmp.Compare(a.Role, b.Role)) < 0
	})
	rep.Types = typeRows(src.Entries, readBytes, from, to)
	for i, t := range rep.Types {
		rep.Types[i].Unread = unread[t.Role]
	}
	for k, c := range carried {
		row := SourceRow{Source: k, Carried: c, Fresh: fresh[k]}
		if rep.CacheRead > 0 {
			row.Share = float64(c) / float64(rep.CacheRead)
		}
		rep.Top = append(rep.Top, row)
	}
	sort.Slice(rep.Top, func(i, j int) bool {
		return cmp.Or(cmp.Compare(rep.Top[j].Carried, rep.Top[i].Carried), cmp.Compare(rep.Top[i].Source, rep.Top[j].Source)) < 0
	})
	if top >= 0 && len(rep.Top) > top {
		rep.Top = rep.Top[:top]
	}
	return rep
}

// add counts one call.
func (r *PipeRow) add(c BusCall) {
	if c.Bus {
		r.Calls++
	}
	if c.Run {
		r.RunCalls++
	}
	if c.NotRead {
		r.NotRead++
	}
	if len(c.After) > 0 {
		r.Piped++
	}
	if len(c.RunAfter) > 0 {
		r.RunPiped++
	}
	for _, n := range c.After {
		r.By[n]++
	}
	for _, n := range c.RunAfter {
		r.RunBy[n]++
	}
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// laterRequests is the carry of a fresh byte read at t: the requests of the
// log after t, within [from, to], before the next compaction after t.
func laterRequests(lg Log, t, from, to time.Time) int64 {
	stop := time.Time{}
	for _, c := range lg.Compactions {
		if c.After(t) && (stop.IsZero() || c.Before(stop)) {
			stop = c
		}
	}
	var n int64
	for _, q := range lg.Requests {
		if q.At.After(t) && in(q.At, from, to) && (stop.IsZero() || q.At.Before(stop)) {
			n++
		}
	}
	return n
}

// typeRows is the third table: entries written and addressed per type and
// role, and the bytes each role's bus readers returned (by what they read).
func typeRows(es []Entry, read map[[2]string]int64, from, to time.Time) []TypeRow {
	rows := map[[2]string]*TypeRow{}
	row := func(t, r string) *TypeRow {
		k := [2]string{t, r}
		if rows[k] == nil {
			rows[k] = &TypeRow{Type: t, Role: r}
		}
		return rows[k]
	}
	for _, e := range es {
		if !in(e.At, from, to) {
			continue
		}
		if e.From != "" {
			w := row(e.Type, e.From)
			w.Written++
			w.WrittenBytes += int(e.Bytes)
		}
		if e.To != "" {
			a := row(e.Type, e.To)
			a.Addressed++
			a.AddressedBytes += int(e.Bytes)
		}
	}
	for k, n := range read {
		row(k[0], k[1]).ReadBytes += n
	}
	out := make([]TypeRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		return cmp.Or(cmp.Compare(b.WrittenBytes+b.AddressedBytes, a.WrittenBytes+a.AddressedBytes), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Role, b.Role)) < 0
	})
	return out
}
