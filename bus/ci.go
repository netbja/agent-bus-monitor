package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The CI loop's record and its one writer (spec
// docs/superpowers/specs/2026-11-19-ci-loop-design.md §4 "Writes"): {p}:ci,
// one field per PR, pr:<n> = digest|count|stopped|done. An action (a
// hand-off or a stop) is one fenced change: every missing part of it and the
// field, or nothing. done names the parts written, o, m and n: an earlier
// release wrote them one by one, and could stop between two.

// CIKey is the loop's record, runtime (a backup does not restore it, §8 Q9).
func CIKey(project string) string { return project + ":ci" }

const ciKey broker.Key = "ci"

// What FencedCIStep did.
const (
	CISent          = "sent"           // a hand-off's parts written (or finished)
	CIStopped       = "stopped"        // the stop's parts written (or finished)
	CISame          = "same"           // the episode's action is complete: nothing written
	CIStoppedBefore = "stopped-before" // the PR was stopped: nothing written, whatever the episode
)

// ErrCIBadType: {p}:ci, the cmd stream or the notify stream holds another
// type; nothing was written.
var ErrCIBadType = errors.New("ci: a key the loop writes holds another type")

// CIStep is one PR's action as the pass asks for it. The hand-off texts are
// split around the hand-off's ordinal, which the step decides.
type CIStep struct {
	PR            int
	Digest        string // the episode's digest (hex sha1)
	Cap           int    // ci.max_handoffs
	Owner, Master string
	Handoff       [2]string // the owner's directive: [0] + ordinal + [1]
	MasterCopy    [2]string // master's copy (wake=no), the same way
	StopMaster    string    // master's directive at the stop (wake=no)
	StopNotice    string    // the person's notice at the stop
}

// ciOf is v, a field of {p}:ci, as parsed; false when it is none.
func ciOf(v string) (CIEntry, bool) {
	p := strings.SplitN(v, "|", 4)
	if len(p) != 4 {
		return CIEntry{}, false
	}
	n, _ := strconv.Atoi(p[1])
	return CIEntry{Digest: p[0], Count: n, Stopped: p[2] == "1", Done: p[3]}, true
}

func (e CIEntry) String() string {
	stopped := "0"
	if e.Stopped {
		stopped = "1"
	}
	return e.Digest + "|" + strconv.Itoa(e.Count) + "|" + stopped + "|" + e.Done
}

// next is the PR's field after the step and the parts to write, o the owner's
// hand-off, m master's entry, n the person's notice, from its field as it is.
// No part: the step is done already, and what says how.
func (s CIStep) next(e CIEntry) (now CIEntry, missing, what string) {
	what = CISent
	switch {
	case e.Stopped && e.Digest != s.Digest:
		return e, "", CIStoppedBefore
	case e.Digest == s.Digest: // the same episode: what is missing of it
	case e.Count >= s.Cap:
		e = CIEntry{Digest: s.Digest, Count: e.Count, Stopped: true}
	default:
		e = CIEntry{Digest: s.Digest, Count: e.Count + 1}
	}
	parts := "om"
	if e.Stopped {
		parts, what = "mn", CIStopped
	} else if s.Owner == s.Master {
		parts = "o"
	}
	for _, p := range parts {
		if !strings.ContainsRune(e.Done, p) {
			missing += string(p)
		}
	}
	if missing == "" {
		return e, "", map[bool]string{true: CIStoppedBefore, false: CISame}[e.Stopped]
	}
	e.Done += missing
	return e, missing, what
}

// write is part of the step, whose field is now e: its entry, and the audit
// line of the owner's hand-off and of the stop.
func (s CIStep) write(part rune, e CIEntry) []broker.Write {
	n, episode := strconv.Itoa(e.Count), broker.F("episode", "ci:"+ciPR(s.PR)+"="+s.Digest)
	line := AuditEntry{Action: "ci-handoff", Actor: "dispatch", Target: "pr " + strconv.Itoa(s.PR)}
	switch {
	case part == 'o':
		line.Outcome, line.Detail = AuditOK, "hand-off "+n+" of "+strconv.Itoa(s.Cap)+" to "+s.Owner+", head "+s.Digest[:8]
		return append([]broker.Write{appendCmd(append(cmdOf("dispatch", s.Owner, CmdDirective, s.Handoff[0]+n+s.Handoff[1]), episode)...)}, appendAudit(line)...)
	case part == 'm':
		text := s.StopMaster
		if !e.Stopped {
			text = s.MasterCopy[0] + n + s.MasterCopy[1]
		}
		return []broker.Write{appendCmd(append(cmdOf("dispatch", s.Master, CmdDirective, text), episode, broker.F("wake", "no"))...)}
	}
	line.Outcome, line.Detail = AuditRefused, "stopped after "+n+" hand-offs, head "+s.Digest[:8]
	return append([]broker.Write{broker.Append(notifyKey, broker.AppendOptions{Keep: broker.KeepActivity},
		broker.F("from", "dispatch"), broker.F("message", s.StopNotice), broker.F("for", ForPerson))}, appendAudit(line)...)
}

