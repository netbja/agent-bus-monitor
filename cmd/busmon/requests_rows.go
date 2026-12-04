package main

import (
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The threads' keys and facts: Now's thread rows, the request page and the
// x key read them (busmon-three-tabs §9: the Requests view is gone).

const (
	reqKindWidth = 106 // the row width from which the kind is spelled out (a 120-column screen)
	reqWaitShown = 2   // "you wait on": the person's newest messages shown before "+ N older"
)

func padLeft(s string, n int) string {
	if w := Width(s); w < n {
		return strings.Repeat(" ", n-w) + s
	}
	return s
}

// threadKey is a thread's list key.
func threadKey(th reqThread) string {
	if th.Request != nil {
		return th.ID // "req:<task>"
	}
	return "thr:" + th.ID
}

// reqNoticesKey is the one line every notice folds into; Enter shows their
// groups in place, each opened or closed (d) as a group.
const reqNoticesKey = "ntc:all"

// requestInput is the view's facts from the snapshot: the retained cmd
// stream, the board, every open gate, each agent's delivery cursor and hold.
func (m *Model) requestInput() reqInput { return requestInputOf(m.snap, m.cfg.self, m.now) }

// requestInputOf is the Requests view's input from a poll's snapshot.
func requestInputOf(s snapshot, self string, now time.Time) reqInput {
	in := reqInput{cmds: s.cmdHistory, reqs: s.requests, questions: openQuestionCount(s.asks), asks: reqAsks(s.asks), plans: planLinks(s.planState), self: self, now: now,
		gates: map[string]map[string]string{}, delivery: map[string]reqDelivery{}, held: map[string]bool{}, waits: map[string]string{}}
	for _, r := range s.requests {
		if w := waitsTag(r, s.agents); w != "" {
			in.waits[r.Task] = w
		}
	}
	for n, a := range s.agents {
		if len(a.gates) > 0 {
			in.gates[n] = a.gates
		}
		if a.held {
			in.held[n] = true
		}
		if a.deliveryOK {
			in.delivery[n] = reqDelivery{lastDelivered: a.delivered, pending: a.pendingIDs}
		}
	}
	if len(s.personGates) > 0 && in.gates[self] == nil {
		in.gates[self] = s.personGates
	}
	return in
}

// reqAsks are the open asks as the view lists them, owed by the person.
func reqAsks(asks []bus.Ask) []reqAsk {
	var out []reqAsk
	for _, a := range openAsks(asks) {
		out = append(out, reqAsk{ID: a.ID, From: a.From, Title: a.Title, Open: a.Open(), At: time.UnixMilli(a.CreatedAt)})
	}
	return out
}

// olderKey is a "you wait on" group's "+ N older" row: the group's whole
// identity, so two groups to one recipient (directives, challenges) never share it.
func olderKey(g reqGroup) string { return "older:" + g.Key() }

// olderThreads are the threads behind an older row.
func olderThreads(v reqView, key string) []reqThread {
	for _, g := range v.groups[secWait] {
		if olderKey(g) == key {
			return g.Threads[min(reqWaitShown, len(g.Threads)):]
		}
	}
	return nil
}

// reqRowKey is a Requests row that stands for threads.
func reqRowKey(key string) bool {
	if key == reqNoticesKey { // every notice at once: d never closes them all
		return false
	}
	for _, p := range []string{"thr:", "grp:", "ntc:", "older:"} {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

// reqThreadsOf are the threads a Requests row stands for.
func (m *Model) reqThreadsOf(key string) []reqThread {
	v := requestGroups(m.requestInput())
	if strings.HasPrefix(key, "older:") {
		return olderThreads(v, key)
	}
	var out []reqThread
	if key == reqNoticesKey {
		for _, g := range v.groups[secNotices] {
			out = append(out, g.Threads...)
		}
		return out
	}
	for s := secOwed; s < secFolded; s++ {
		for _, g := range v.groups[s] {
			if key == g.Key() || key == "ntc:"+g.Key() {
				return g.Threads
			}
			for _, th := range g.Threads {
				if threadKey(th) == key {
					out = append(out, th)
				}
			}
		}
	}
	for _, th := range v.folded {
		if threadKey(th) == key {
			out = append(out, th)
		}
	}
	return out
}
