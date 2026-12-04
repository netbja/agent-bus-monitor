package main

import (
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// boardStateRole colours a board state (spec §3.5); the word is always shown too.
func boardStateRole(state string) Role {
	switch state {
	case "working":
		return RoleOK
	case "requested":
		return RoleAttention
	case "accepted":
		return RoleAccent
	case "blocked":
		return RoleError
	case "done":
		return RoleDone
	}
	return RoleMuted
}

// boardOpts are what a tracked request's alert reads besides the request:
// the two alert settings (0 off) and the agents' presence.
type boardOpts struct {
	noAccept, noReply time.Duration          // board.no_accept_after, board.no_reply_after
	agents            map[string]*agentState // their presence: an owner lost (cleaning-up-agents §10)
}

// boardAlert is a tracked request's alert and since when, "" when on time
// (views-redesign §3), each naming what it measures from (board-drift §7):
// its body no longer in the stream (body lost, at once, with the request's
// age); sent and not accepted past noAccept (no acceptance … since request);
// accepted, still accepted, with no reply past noReply, counted from the
// newer of the accept and the last report naming it (no reply … since
// accept, or since report, report --task): a request in review waits on its
// reviewers, a blocked one on someone else. A setting at 0 is off; a closed
// request has none.
func boardAlert(r request, now time.Time, o boardOpts) (string, time.Time) {
	if !r.Tracked || !r.waiting() {
		return "", time.Time{}
	}
	if r.Availability == "missing" {
		at := r.Created
		if at.IsZero() {
			at = r.Updated
		}
		return "body lost (request " + humanAge(now.Sub(at)) + ")", at
	}
	if a := o.agents[r.Owner]; a != nil { // cleaning-up-agents §10: someone must act
		if p, _ := presenceOf(a); p == bus.PresenceLost {
			return "owner lost", r.Updated
		}
	}
	if r.Accepted.IsZero() {
		if r.State == "requested" && o.noAccept > 0 && !r.Created.IsZero() && now.Sub(r.Created) >= o.noAccept {
			return "no acceptance " + humanAge(now.Sub(r.Created)) + " since request", r.Created
		}
		return "", time.Time{}
	}
	from, word := r.Accepted, "accept"
	if r.Reported.After(from) {
		from, word = r.Reported, "report"
	}
	if r.State == "accepted" && r.Responded.IsZero() && o.noReply > 0 && now.Sub(from) >= o.noReply {
		return "no reply " + humanAge(now.Sub(from)) + " since " + word, from
	}
	return "", time.Time{}
}

// masterDown says the pilot can act on no request: no entry, or not running
// (its terminal gone from the holder: lost, stopped or parked,
// cleaning-up-agents §3). Self-repair relaunches it; busmon asks nothing of
// anyone (views-redesign §3, Q8).
func masterDown(agents map[string]*agentState, pilot string) bool {
	a := agents[pilot]
	if a == nil {
		return true
	}
	p, _ := presenceOf(a)
	return p != bus.PresenceRunning
}
