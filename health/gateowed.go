package health

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// gate-owed (docs/superpowers/specs/2026-12-19-no-silent-wait-plan.md §2
// S2, §6 D1-D3): an open 4-eyes gate always has a live reviewer. Each gate
// older than one period (dispatch.quiet_after) climbs a ladder chosen by its
// reviewer's state: the reviewer (or auto-pop) at 1x, master at 2x, the person
// at 3x. Pure: the reader is stallReader.gateOwed, the acts stallWake's.

// The {p}:quota marks of the three rungs, per reviewer (+ the reviewer's
// name); each holds its episode, the agent and master rungs their :at.
const (
	GateOwedAgentMark  = "gate-owed:"
	GateOwedMasterMark = "gate-owed-master:"
	GateOwedPersonMark = "gate-owed-person:"
)

// OwedGate is one open gate.
type OwedGate struct {
	Reviewer, Ref, Subject, Author string // Subject "" when the challenge named none; Author the challenger
	// At is its challenge entry's time; zero when the entry is no longer
	// retained (older than the cmd history), and ChallengeID "" then.
	At          time.Time
	ChallengeID string
	// Delivered: the reviewer read the challenge (neither unread nor
	// pending), or it is no longer retained. It gates rung 1 of the idle row
	// only (an unread challenge is the ordinary wake's); the gate is owed
	// either way (foureyes r1 F1).
	Delivered bool
}

// GateReviewer is what the ladder knows of a reviewer owing a gate.
type GateReviewer struct {
	Registered bool      // a snapshot in {p}:agents
	Gone       bool      // registered, its pane gone (the dispatcher's inspection)
	State      string    // declared: working, idle, waiting, blocked, done, ""
	DeclaredAt time.Time // the declaration's time
	Armed      bool      // a receiver lease
	Held       string    // its provider's quota or its login held: the reason; "" none
	// RetiredBy is the ledger's last retire of an unregistered role:
	// "dispatch" (a pop judged done) or "other" (master, the person); ""
	// when no retire is its last entry.
	RetiredBy  string
	AutoPopAny bool // its auto_pop is "any"
	// The auto-pop record ({p}:autopop rec:<role>): state, reason, time.
	AutoPopState, AutoPopReason string
	AutoPopAt                   time.Time
	Doing                       string    // S2a's words, for a live pane; "" when not read
	Stuck                       time.Time // attention.ScreenStuck holds: the screen still since; zero when it does not
	Prompt                      bool      // attention.PromptBlocked holds
	ReadySince                  time.Time // the observation reads the client ready (idle) since; zero otherwise
}

// GateOwedInput is everything gate-owed judges from.
type GateOwedInput struct {
	Now       time.Time
	After     time.Duration // dispatch.quiet_after: one period; 0 = off
	ReadErr   string
	Gates     []OwedGate
	Reviewers map[string]GateReviewer
	Woke      map[string]WokeMark // {p}:quota mark (+ reviewer) -> its episode and :at
}

// GateStart is a dispatcher-retired reviewer the dispatch loop may start
// (auto-pop on an old open gate, §6 D1): its oldest gate's challenge.
type GateStart struct {
	ChallengeID, Author, Ref string
}

// the ladder's rows (§2 S2's table)
const (
	rowIdle     = "idle"     // live, idle, not armed: a directive at 1x
	rowWorking  = "working"  // declares working (waiting, blocked), or armed: never nudged
	rowGone     = "gone"     // registered, its pane gone
	rowHeld     = "held"     // its quota or login held: the dispatcher types nothing
	rowAutoPop  = "autopop"  // retired by the dispatcher, auto_pop any: auto-pop at 1x
	rowDeparted = "departed" // retired by master or the person, auto_pop off, or not running
	rowStuck    = "stuck"    // the stuck rule's
	rowPrompt   = "prompt"   // the prompt rule's
)

func gateRow(r GateReviewer) string {
	switch {
	case !r.Registered && r.RetiredBy == "dispatch" && r.AutoPopAny:
		return rowAutoPop
	case !r.Registered:
		return rowDeparted
	case r.Prompt:
		return rowPrompt
	case !r.Stuck.IsZero():
		return rowStuck
	case r.Gone:
		return rowGone
	case r.Held != "":
		return rowHeld
	case r.Armed || r.State == "working" || r.State == "waiting" || r.State == "blocked":
		return rowWorking
	}
	return rowIdle
}

// owedGate is one reviewer's ladder input: its owed gates, oldest first.
type owedSet struct {
	reviewer string
	rev      GateReviewer
	row      string
	gates    []OwedGate
}

