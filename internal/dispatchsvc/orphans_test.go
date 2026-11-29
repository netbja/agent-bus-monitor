package dispatchsvc

import (
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
)

// cleaning-up-agents §8.1, §8.3, §8.4 (step 4b): which open requests the
// merge queue's pass closes on their delivery link (the owner gone) or
// blocks (the owner lost, no link that holds), and which it leaves.

const oHead = "1111111111111111111111111111111111111111"

func oReq(state string, r bus.RequestInfo) bus.BoardEntry {
	r.Target = "coder"
	return bus.BoardEntry{Owner: "coder", State: state, Request: &r}
}

var oLink = &bus.DeliveredLink{PR: 7, Head: oHead, Branch: "coder/t", Base: "dev"}

func TestJudgeOrphans(t *testing.T) {
	snap := bus.AgentSnapshot{PID: 42, PIDStart: 5, TS: 9, IdentSession: "s1"}
	ab := &bus.AcceptedBy{PID: 42, PIDStart: 5, Session: "s1"}
	merged := func(bus.DeliveredLink) (bool, bool) { return true, true }
	open := func(bus.DeliveredLink) (bool, bool) { return false, true }
	unknown := func(bus.DeliveredLink) (bool, bool) { return false, false }
	type want struct{ close, block, flag string } // block: the reason, "" none; flag: delivery or name
	for _, c := range []struct {
		name     string
		e        bus.BoardEntry
		snap     *bus.AgentSnapshot // nil: no registration
		presence string
		reason   string
		merged   func(bus.DeliveredLink) (bool, bool)
		want     want
	}{
		{"lost owner, link merged: closed", oReq("accepted", bus.RequestInfo{Delivered: oLink}), &snap, health.PresenceLost, "owns t", merged, want{close: "t"}},
		{"stopped owner, link merged: closed", oReq("review", bus.RequestInfo{Delivered: oLink}), &snap, health.PresenceStopped, "", merged, want{close: "t"}},
		{"no registration, link merged: closed", oReq("accepted", bus.RequestInfo{Delivered: oLink}), nil, "", "", merged, want{close: "t"}},
		{"fresh session, link merged: closed", oReq("accepted", bus.RequestInfo{Delivered: oLink, AcceptedBy: &bus.AcceptedBy{PID: 41, PIDStart: 4, Session: "s0"}}), &snap, health.PresenceRunning, "", merged, want{close: "t"}},
		{"running, the accepting process: flagged", oReq("accepted", bus.RequestInfo{Delivered: oLink, AcceptedBy: ab}), &snap, health.PresenceRunning, "", merged, want{flag: "delivery"}},
		{"resumed (new pid, same session): flagged", oReq("accepted", bus.RequestInfo{Delivered: oLink, AcceptedBy: &bus.AcceptedBy{PID: 41, PIDStart: 4, Session: "s1"}}), &snap, health.PresenceRunning, "", merged, want{flag: "delivery"}},
		{"running, no accepted_by: flagged", oReq("accepted", bus.RequestInfo{Delivered: oLink}), &snap, health.PresenceRunning, "", merged, want{flag: "delivery"}},
		{"parked: flagged", oReq("accepted", bus.RequestInfo{Delivered: oLink}), &snap, health.PresenceParked, "", merged, want{flag: "delivery"}},
		{"review_more, lost: never closed, blocked", oReq("review", bus.RequestInfo{Delivered: oLink, ReviewMore: true}), &snap, health.PresenceLost, "owns t", merged, want{block: "owns t"}},
		{"lost, link not merged: blocked", oReq("accepted", bus.RequestInfo{Delivered: oLink}), &snap, health.PresenceLost, "owns t", open, want{block: "owns t"}},
		{"lost, no link: blocked", oReq("accepted", bus.RequestInfo{}), &snap, health.PresenceLost, "owns t", merged, want{block: "owns t"}},
		{"lost, the PR unread: left", oReq("accepted", bus.RequestInfo{Delivered: oLink}), &snap, health.PresenceLost, "owns t", unknown, want{}},
		{"lost, an unknown read: left", oReq("accepted", bus.RequestInfo{}), &snap, health.PresenceLost, "unknown: owes", merged, want{}},
		{"lost, self-repair relaunching it: left (grace)", oReq("accepted", bus.RequestInfo{}), &snap, health.PresenceLost, "required: self-repair relaunches it", merged, want{}},
		{"stopped, no link: left", oReq("accepted", bus.RequestInfo{}), &snap, health.PresenceStopped, "", merged, want{}},
		{"no registration, no link: left", oReq("accepted", bus.RequestInfo{}), nil, "", "", merged, want{}},
		{"requested: left", oReq("requested", bus.RequestInfo{Delivered: oLink}), &snap, health.PresenceLost, "owns t", merged, want{}},
		{"blocked already: left", oReq("blocked", bus.RequestInfo{}), &snap, health.PresenceLost, "owns t", merged, want{}},
		{"presence not judged: left", oReq("accepted", bus.RequestInfo{Delivered: oLink}), &snap, "", "", merged, want{}},
		{"parked, another session: flagged", oReq("accepted", bus.RequestInfo{Delivered: oLink, AcceptedBy: &bus.AcceptedBy{PID: 41, PIDStart: 4, Session: "s0"}}), &snap, health.PresenceParked, "", merged, want{flag: "delivery"}},
		{"another pid, no session recorded: flagged", oReq("accepted", bus.RequestInfo{Delivered: oLink, AcceptedBy: &bus.AcceptedBy{PID: 41, PIDStart: 4}}), &snap, health.PresenceRunning, "", merged, want{flag: "delivery"}},
		{"fresh session, presence not judged: left", oReq("accepted", bus.RequestInfo{Delivered: oLink, AcceptedBy: &bus.AcceptedBy{PID: 41, PIDStart: 4, Session: "s0"}}), &snap, "", "", merged, want{}},
	} {
		snaps := map[string]bus.AgentSnapshot{}
		pres := map[string]health.PresenceAgent{}
		if c.snap != nil {
			snaps["coder"] = *c.snap
			if c.presence != "" {
				pres["coder"] = health.PresenceAgent{Name: "coder", Presence: c.presence, Reason: c.reason}
			}
		}
		acts := judgeOrphans(map[string]bus.BoardEntry{"t": c.e}, snaps, pres, c.merged, noName)
		var got want
		for _, a := range acts {
			switch {
			case a.flag != "":
				got.flag = a.flag
			case a.close != nil:
				got.close = a.task
			default:
				got.block = a.reason
				if d := c.e.Request.Delivered; (d == nil) != (a.link == nil) || (d != nil && *d != *a.link) {
					t.Errorf("%s: the block's link %+v, read %+v", c.name, a.link, d)
				}
			}
			if a.state != c.e.State || a.owner != "coder" || a.read != bus.OwnerReadOf(snaps, "coder") {
				t.Errorf("%s: act %+v", c.name, a)
			}
		}
		if len(acts) > 1 || got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, acts, c.want)
		}
	}
}

