package health

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"
)

// idle-implementer (spec docs/superpowers/specs/2026-11-08-idle-implementer-design.md,
// the person's answers 2026-11-08: 15 minutes, a role with the implement
// skill, requests only): an implementer passed over while a request waits for
// it, a hole team-stall and review-queue cannot see (they need the whole team
// idle). Pure; the reader is stallReader.idleImplementer.
//
// The idle clock is the agent's {p}:agents state time (bus.EffectiveState),
// which a turn's end restarts where turn hooks run: an implementer that takes
// a turn, even a short one answering a wake, is not passed over for the next
// idle_after (foureyes; intended). One episode is an implementer and its
// requested set: idle, then working, then idle again on the same set never
// wakes master twice, as review-queue's episodes.

// IdleImplementerInput is everything idle-implementer judges from.
type IdleImplementerInput struct {
	Now          time.Time
	After        time.Duration // dispatch.idle_after; 0 = off
	ReadErr      string
	Agents       []StallAgent
	Implementers []string            // the roles with the implement skill
	Held         map[string]string   // agent -> why it is held: "quota" (its provider's) or "login" (its own, expired)
	Requested    map[string][]string // target -> its requests in state requested (read or not, never accepted)

	// no-silent-wait S3 (docs/superpowers/specs/2026-12-19-no-silent-wait-plan.md §2 S3):
	// the accepted requests and what proves a word since their accept.
	Accepted    map[string][]AcceptedTask // target -> its requests in state accepted
	LastWrite   map[string]int64          // agent -> ms of its latest own write: a declared status (DeclaredTS), a report, a cmd
	HistoryFrom int64                     // ms of the latest of the cmd and report streams' oldest retained entries; 0: nothing retained
	Aside       map[string]string         // agent -> why the ladder leaves it alone: "armed", "hand-off declared", "parked"
	Woke        map[string]WokeMark       // {p}:quota mark -> the episode it holds and its :at (ms, 0 unknown)
}

// AcceptedTask is a request in state accepted: its task and the board
// entry's Updated (unix seconds; every transition rewrites it).
type AcceptedTask struct {
	Task string
	At   int64
}

// WokeMark is a once-mark of {p}:quota: the episode last sent under it and
// when (its <mark>:at, ms; 0 when unknown).
type WokeMark struct {
	Episode string
	At      int64
}

// requestsShown is how many requested tasks the detail names.
const requestsShown = 3

// passedOver is one implementer the check warns for.
type passedOver struct {
	name     string
	idle     time.Duration
	declared time.Time      // the idle clock's start
	tasks    []string       // requested, sorted
	accepted []AcceptedTask // accepted with no word since, by task
}

// EvaluateIdleImplementer: an implementer idle for After, its pane not busy,
// not held, with a request addressed to it in state requested, is a warn in
// hand by master; anything else is OK with its reason.
func EvaluateIdleImplementer(in IdleImplementerInput) Outcome {
	switch {
	case in.After <= 0:
		return Outcome{Status: Unknown, Detail: "off (idle_after = 0)"}
	case in.ReadErr != "":
		return Outcome{Status: Unknown, Detail: truncateDetail(in.ReadErr)}
	case len(in.Implementers) == 0:
		return Outcome{Status: OK, Detail: "no role has the implement skill"}
	}
	over, reason := passedOverOf(in)
	if len(over) == 0 {
		return Outcome{Status: OK, Detail: truncateDetail(reason)}
	}
	parts := make([]string, len(over))
	for i, o := range over {
		p := o.name + " idle " + minutes(o.idle)
		if len(o.tasks) > 0 {
			p += "; requested: " + taskList(o.tasks)
		}
		if len(o.accepted) > 0 {
			p += "; accepted, no word since: " + taskList(acceptedNames(o.accepted))
		}
		parts[i] = p
	}
	return Outcome{Status: Warn, Detail: truncateDetail(strings.Join(parts, "; "))}
}