func ciPR(pr int) string { return "pr:" + strconv.Itoa(pr) }

// FencedCIStep writes one PR's action, fenced by the dispatch lease. A
// hand-off to an owner that is blocked or waiting, or a PR the base holds,
// is decided by the caller, which does not call it.
func (b *Bus) FencedCIStep(ctx context.Context, token string, s CIStep) (string, error) {
	if s.PR <= 0 || len(s.Digest) != 40 || s.Cap < 0 {
		return "", fmt.Errorf("ci step: invalid PR, digest or cap")
	}
	if !ValidName(s.Owner) || !ValidName(s.Master) {
		return "", fmt.Errorf("ci step: invalid owner %q or master %q", s.Owner, s.Master)
	}
	for _, text := range []string{s.Handoff[0] + "999" + s.Handoff[1], s.MasterCopy[0] + "999" + s.MasterCopy[1], s.StopMaster, s.StopNotice} {
		if err := ValidateText(text, CmdMaxRunes); err != nil {
			return "", err
		}
	}
	field, what := ciPR(s.PR), ""
	err := broker.Retry(ctx, func() error {
		// The two journals are read for their type: a wrong one stops the loop before any count.
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.Fields(ciKey, field), broker.Value(swapKey(s.Owner)), broker.Value(swapKey(s.Master)),
			broker.Tail(cmdKey), broker.Tail(notifyKey))
		if err != nil {
			return err
		}
		if !leaseIs(got.Found[0], token) {
			return ErrNotHolder
		}
		was, _ := ciOf(got.Found[1].Fields[field])
		now, missing, does := s.next(was)
		if what = does; missing == "" {
			return nil
		}
		c := broker.Change{Guards: []broker.Guard{broker.FieldWas(ciKey, field, got.Found[1].Fields)}}
		for _, part := range missing {
			to, swap := s.Owner, got.Found[2]
			if part == 'm' {
				to, swap = s.Master, got.Found[3]
			}
			if part != 'n' {
				if swap.Exists {
					return ErrSwapInProgress
				}
				c.Guards = append(c.Guards, broker.Absent(swapKey(to)))
			}
			c.Writes = append(c.Writes, s.write(part, now)...)
		}
		c.Writes = append(c.Writes, broker.Put(ciKey, broker.T(field), broker.T(now.String())))
		return b.fenced(ctx, token, c)
	})
	if errors.Is(err, broker.ErrWrongType) {
		err = ErrCIBadType
	}
	if err != nil {
		return "", err
	}
	return what, nil
}

// CIEntry is one PR's field of {p}:ci.
type CIEntry struct {
	Digest  string
	Count   int
	Stopped bool
	Done    string
}

// CIRecord reads {p}:ci, PR number → its field; a field that does not parse
// is left out (the step treats it as absent too).
func (b *Bus) CIRecord(ctx context.Context) (map[int]CIEntry, error) {
	h, err := b.fields(ctx, ciKey)
	if err != nil {
		return nil, err
	}
	out := map[int]CIEntry{}
	for k, v := range h {
		n, err := strconv.Atoi(strings.TrimPrefix(k, "pr:"))
		if e, ok := ciOf(v); ok && strings.HasPrefix(k, "pr:") && err == nil && n > 0 {
			out[n] = e
		}
	}
	return out, nil
}

// FencedCIForget deletes the fields of PRs no longer open (merged or
// closed): a reopened PR starts at zero (§4).
func (b *Bus) FencedCIForget(ctx context.Context, token string, prs []int) error {
	var fields []string
	for _, n := range prs {
		fields = append(fields, ciPR(n))
	}
	return b.fencedRemove(ctx, token, ciKey, fields)
}

// ResetCI deletes one PR's field (the person's agentbus ci reset, §5): no
// lease, as ResetRun; it reports whether there was one.
func (b *Bus) ResetCI(ctx context.Context, pr int) (bool, error) {
	if pr <= 0 {
		return false, fmt.Errorf("ci reset: invalid PR number %d", pr)
	}
	return b.removeField(ctx, ciKey, ciPR(pr))
}