// oldGate is an age past every period: a challenge older than the history.
const oldGate = 1000 * time.Hour

func (in GateOwedInput) age(g OwedGate) time.Duration {
	if g.At.IsZero() {
		return oldGate
	}
	return in.Now.Sub(g.At)
}

// owedSets are the reviewers owing a gate older than one period, by name,
// its challenge read or not (delivery gates rung 1 alone, GateOwedActs).
func owedSets(in GateOwedInput) []owedSet {
	by := map[string]*owedSet{}
	for _, g := range in.Gates {
		rev := in.Reviewers[g.Reviewer]
		row := gateRow(rev)
		if in.age(g) < in.After {
			continue
		}
		s := by[g.Reviewer]
		if s == nil {
			s = &owedSet{reviewer: g.Reviewer, rev: rev, row: row}
			by[g.Reviewer] = s
		}
		s.gates = append(s.gates, g)
	}
	out := make([]owedSet, 0, len(by))
	for _, s := range by {
		sort.Slice(s.gates, func(i, j int) bool {
			if ai, aj := in.age(s.gates[i]), in.age(s.gates[j]); ai != aj {
				return ai > aj
			}
			return s.gates[i].Ref < s.gates[j].Ref
		})
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].reviewer < out[j].reviewer })
	return out
}

// gateEpisode is reviewer's ladder episode: its owed gates' refs. A new gate
// is a new episode; "" when it owes none.
func gateEpisode(in GateOwedInput, reviewer string) string {
	for _, s := range owedSets(in) {
		if s.reviewer == reviewer {
			return setEpisode(s)
		}
	}
	return ""
}

func setEpisode(s owedSet) string {
	refs := make([]string, len(s.gates))
	for i, g := range s.gates {
		refs[i] = g.Ref
	}
	sort.Strings(refs)
	sum := sha256.Sum256([]byte(s.reviewer + "\n" + strings.Join(refs, "\n")))
	return hex.EncodeToString(sum[:8])
}

func subjectOf(g OwedGate) string {
	if g.Subject == "" {
		return "no subject"
	}
	return g.Subject
}

// rowWords say why the ladder is where it is.
func rowWords(s owedSet) string {
	r := s.rev
	switch s.row {
	case rowIdle:
		if r.DeclaredAt.IsZero() {
			return "declared idle"
		}
		return "declared idle since " + r.DeclaredAt.Local().Format("15:04")
	case rowWorking:
		switch {
		case r.Armed:
			return "armed"
		case !r.ReadySince.IsZero() && r.State == "working":
			return "client ready since " + r.ReadySince.Local().Format("15:04") + ", declares working"
		}
		return "declares " + r.State
	case rowGone:
		return "its pane is gone"
	case rowHeld:
		return r.Held
	case rowAutoPop:
		if r.AutoPopState == "declined" || r.AutoPopState == "failed" {
			return "retired by the dispatcher; auto-pop " + r.AutoPopState + ": " + r.AutoPopReason
		}
		return "retired by the dispatcher; auto-pop starts it"
	case rowDeparted:
		switch r.RetiredBy {
		case "other":
			return "retired by master or the person: never started again by itself"
		case "dispatch":
			return "retired by the dispatcher, auto_pop off"
		}
		return "not running"
	case rowStuck:
		return "handed to the stuck rule (screen still since " + r.Stuck.Local().Format("15:04") + ")"
	case rowPrompt:
		return "handed to the prompt rule (its client asks something)"
	}
	return ""
}

// EvaluateGateOwed: a gate older than one period is a warn, in hand by
// master; each reviewer's line names its gates, their ages and its row.
func EvaluateGateOwed(in GateOwedInput) Outcome {
	switch {
	case in.After <= 0:
		return Outcome{Status: Unknown, Detail: "off (quiet_after = 0)"}
	case in.ReadErr != "":
		return Outcome{Status: Unknown, Detail: truncateDetail(in.ReadErr)}
	}
	sets := owedSets(in)
	if len(sets) == 0 {
		return Outcome{Status: OK, Detail: "no gate owed"}
	}
	lines := make([]string, len(sets))
	for i, s := range sets {
		names := make([]string, len(s.gates))
		for j, g := range s.gates {
			when := "no longer retained"
			if !g.At.IsZero() {
				when = minutes(in.age(g))
			}
			names[j] = fmt.Sprintf("%s (%s)", subjectOf(g), when)
		}
		line := fmt.Sprintf("%s owes %s: %s", s.reviewer, strings.Join(names, ", "), rowWords(s))
		if s.row == rowStuck || s.row == rowPrompt {
			line = fmt.Sprintf("%s owes %s: %s: %s", s.reviewer, strings.Join(names, ", "), s.reviewer, rowWords(s))
		}
		lines[i] = line
	}
	return Outcome{Status: Warn, Detail: truncateDetail(strings.Join(lines, "; "))}
}