// passedOverOf are the implementers passed over, by name; reason is the
// first implementer's why not, when none is.
func passedOverOf(in IdleImplementerInput) ([]passedOver, string) {
	var over []passedOver
	reason := ""
	why := func(s string) {
		if reason == "" {
			reason = s
		}
	}
	agents := slices.Clone(in.Agents)
	slices.SortFunc(agents, func(a, b StallAgent) int { return strings.Compare(a.Name, b.Name) })
	for _, a := range agents {
		if !slices.Contains(in.Implementers, a.Name) || a.Dormant {
			continue
		}
		idle := in.Now.Sub(a.DeclaredAt)
		tasks := slices.Sorted(slices.Values(in.Requested[a.Name]))
		switch {
		case a.State != "idle":
			why(a.Name + " " + a.State)
			continue
		case idle < in.After:
			why(fmt.Sprintf("%s idle only %s", a.Name, minutes(idle)))
			continue
		case a.Pane == PaneBusy:
			why(a.Name + " busy (not declared)")
			continue
		case in.Held[a.Name] == "login":
			why(a.Name + " held: its login expired")
			continue
		case in.Held[a.Name] != "":
			why(a.Name + " held by its quota")
			continue
		}
		accepted, aWhy := silentAccepted(in, a.Name)
		switch {
		case len(tasks) == 0 && len(accepted) == 0 && aWhy != "":
			why(aWhy)
		case len(tasks) == 0 && len(accepted) == 0:
			why("nothing requested for " + a.Name)
		default:
			over = append(over, passedOver{a.Name, idle, a.DeclaredAt, tasks, accepted})
		}
	}
	if reason == "" {
		reason = "no implementer registered"
	}
	return over, reason
}

// silentAccepted are name's accepted tasks with no word of its own since
// their accept, by task; why says why none is, when it holds some. A write
// counts as since only in a later second than the accept's: the board keeps
// seconds, the writes milliseconds (foureyes' N1), and a write in the
// accept's own second may precede it. History that does not reach an
// accept's second (its oldest retained entry is in a later one) proves
// nothing: that task is not judged silent.
func silentAccepted(in IdleImplementerInput, name string) ([]AcceptedTask, string) {
	held := slices.Clone(in.Accepted[name])
	if len(held) == 0 {
		return nil, ""
	}
	slices.SortFunc(held, func(a, b AcceptedTask) int { return strings.Compare(a.Task, b.Task) })
	if why := in.Aside[name]; why != "" {
		return nil, name + " " + why
	}
	var out []AcceptedTask
	why := ""
	for _, t := range held {
		switch {
		case in.LastWrite[name]/1000 > t.At:
			if why == "" {
				why = name + " spoke since accepting " + t.Task
			}
		case in.HistoryFrom/1000 > t.At: // a write in the accept's second is no word since (above): history reaching it is enough
			if why == "" {
				why = name + ": history does not reach " + t.Task + "'s accept"
			}
		default:
			out = append(out, t)
		}
	}
	return out, why
}

// acceptedNames are the tasks' names, in order.
func acceptedNames(ts []AcceptedTask) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Task
	}
	return out
}

// taskList names at most requestsShown tasks, then +N.
func taskList(tasks []string) string {
	if len(tasks) <= requestsShown {
		return strings.Join(tasks, ", ")
	}
	return fmt.Sprintf("%s +%d", strings.Join(tasks[:requestsShown], ", "), len(tasks)-requestsShown)
}

// IdleImplementerWakes: while idle-implementer warns, one waking directive to
// master per implementer passed over, once per episode (the implementer and
// its sorted requested ids).
func IdleImplementerWakes(in IdleImplementerInput, master string) []StallWake {
	if EvaluateIdleImplementer(in).Status != Warn {
		return nil
	}
	over, _ := passedOverOf(in)
	out := make([]StallWake, 0, len(over))
	for _, o := range over {
		if len(o.tasks) == 0 {
			continue
		}
		sum := sha256.Sum256([]byte(o.name + "\n" + strings.Join(o.tasks, "\n")))
		out = append(out, StallWake{Mark: "stall-implementer:" + o.name, Episode: hex.EncodeToString(sum[:8]), Target: master,
			Text: fmt.Sprintf("Stall guard: %s idle %s while requested for it: %s. Dispatch the next independent item (no stacked PRs: one PR per step from origin/<base>), or tell %s why it waits.",
				o.name, minutes(o.idle), taskList(o.tasks), o.name)})
	}
	return out
}

