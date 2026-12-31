package health

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// undelivered-role R2, the judgement: who is told of what, and in which words.

var waitNow = time.Date(2026, 12, 31, 18, 0, 0, 0, time.Local)

func waited(id, task, kind string, age time.Duration) WaitingEntry {
	return WaitingEntry{ID: id, Task: task, Kind: kind, At: waitNow.Add(-age)}
}

func waitingFor(age time.Duration, change func(r *WaitingRole)) PopWaitingInput {
	r := WaitingRole{Role: "docs", InTeam: true, AutoPop: true, Entries: []WaitingEntry{waited("1-0", "notes", "request", age)}}
	if change != nil {
		change(&r)
	}
	return PopWaitingInput{Now: waitNow, Roles: []WaitingRole{r}}
}

func TestPopWaitingTells(t *testing.T) {
	recorded := func(state string, ago time.Duration) func(*WaitingRole) {
		return func(r *WaitingRole) { r.Record, r.RecordAt = state, waitNow.Add(-ago) }
	}
	held := func(r *WaitingRole) { r.PersonHeld = true }
	for _, c := range []struct {
		name           string
		in             PopWaitingInput
		masterLive     bool
		master, person bool
		warns          bool
	}{
		{"before 10 minutes", waitingFor(PopWaitingMaster-time.Second, nil), true, false, false, false},
		{"at 10 minutes", waitingFor(PopWaitingMaster, nil), true, true, false, true},
		{"before 30 minutes", waitingFor(PopWaitingPerson-time.Second, nil), true, true, false, true},
		{"at 30 minutes", waitingFor(PopWaitingPerson, nil), true, true, true, true},
		{"master not running", waitingFor(PopWaitingMaster, nil), false, false, true, true},
		{"the person's hold", waitingFor(time.Hour, held), true, true, false, true},
		{"the person's hold, master not running", waitingFor(time.Hour, held), false, false, false, true},
		{"being started", waitingFor(time.Hour, recorded("started", PopStartGrace-time.Second)), true, false, false, true},
		{"started 2 minutes ago", waitingFor(time.Hour, recorded("started", PopStartGrace)), true, true, true, true},
		{"declined just now", waitingFor(time.Hour, recorded("declined", 0)), true, true, true, true},
		{"master itself", waitingFor(PopWaitingMaster, func(r *WaitingRole) { r.Role = "master" }), false, false, true, true},
		{"a failed read", PopWaitingInput{Now: waitNow, ReadErr: "board unavailable", Roles: waitingFor(time.Hour, nil).Roles}, true, false, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var master, person bool
			for _, told := range PopWaitingTells(c.in, "master", c.masterLive) {
				master, person = told.Master, told.Person
				if told.Episode != "1-0" {
					t.Errorf("episode %q, want the oldest entry's id", told.Episode)
				}
			}
			if master != c.master || person != c.person {
				t.Errorf("master %v, person %v; want %v, %v", master, person, c.master, c.person)
			}
			if out := EvaluatePopWaiting(c.in); (out.Status == Warn) != c.warns || c.in.ReadErr != "" && out.Status != Unknown {
				t.Errorf("the check says %+v", out)
			}
		})
	}
}

func TestPopWaitingText(t *testing.T) {
	set := func(f func(r *WaitingRole)) func(*WaitingRole) { return f }
	for _, c := range []struct {
		name   string
		age    time.Duration
		change func(*WaitingRole)
		want   string
	}{
		{"a request", 11 * time.Minute, nil,
			"docs is not running, 1 request waits since 17:49 (notes): no reason recorded: see the dispatcher log. Run: agentbus pop docs"},
		{"its reason", 11 * time.Minute, set(func(r *WaitingRole) { r.Record, r.Reason, r.RecordAt = "declined", "quota hold: anthropic.", waitNow }),
			"docs is not running, 1 request waits since 17:49 (notes): quota hold: anthropic. Run: agentbus pop docs"},
		{"an older reason", 11 * time.Minute, set(func(r *WaitingRole) {
			r.Record, r.Reason, r.RecordAt = "declined", "quota hold: anthropic", waitNow.Add(-12*time.Minute)
		}), "docs is not running, 1 request waits since 17:49 (notes): no reason recorded: see the dispatcher log. Run: agentbus pop docs"},
		{"auto_pop off", 11 * time.Minute, set(func(r *WaitingRole) { r.AutoPop = false }),
			"docs is not running, 1 request waits since 17:49 (notes): auto_pop is off. Run: agentbus pop docs"},
		{"no role of the team", 11 * time.Minute, set(func(r *WaitingRole) { r.InTeam, r.AutoPop = false, false }),
			"docs is not running, 1 request waits since 17:49 (notes): not a role of this team. Send it to a role of the team, or drop it: agentbus board drop notes"},
		{"replies", 11 * time.Minute, set(func(r *WaitingRole) {
			r.Entries = []WaitingEntry{waited("1-0", "", "reply", 11*time.Minute), waited("2-0", "", "reply", time.Minute)}
		}), "docs is not running, 2 replies wait since 17:49 (1-0): no reason recorded: see the dispatcher log. Run: agentbus pop docs"},
		{"of several kinds", 11 * time.Minute, set(func(r *WaitingRole) { r.Entries = append(r.Entries, waited("2-0", "", "reply", time.Minute)) }),
			"docs is not running, 2 entries wait since 17:49 (notes): no reason recorded: see the dispatcher log. Run: agentbus pop docs"},
		{"of another day", 25 * time.Hour, nil,
			"docs is not running, 1 request waits since Wed 30/12 17:00 (notes): no reason recorded: see the dispatcher log. Run: agentbus pop docs"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := PopWaitingText(waitingFor(c.age, c.change), "docs", ""); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
	if got := PopWaitingText(waitingFor(31*time.Minute, nil), "docs", "master was told at 17:40"); !strings.HasSuffix(got, "see the dispatcher log. master was told at 17:40. Run: agentbus pop docs") {
		t.Errorf("the person's: %s", got)
	}
}

// Every late role is in the detail; one whose reason may hold a credential
// does not hide the others.
func TestPopWaitingDetail(t *testing.T) {
	in := waitingFor(11*time.Minute, func(r *WaitingRole) {
		r.Record, r.Reason, r.RecordAt = "declined", "the start was refused: password=hunter2hunter2", waitNow
	})
	in.Roles = append(in.Roles, WaitingRole{Role: "ghost", Entries: []WaitingEntry{waited("1-0", "x", "request", 3*time.Hour)}},
		WaitingRole{Role: "young", Entries: []WaitingEntry{waited("9-0", "y", "request", time.Minute)}})
	want := Outcome{Status: Warn, Detail: "docs is not running: 1 request waits, the oldest for 11m: its reason cannot be shown: see the dispatcher log; " +
		"ghost is not running: 1 request waits, the oldest for 3h: not a role of this team"}
	if out := EvaluatePopWaiting(in); !reflect.DeepEqual(out, want) {
		t.Errorf("got  %+v\nwant %+v", out, want)
	}
}
