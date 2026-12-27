package bus

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/netbja/agent-bus-monitor/broker"
)

// ConductorAgent is the name the missions conductor writes as. Its review
// gates (opened on the reviewer) are closed by the conductor itself once it
// reads the verdict, so a reviewer's verdict never closes them.
const ConductorAgent = "conductor"

// GateMeta is a gate's value, "<challenger>|<text>", where text may start
// with "[subject <S>] " (foryou-gates: the subject the review is for, stored
// at challenge time so the reviewer's verdict on S closes the gate). A meta
// written before has no subject; its text is kept whole.
type GateMeta struct {
	Challenger, Subject, Text string
}

const gateSubjectTag = "[subject "

// ParseGateMeta splits a gate's meta. A text that does not start with a
// well-formed subject tag carries no subject.
func ParseGateMeta(meta string) GateMeta {
	challenger, text, _ := strings.Cut(meta, "|")
	g := GateMeta{Challenger: challenger, Text: text}
	if rest, ok := strings.CutPrefix(text, gateSubjectTag); ok {
		if subject, after, ok := strings.Cut(rest, "] "); ok && ValidGateSubject(subject) == nil {
			g.Subject, g.Text = subject, after
		}
	}
	return g
}

// FormatGateMeta is the meta OpenChallenge stores; subject "" writes the old
// form, so every existing reader keeps working.
func FormatGateMeta(challenger, subject, text string) string {
	if subject == "" {
		return challenger + "|" + text
	}
	return challenger + "|" + gateSubjectTag + subject + "] " + text
}

// ValidGateSubject: a verdict subject a gate can carry in its tag — no
// space, no ']', no control character, at most 128 runes.
func ValidGateSubject(s string) error {
	if s == "" || len([]rune(s)) > 128 {
		return fmt.Errorf("gate subject must be 1-128 characters")
	}
	for _, r := range s {
		if r == ']' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("gate subject %q: no space, ']' or control character", s)
		}
	}
	return nil
}

// AllGates returns every open gate of the project, gated agent → ref → meta.
func (b *Bus) AllGates(ctx context.Context) (map[string]map[string]string, error) {
	recs, err := b.k.List(ctx, "gate:")
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	for _, r := range recs {
		gated := strings.TrimPrefix(string(r.Key), "gate:")
		if !ValidName(gated) {
			continue
		}
		h, err := b.fields(ctx, r.Key)
		if err != nil {
			return nil, err
		}
		if len(h) > 0 {
			out[gated] = h
		}
	}
	return out, nil
}

// closeGateIf closes agent's gate ref with what more writes, only while it still
// holds meta: false when it was closed or changed.
func (b *Bus) closeGateIf(ctx context.Context, agent, ref, meta string, more ...broker.Write) (bool, error) {
	_, err := b.k.Apply(ctx, broker.Change{
		Guards: []broker.Guard{broker.FieldIs(gateKey(agent), ref, meta)},
		Writes: append([]broker.Write{broker.Remove(gateKey(agent), ref)}, more...),
	})
	if errors.Is(err, broker.ErrConflict) {
		return false, nil
	}
	return err == nil, err
}

// CloseReviewGates closes, on reviewer's own gate, the gates a verdict by
// reviewer on author's work answers. With a ref: the gate named by ref, plus
// the gates of the same subject opened before it (gate-subject-close: a
// verdict on an older commit never closes the gate of a newer delta the
// reviewer has not read). Without a ref: every gate whose stored subject is
// subject. A self-verdict closes nothing, and a conductor's mission gate is
// left to the conductor. It returns the closed refs, sorted. Each close is
// compare-and-delete, so a gate re-opened under the same ref in between is
// kept.
func (b *Bus) CloseReviewGates(ctx context.Context, reviewer, author, subject, ref string) ([]string, error) {
	if reviewer == author {
		return nil, nil
	}
	toClose, err := b.reviewGatesToClose(ctx, reviewer, author, subject, ref)
	if err != nil {
		return nil, err
	}
	var closed []string
	for r, meta := range toClose {
		ok, err := b.closeGateIf(ctx, reviewer, r, meta)
		if err != nil {
			return closed, err
		}
		if ok {
			closed = append(closed, r)
		}
	}
	sort.Strings(closed)
	return closed, nil
}

