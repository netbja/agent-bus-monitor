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
	type want struct{ close, block string } // block: the reason, "" none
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
		{"running, the accepting process: left", oReq("accepted", bus.RequestInfo{Delivered: oLink, AcceptedBy: ab}), &snap, health.PresenceRunning, "", merged, want{}},
		{"resumed (new pid, same session): left", oReq("accepted", bus.RequestInfo{Delivered: oLink, AcceptedBy: &bus.AcceptedBy{PID: 41, PIDStart: 4, Session: "s1"}}), &snap, health.PresenceRunning, "", merged, want{}},
		{"running, no accepted_by: left", oReq("accepted", bus.RequestInfo{Delivered: oLink}), &snap, health.PresenceRunning, "", merged, want{}},
		{"parked: left", oReq("accepted", bus.RequestInfo{Delivered: oLink}), &snap, health.PresenceParked, "", merged, want{}},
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
		{"parked, another session: left", oReq("accepted", bus.RequestInfo{Delivered: oLink, AcceptedBy: &bus.AcceptedBy{PID: 41, PIDStart: 4, Session: "s0"}}), &snap, health.PresenceParked, "", merged, want{}},
		{"another pid, no session recorded: left", oReq("accepted", bus.RequestInfo{Delivered: oLink, AcceptedBy: &bus.AcceptedBy{PID: 41, PIDStart: 4}}), &snap, health.PresenceRunning, "", merged, want{}},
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
		acts := judgeOrphans(map[string]bus.BoardEntry{"t": c.e}, snaps, pres, c.merged)
		var got want
		for _, a := range acts {
			if a.close != nil {
				got.close = a.task
			} else {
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