// GateOwedStarts are the dispatcher-retired reviewers with auto_pop any whose
// oldest owed gate's challenge is retained: the dispatch loop starts each
// through auto-pop (its caps and the person's hold apply there).
func GateOwedStarts(in GateOwedInput) map[string]GateStart {
	if EvaluateGateOwed(in).Status != Warn {
		return nil
	}
	out := map[string]GateStart{}
	for _, s := range owedSets(in) {
		if s.row != rowAutoPop {
			continue
		}
		for _, g := range s.gates {
			if g.ChallengeID != "" {
				out[s.reviewer] = GateStart{ChallengeID: g.ChallengeID, Author: g.Author, Ref: g.Ref}
				break
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// gateList names a set's gates for a rung: "gate <ref> (<subject>, from <author>)".
func gateList(s owedSet, since bool, in GateOwedInput) string {
	out := make([]string, len(s.gates))
	for i, g := range s.gates {
		if since {
			when := "before the cmd history"
			if !g.At.IsZero() {
				when = g.At.Local().Format("15:04")
			}
			out[i] = fmt.Sprintf("gate %s (%s, from %s, open since %s)", g.Ref, subjectOf(g), g.Author, when)
			continue
		}
		out[i] = fmt.Sprintf("gate %s (%s, from %s)", g.Ref, subjectOf(g), g.Author)
	}
	return strings.Join(out, ", ")
}

// GateOwedActs is what one pass owes, per reviewer and episode: rung 1, a
// waking directive to an idle reviewer that read its challenges (the idle
// row only, an unread challenge left to the ordinary wake: auto-pop's start
// is the loop's); rung 2, master: one period after rung 1, or at 2x for a row
// with none (a dispatcher-retired reviewer at once on a decline not older
// than its gate, or a challenge no longer retained); rung 3, the person one period
// after master (two after rung 1, or 3x, with no master). The stuck and
// prompt rows send nothing: their own rules hold the reviewer.
func GateOwedActs(in GateOwedInput, master string) ([]StallWake, []PersonNotice) {
	if EvaluateGateOwed(in).Status != Warn {
		return nil, nil
	}
	var wakes []StallWake
	var notices []PersonNotice
	for _, s := range owedSets(in) {
		if s.row == rowStuck || s.row == rowPrompt {
			continue
		}
		r, ep := s.reviewer, setEpisode(s)
		age := in.age(s.gates[0])
		since := func(mark string) (time.Duration, bool) {
			w := in.Woke[mark]
			if w.Episode != ep || w.At <= 0 {
				return 0, false
			}
			return in.Now.Sub(time.UnixMilli(w.At)), true
		}
		m1, m2, m3 := GateOwedAgentMark+r, GateOwedMasterMark+r, GateOwedPersonMark+r
		hasMaster := master != "" && master != r
		// Rung 1 is the idle row's, once every owed challenge is read: an
		// unread one is the ordinary wake's to deliver (master at 2x then).
		hasR1 := s.row == rowIdle && allDelivered(s.gates)
		doing := ""
		if s.rev.Doing != "" {
			doing = " " + s.rev.Doing + "."
		}
		woke1, sent1 := since(m1)
		due2 := age >= 2*in.After
		switch {
		case hasR1:
			due2 = sent1 && woke1 >= in.After
		case s.row == rowAutoPop:
			declined := (s.rev.AutoPopState == "declined" || s.rev.AutoPopState == "failed") && !s.rev.AutoPopAt.Before(s.gates[0].At)
			due2 = due2 || declined || s.gates[0].ChallengeID == ""
		}
		first := s.gates[0].Ref
		person := func(who string) {
			act := "Look at its pane: agentbus screen " + r + "."
			if !s.rev.Registered {
				act = "Start it (agentbus pop " + r + ") or close the gate (agentbus gate close " + r + " " + first + " --note <why>)."
			}
			notices = append(notices, PersonNotice{m3, ep, fmt.Sprintf("Stall guard: %s owes %s, %s; %s woken and nothing moved.%s %s",
				r, gateList(s, true, in), rowWords(s), who, doing, act)})
		}
		switch {
		case hasR1 && in.Woke[m1].Episode != ep:
			wakes = append(wakes, StallWake{Mark: m1, Episode: ep, Target: r, Text: "Stall guard: " + gateList(s, true, in) +
				" is open: run agentbus gate " + r + ", then verdict, or verdict inconclusive with why."})
		case !hasMaster:
			switch {
			case hasR1 && sent1 && woke1 >= 2*in.After:
				person("it was")
			case !hasR1 && age >= 3*in.After:
				person("nobody was")
			}
		case in.Woke[m2].Episode != ep:
			if !due2 {
				continue
			}
			wakes = append(wakes, StallWake{Mark: m2, Episode: ep, Target: master, Text: masterRung(s, in, woke1, doing)})
		default:
			if woke2, sent2 := since(m2); sent2 && woke2 >= in.After {
				person("it and " + master + " were")
			}
		}
	}
	return wakes, notices
}

// allDelivered: the reviewer read every one of gates' challenges.
func allDelivered(gates []OwedGate) bool {
	for _, g := range gates {
		if !g.Delivered {
			return false
		}
	}
	return true
}

// masterRung is rung 2's text: the gates, the row, what the reviewer is doing
// (S2a) and master's commands.
func masterRung(s owedSet, in GateOwedInput, woke1 time.Duration, doing string) string {
	r, first := s.reviewer, s.gates[0].Ref
	head := fmt.Sprintf("Stall guard: %s owes %s, %s;", r, gateList(s, true, in), rowWords(s))
	closeIt := "agentbus gate close " + r + " " + first + " --note <why>"
	switch s.row {
	case rowIdle:
		return fmt.Sprintf("%s it was woken %s ago and has not answered.%s Look at its pane (agentbus screen %s), re-challenge it, or close the gate (%s).",
			head, minutes(woke1), doing, r, closeIt)
	case rowAutoPop:
		why := "it is still not running"
		if s.gates[0].ChallengeID == "" {
			why = "its challenge is no longer retained, so auto-pop cannot start it"
		}
		return fmt.Sprintf("%s %s. Start it (agentbus pop %s) or close the gate (%s).", head, why, r, closeIt)
	case rowDeparted:
		return fmt.Sprintf("%s nothing starts it. Start it (agentbus pop %s) or close the gate (%s).", head, r, closeIt)
	case rowGone:
		return fmt.Sprintf("%s no repair brought it back. Start it (agentbus pop %s) or close the gate (%s).", head, r, closeIt)
	}
	return fmt.Sprintf("%s no answer for %s.%s Look at its pane (agentbus screen %s), then ask it, or close the gate (%s).",
		head, minutes(in.age(s.gates[0])), doing, r, closeIt)
}

// DoingFacts are S2a's two facts about a reviewer's live pane, as read.
type DoingFacts struct {
	Client        string // the snapshot's client: claude-code has a transcript reader
	SessionProved bool   // a session proved with its process (PID and IdentSession)
	UsageRead     bool   // a {p}:usage row exists for it
	LastTool      string
	LastToolTS    int64
	ObsFresh      bool  // the observation is fresh
	OwnPID        bool  // of the snapshot's process
	ObsAt         int64 // the observation's time (ms)
	ScreenSince   int64 // its screen still since (ms); 0 with no settled screen
}

// usageTool revalidates the name read back from {p}:usage, an agent-writable
// hash: the collector's pattern.
var usageTool = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,80}$`)

// ReviewerDoing is S2a's line: "<reviewer>: last tool <name> at <hh:mm>; last
// output <age> ago", each fact not read said with its reason.
func ReviewerDoing(reviewer string, f DoingFacts) string {
	var tool string
	switch {
	case f.Client != "claude-code":
		client := f.Client
		if client == "" {
			client = "an unknown client"
		}
		tool = "last tool unknown (no transcript for " + client + ")"
	case !f.SessionProved:
		tool = "last tool unknown (session not proved)"
	case !f.UsageRead:
		tool = "last tool unknown (no usage read yet)"
	case f.LastToolTS == 0 && f.LastTool == "":
		tool = "last tool none in the transcript's tail"
	case !usageTool.MatchString(f.LastTool):
		tool = "last tool unknown (name not readable)"
	default:
		tool = "last tool " + f.LastTool + " at " + time.UnixMilli(f.LastToolTS).Local().Format("15:04")
	}
	var out string
	switch {
	case !f.ObsFresh || !f.OwnPID:
		out = "last output unknown (no fresh reading)"
	case f.ScreenSince == 0:
		out = "output moving"
	default:
		out = "last output " + minutes(time.Duration(f.ObsAt-f.ScreenSince)*time.Millisecond) + " ago"
	}
	return reviewer + ": " + tool + "; " + out
}