// reviewGatesToClose are the gates (ref → meta) on reviewer's own gate a
// verdict by reviewer on author's work answers, as CloseReviewGates closes
// them; the relay deletes each in its script, compare-and-delete.
func (b *Bus) reviewGatesToClose(ctx context.Context, reviewer, author, subject, ref string) (map[string]string, error) {
	if reviewer == author {
		return nil, nil
	}
	open, err := b.OpenChallenges(ctx, reviewer)
	if err != nil {
		return nil, err
	}
	var opened map[string]string
	var anchor string
	if ref != "" && subject != "" {
		if opened, anchor, err = b.challengesOpened(ctx, reviewer, ref); err != nil {
			return nil, err
		}
	}
	out := map[string]string{}
	for r, meta := range open {
		g := ParseGateMeta(meta)
		if g.Challenger == ConductorAgent {
			continue
		}
		sameSubject := g.Subject != "" && g.Subject == subject
		switch {
		case ref != "" && r == ref:
		case ref == "" && sameSubject:
		case ref != "" && sameSubject && anchor != "":
			// No retained challenge: it left the stream before the anchor's,
			// so it was opened before it (the stream is trimmed oldest first).
			if at, ok := opened[r]; ok && !idLess(at, anchor) {
				continue
			}
		default:
			continue
		}
		out[r] = meta
	}
	return out, nil
}

// challengesOpened reads the cmd stream once: opened maps each ref of a
// challenge to reviewer to its LAST entry id (a re-challenge under the same
// ref overwrites the gate, so the gate holds that newer content), and anchor
// is the id of the first challenge carrying ref (to any target, so an author's gate anchors
// too), "" when none is retained.
func (b *Bus) challengesOpened(ctx context.Context, reviewer, ref string) (map[string]string, string, error) {
	es, err := b.k.Read(ctx, broker.ReadRequest{Range: &broker.Range{Journal: cmdKey}})
	if err != nil {
		return nil, "", err
	}
	opened := map[string]string{}
	anchor := ""
	for _, e := range es {
		r := e.Fields["ref"]
		if e.Fields["type"] != CmdChallenge || r == "" {
			continue
		}
		if r == ref && anchor == "" {
			anchor = e.ID
		}
		if e.Fields["target"] == reviewer {
			opened[r] = e.ID
		}
	}
	return opened, anchor, nil
}

// CloseGate closes one gate without a verdict, only while it still holds meta
// (what the caller read and judged), and leaves in the same change a wake=no
// reply on the gate's thread to the gated agent, from by (human=yes for a
// person): an audit trace that is not a verdict and never counts in a
// roll-up. Who may close is the caller's rule (the challenger or a person).
func (b *Bus) CloseGate(ctx context.Context, agent, ref, meta, by, note string, person bool) (bool, error) {
	if !ValidName(agent) || !ValidName(by) {
		return false, fmt.Errorf("invalid agent %q or closer %q", agent, by)
	}
	if ref == "" {
		return false, fmt.Errorf("gate ref required")
	}
	text := fmt.Sprintf("gate %s closed without a verdict by %s", ref, by)
	if note = strings.TrimSpace(note); note != "" {
		text += ": " + note
	}
	if err := ValidateText(text, CmdMaxRunes); err != nil {
		return false, err
	}
	trace := append(cmdAbout(ref, by, agent, CmdReply, text), broker.F("wake", "no"))
	if person {
		trace = append(trace, broker.F("human", "yes"))
	}
	return b.closeGateIf(ctx, agent, ref, meta, appendCmd(trace...))
}

// ChallengeOf is the open challenge ref on reviewer's gate, parsed; ok is
// false when no such challenge is open (closed, or another reviewer's).
func (b *Bus) ChallengeOf(ctx context.Context, reviewer, ref string) (GateMeta, bool, error) {
	got, err := b.k.Get(ctx, broker.Fields(gateKey(reviewer), ref))
	if err != nil {
		return GateMeta{}, false, err
	}
	meta, ok := got.Found[0].Fields[ref]
	if !ok {
		return GateMeta{}, false, nil
	}
	return ParseGateMeta(meta), true, nil
}

// OnBehalfChallenger is the agent whose challenge may name another author:
// master challenges on another agent's behalf (the ledger holds 50+ verdicts
// on master's challenges for coder's, architect's or docs' work).
const OnBehalfChallenger = "master"

// ChallengeAuthorOK says whether a verdict on a challenge challenger opened
// may name author: the challenger itself, or any author on the conductor's
// gate (its author is the change's owner) or master's. The CLI's verdict and
// the relay's take this one rule (retro-signals-fix, reviewer-acl-cli 3b).
func ChallengeAuthorOK(challenger, author string) bool {
	return challenger == author || challenger == ConductorAgent || challenger == OnBehalfChallenger
}
