package health

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// pop-waiting (docs/superpowers/specs/2026-12-30-undelivered-role-design.md §2 R2): work that has waited
// for a role with no live terminal warns, wakes master at PopWaitingMaster and
// tells the person at PopWaitingPerson. It is judged by the wait alone, never by
// its cause, so it covers one that nobody has seen yet. Pure: the reader is
// stallReader.popWaiting, the acts popWaitingAct's.

const (
	PopWaitingMaster = 10 * time.Minute
	PopWaitingPerson = 30 * time.Minute
	// PopStartGrace: a role whose auto-pop record says started for less than this
	// is being started.
	PopStartGrace = 2 * time.Minute
)

// The {p}:quota marks, one per role (+ its name): each holds its episode, the
// oldest waiting entry's id; master's has its :at.
const (
	PopWaitingMasterMark = "pop-waiting:"
	PopWaitingPersonMark = "pop-waiting-person:"
)

// WaitingEntry is one entry that waits for a role, without its text.
type WaitingEntry struct {
	ID   string
	Task string // a tracked request's, "" for what no board tracks
	Kind string // request, directive, reply or verdict
	At   time.Time
}

func (e WaitingEntry) name() string {
	if e.Task != "" {
		return e.Task
	}
	return e.ID
}

// WaitingRole is a role with no live terminal, and what waits for it.
type WaitingRole struct {
	Role       string
	Entries    []WaitingEntry // the oldest first, never empty
	InTeam     bool           // a role of the manifest
	AutoPop    bool           // the dispatcher starts it: auto_pop any, and the rule on
	PersonHeld bool           // {p}:pophold names it
	// Its auto-pop record ({p}:autopop rec:<role>).
	Record, Reason string
	RecordAt       time.Time
}

// PopWaitingInput is everything pop-waiting judges from.
type PopWaitingInput struct {
	Now     time.Time // the broker's
	ReadErr string
	Paused  bool          // the project is paused or suspended: nobody is told
	Roles   []WaitingRole // by name; those that nothing waits for are left out
}

func (r WaitingRole) age(now time.Time) time.Duration { return now.Sub(r.Entries[0].At) }

// Starting: its start began less than PopStartGrace ago.
func (r WaitingRole) Starting(now time.Time) bool {
	return r.Record == "started" && now.Sub(r.RecordAt) < PopStartGrace
}

// Episode is what one notice is sent once for: the oldest entry that waits.
func (r WaitingRole) Episode() string { return r.Entries[0].ID }

// why is what is known of the cause: a reason recorded before the entry came says
// nothing of it.
func (r WaitingRole) why(now time.Time) string {
	switch {
	case r.Starting(now):
		return "it is being started"
	case r.Reason != "" && !r.RecordAt.Before(r.Entries[0].At):
		if !SafeText(r.Reason) {
			return "its reason cannot be shown: see the dispatcher log"
		}
		return strings.TrimRight(strings.Join(strings.Fields(r.Reason), " "), ".")
	case r.InTeam && !r.AutoPop:
		return "auto_pop is off"
	case !r.InTeam:
		return "not a role of this team"
	}
	return "no reason recorded: see the dispatcher log"
}

// count is how many entries wait, in words: "1 request waits", "2 replies wait".
func (r WaitingRole) count() string {
	kind := r.Entries[0].Kind
	if slices.ContainsFunc(r.Entries, func(e WaitingEntry) bool { return e.Kind != kind }) {
		kind = "entry"
	}
	if len(r.Entries) == 1 {
		return "1 " + kind + " waits"
	}
	if stem, ok := strings.CutSuffix(kind, "y"); ok {
		kind = stem + "ie"
	}
	return fmt.Sprintf("%d %ss wait", len(r.Entries), kind)
}

// late are the roles whose oldest entry has waited PopWaitingMaster.
func (in PopWaitingInput) late() (out []WaitingRole) {
	for _, r := range in.Roles {
		if len(r.Entries) > 0 && r.age(in.Now) >= PopWaitingMaster {
			out = append(out, r)
		}
	}
	return out
}

// EvaluatePopWaiting warns while an entry has waited PopWaitingMaster for a role
// with no live terminal.
func EvaluatePopWaiting(in PopWaitingInput) Outcome {
	if in.ReadErr != "" {
		return Outcome{Status: Unknown, Detail: in.ReadErr}
	}
	if in.Paused {
		return Outcome{Status: OK, Detail: "project paused"}
	}
	late := in.late()
	if len(late) == 0 {
		return Outcome{Status: OK, Detail: "nothing waits for a role that is not running"}
	}
	lines := make([]string, len(late))
	for i, r := range late {
		lines[i] = fmt.Sprintf("%s is not running: %s, the oldest for %s: %s", r.Role, r.count(), minutes(r.age(in.Now)), r.why(in.Now))
	}
	return Outcome{Status: Warn, Detail: truncateDetail(strings.Join(lines, "; "))}
}

// PopWaitingTold is who one pass owes a notice about a role.
type PopWaitingTold struct {
	Role, Episode string
	Master        bool // wake master, when it was not yet for this episode
	Person        bool // tell the person, once master was told, or could not be
}

// PopWaitingTells is what one pass owes: master at PopWaitingMaster, the person at
// PopWaitingPerson. The person set their own hold, so it is no news to them. A
// master with no live terminal would read nothing: the person is told in its
// place. The bus keeps each to once per episode.
func PopWaitingTells(in PopWaitingInput, master string, masterLive bool) (out []PopWaitingTold) {
	if in.ReadErr != "" || in.Paused {
		return nil
	}
	for _, r := range in.late() {
		if r.Starting(in.Now) {
			continue
		}
		t := PopWaitingTold{Role: r.Role, Episode: r.Episode(), Master: masterLive && r.Role != master}
		t.Person = !r.PersonHeld && (!t.Master || r.age(in.Now) >= PopWaitingPerson)
		if t.Master || t.Person {
			out = append(out, t)
		}
	}
	return out
}

// PopWaitingText is the notice about role: what waits, since when, why, and what to
// do. note, when not "", says what the reader should know of master.
func PopWaitingText(in PopWaitingInput, role, note string) string {
	i := slices.IndexFunc(in.Roles, func(r WaitingRole) bool { return r.Role == role })
	if i < 0 {
		return ""
	}
	r, since := in.Roles[i], "15:04"
	if r.age(in.Now) >= 24*time.Hour {
		since = "Mon 02/01 15:04"
	}
	oldest := r.Entries[0]
	act := "Run: agentbus pop " + r.Role
	if !r.InTeam { // agentbus pop refuses it
		act = "Send it to a role of the team"
		if oldest.Task != "" {
			act += ", or drop it: agentbus board drop " + oldest.Task
		}
	}
	if note != "" {
		note = " " + note + "."
	}
	return fmt.Sprintf("%s is not running, %s since %s (%s): %s.%s %s", r.Role, r.count(), oldest.At.Local().Format(since), oldest.name(), r.why(in.Now), note, act)
}