// noName: no approved subject names the task.
func noName(string, int64) (string, bool, bool) { return "", false, true }

const oHead2 = "3333333333333333333333333333333333333333"

// cleaning-up-agents §8.4 (step 4c): the flag. A request whose owner still
// holds it (parked, or on the accepting session) and whose delivery link
// merged, or which has only a name match (an approved subject equal to the
// task, its head in the base, deliver recorded nothing), is flagged to
// master, never closed; a lost owner's is blocked instead.
func TestJudgeOrphansFlagsANameMatch(t *testing.T) {
	snap := bus.AgentSnapshot{PID: 42, PIDStart: 5, TS: 9, IdentSession: "s1"}
	ab := &bus.AcceptedBy{PID: 42, PIDStart: 5, Session: "s1"}
	in := func(string, int64) (string, bool, bool) { return oHead2, true, true }
	out := func(string, int64) (string, bool, bool) { return oHead2, false, true }
	unread := func(string, int64) (string, bool, bool) { return "", false, false }
	open := func(bus.DeliveredLink) (bool, bool) { return false, true }
	reopened := func(h string) *bus.Reopened {
		return &bus.Reopened{ClosedOnMerge: &bus.MergeClose{Head: h, Base: "dev"}, By: "master", Reason: "x"}
	}
	for _, c := range []struct {
		name     string
		e        bus.BoardEntry
		presence string
		named    func(string, int64) (string, bool, bool)
		want     string // the flag's kind, "" none; "block" a block
	}{
		{"running, accepting session, name merged", oReq("accepted", bus.RequestInfo{AcceptedBy: ab}), health.PresenceRunning, in, "name"},
		{"in review, name merged", oReq("review", bus.RequestInfo{AcceptedBy: ab}), health.PresenceRunning, in, "name"},
		{"parked, name merged", oReq("accepted", bus.RequestInfo{}), health.PresenceParked, in, "name"},
		{"stopped, name merged", oReq("accepted", bus.RequestInfo{}), health.PresenceStopped, in, "name"},
		{"lost, name merged: blocked, not flagged", oReq("accepted", bus.RequestInfo{}), health.PresenceLost, in, "block"},
		{"name not merged", oReq("accepted", bus.RequestInfo{AcceptedBy: ab}), health.PresenceRunning, out, ""},
		{"name unread", oReq("accepted", bus.RequestInfo{AcceptedBy: ab}), health.PresenceRunning, unread, ""},
		{"review_more, name merged", oReq("review", bus.RequestInfo{ReviewMore: true}), health.PresenceRunning, in, ""},
		{"a delivery link not merged: the link decides", oReq("accepted", bus.RequestInfo{Delivered: oLink, AcceptedBy: ab}), health.PresenceRunning, in, ""},
		{"reopened on that head", oReq("accepted", bus.RequestInfo{Reopened: reopened(oHead2)}), health.PresenceRunning, in, ""},
		{"reopened on another head", oReq("accepted", bus.RequestInfo{Reopened: reopened(oHead)}), health.PresenceRunning, in, "name"},
		{"requested", oReq("requested", bus.RequestInfo{}), health.PresenceRunning, in, ""},
	} {
		c.e.Request.CreatedAt = 77
		snaps := map[string]bus.AgentSnapshot{"coder": snap}
		pres := map[string]health.PresenceAgent{"coder": {Name: "coder", Presence: c.presence, Reason: "owns t"}}
		var since int64
		named := func(task string, s int64) (string, bool, bool) {
			if task != "t" {
				t.Errorf("%s: named %q", c.name, task)
			}
			since = s
			return c.named(task, s)
		}
		acts := judgeOrphans(map[string]bus.BoardEntry{"t": c.e}, snaps, pres, open, named)
		got := ""
		for _, a := range acts {
			switch {
			case a.flag != "":
				got = a.flag
				if a.flagHead != oHead2 || a.flagPR != 0 || a.presence != c.presence || a.state != c.e.State {
					t.Errorf("%s: flag %+v", c.name, a)
				}
			case a.close == nil:
				got = "block"
			}
		}
		if len(acts) > 1 || got != c.want {
			t.Errorf("%s: %+v, want %q", c.name, acts, c.want)
		}
		if got == "name" && since != 77 {
			t.Errorf("%s: judged since %d, not the request's creation", c.name, since)
		}
	}
	// A delivery link's flag carries its PR and head.
	merged := func(bus.DeliveredLink) (bool, bool) { return true, true }
	acts := judgeOrphans(map[string]bus.BoardEntry{"t": oReq("review", bus.RequestInfo{Delivered: oLink, AcceptedBy: ab})},
		map[string]bus.AgentSnapshot{"coder": snap}, map[string]health.PresenceAgent{"coder": {Name: "coder", Presence: health.PresenceRunning}}, merged, in)
	if len(acts) != 1 || acts[0].flag != "delivery" || acts[0].flagPR != 7 || acts[0].flagHead != oHead || acts[0].presence != health.PresenceRunning {
		t.Fatalf("delivery flag %+v", acts)
	}
}

func TestMergedOpenText(t *testing.T) {
	for _, c := range []struct {
		a    orphanAct
		want string
	}{
		{orphanAct{task: "t", state: "accepted", owner: "coder", presence: "running", flag: "delivery", flagPR: 7, flagHead: oHead, flagBase: "dev"},
			"t (accepted, coder running): its PR #7 merged into dev; close it (agentbus request done t …) or say why it stays open."},
		{orphanAct{task: "t", state: "review", owner: "coder", presence: "parked", flag: "delivery", flagHead: oHead, flagBase: "dev"},
			"t (review, coder parked): its delivered head 11111111 merged into dev; close it (agentbus request done t …) or say why it stays open."},
		{orphanAct{task: "t", state: "accepted", owner: "docs", presence: "", flag: "name", flagHead: oHead2, flagBase: "dev"},
			"t (accepted, docs not registered): head 33333333, approved under its name, merged into dev (deliver recorded no link); close it (agentbus request done t …) or say why it stays open."},
	} {
		if got := mergedOpenText(c.a); got != c.want {
			t.Errorf("got  %q\nwant %q", got, c.want)
		}
	}
}