// The marks of the accepted ladder, one each per agent (one {p}:quota field
// holds one episode).
const (
	AcceptedAgentMark  = "stall-accepted:"
	AcceptedMasterMark = "stall-accepted-master:"
	AcceptedPersonMark = "stall-accepted-person:"
)

// AcceptedIdleActs (no-silent-wait S3, §6 D2): while idle-implementer warns,
// each implementer holding accepted tasks with no word since climbs one
// ladder per episode (the agent and its tasks with their accept times):
// rung 1, a waking directive to the agent; rung 2, one period after rung 1's
// time, master; rung 3, one period after rung 2's, the person (two periods
// after rung 1 when there is no master to wake, or the agent is it). The
// wakes are sent with FencedCmdOnceAt, whose <mark>:at times the next rung;
// the bus scripts keep each to once per episode.
func AcceptedIdleActs(in IdleImplementerInput, master string) ([]StallWake, []PersonNotice) {
	if EvaluateIdleImplementer(in).Status != Warn {
		return nil, nil
	}
	over, _ := passedOverOf(in)
	var wakes []StallWake
	var notices []PersonNotice
	for _, o := range over {
		if len(o.accepted) == 0 {
			continue
		}
		var key strings.Builder
		key.WriteString(o.name)
		for _, t := range o.accepted {
			fmt.Fprintf(&key, "\n%s@%d", t.Task, t.At)
		}
		sum := sha256.Sum256([]byte(key.String()))
		ep := hex.EncodeToString(sum[:8])
		names := taskList(acceptedNames(o.accepted))
		first, at := o.accepted[0].Task, time.Unix(o.accepted[0].At, 0).Local().Format("15:04")
		since := func(mark string) (time.Duration, bool) {
			w := in.Woke[mark]
			if w.Episode != ep || w.At <= 0 {
				return 0, false
			}
			return in.Now.Sub(time.UnixMilli(w.At)), true
		}
		r1, r2, r3 := AcceptedAgentMark+o.name, AcceptedMasterMark+o.name, AcceptedPersonMark+o.name
		hasMaster := master != "" && master != o.name
		person := func(who string) {
			notices = append(notices, PersonNotice{r3, ep, fmt.Sprintf(
				"Stall guard: %s holds %s, accepted %s, and has said nothing since; %s woken and nothing moved. Look at its pane: agentbus screen %s.",
				o.name, names, at, who, o.name)})
		}
		woke1, sent1 := since(r1)
		switch {
		case in.Woke[r1].Episode != ep:
			wakes = append(wakes, StallWake{Mark: r1, Episode: ep, Target: o.name, Text: fmt.Sprintf(
				"Stall guard: you hold %s, accepted %s, idle since %s: continue it, agentbus request review %s, or agentbus request block %s <reason>.",
				names, at, o.declared.Local().Format("15:04"), first, first)})
		case !hasMaster:
			if sent1 && woke1 >= 2*in.After {
				person("it was")
			}
		case in.Woke[r2].Episode != ep:
			if sent1 && woke1 >= in.After {
				wakes = append(wakes, StallWake{Mark: r2, Episode: ep, Target: master, Text: fmt.Sprintf(
					"Stall guard: %s holds %s, accepted %s, was woken %s ago and is idle again with no word since: look at its pane (agentbus screen %s), then re-dispatch the task or ask the person.",
					o.name, names, at, minutes(woke1), o.name)})
			}
		default:
			if woke2, sent2 := since(r2); sent2 && woke2 >= in.After {
				person("it and " + master + " were")
			}
		}
	}
	return wakes, notices
}
