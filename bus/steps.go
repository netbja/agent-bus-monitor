package bus

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/config"
)

// Sibling steps run in series, enforced on the board
// (docs/superpowers/specs/2026-11-26-sibling-enforce-design.md §3): every
// request review --more lists its branch in the request's open_steps; a
// review of another branch, or the target's done, is refused while a listed
// step is not judged merged. The judgement is git's, in the agent's own
// process (the CLI): the bus cannot run git and the dispatcher runs no
// repository code. The CLI passes what it judged; the board's rule checks
// that the request is still the one it read (review_n) and applies it in
// the same step as the transition, or refuses and writes nothing.

// OpenStep is a --more step reviewed and not yet judged merged.
type OpenStep struct {
	Branch string `json:"branch"`
	Commit string `json:"commit,omitempty"` // the head reviewed
}

// ParallelMark is the sender's or the person's exception: while it is set,
// a review of another branch is not refused (every branch is still listed).
type ParallelMark struct {
	By     string `json:"by"`
	Reason string `json:"reason"`
	At     int64  `json:"at"` // Redis TIME, Unix ms
}

// AbandonedStep is an open step closed unmerged (a PR closed): by the sender
// or the person, never the target.
type AbandonedStep struct {
	Branch string `json:"branch"`
	Head   string `json:"head,omitempty"`
	Reason string `json:"reason"`
	By     string `json:"by"`
	At     int64  `json:"at"`
}

// StepMerged is one open step the CLI judged delivered: the head judged and
// the base tip it was judged against.
type StepMerged struct {
	Branch string `json:"branch"`
	Head   string `json:"head"`
	Base   string `json:"base"`
}

// StepsJudged is what the CLI judged before a review or a done: N the
// request's review_n when it read the request, Merged the steps delivered.
type StepsJudged struct {
	N      int
	Merged []StepMerged
}

// valid checks what the CLI judged.
func (s StepsJudged) valid() error {
	for _, m := range s.Merged {
		if !config.ValidBranchName(m.Branch) || !ValidHead(m.Head) || !ValidHead(m.Base) {
			return fmt.Errorf("a judged step: invalid branch, head or base")
		}
	}
	return nil
}

// stepList are a request's open steps, each as it was written.
type stepList []broker.Object

func openStepsOf(req broker.Object) stepList { return req.Objs("open_steps") }

// without is the steps not on branch.
func (s stepList) without(branch string) (out stepList) {
	for _, o := range s {
		if o.Str("branch") != branch {
			out = append(out, o)
		}
	}
	return out
}

func (s stepList) names() (out []string) {
	for _, o := range s {
		out = append(out, o.Str("branch"))
	}
	return out
}

// set makes s the request's open steps; none leaves no list.
func (s stepList) set(req broker.Object) {
	delete(req, "open_steps")
	if len(s) > 0 {
		items := make([]broker.Text, len(s))
		for i, o := range s {
			items[i] = o.JSON()
		}
		req["open_steps"] = broker.Array(items...)
	}
}

// rest is the request's open steps the CLI did not judge merged. Refused when
// the request was reviewed again since it was read: what was judged is another
// review's.
func (s StepsJudged) rest(req broker.Object) (stepList, error) {
	if len(s.Merged) > 0 && req.Int("review_n") != int64(s.N) {
		return nil, refuseRequest("request changed since its steps were judged: run it again")
	}
	rest := openStepsOf(req)
	for _, j := range s.Merged {
		rest = rest.without(j.Branch)
	}
	return rest, nil
}

// apply records the listed steps judged merged, and leaves rest open.
func (s StepsJudged) apply(req broker.Object, rest stepList) {
	listed, merged := openStepsOf(req).names(), req.List("merged_steps")
	for _, j := range s.Merged {
		head := broker.String(j.Head)
		if slices.Contains(listed, j.Branch) && !slices.ContainsFunc(merged, func(t broker.Text) bool { return slices.Equal(t, head) }) {
			merged = append(merged, head)
		}
	}
	if len(merged) > 0 {
		req["merged_steps"] = broker.Array(merged...)
	}
	rest.set(req)
}

// ParallelReasonMax bounds parallel's and abandon's reason: one line.
const ParallelReasonMax = 200

// stepReason checks a reason: present, one line, at most ParallelReasonMax runes.
func stepReason(reason string) error {
	switch {
	case strings.TrimSpace(reason) == "":
		return fmt.Errorf("a reason is required")
	case strings.ContainsAny(reason, "\r\n"), utf8.RuneCountInString(reason) > ParallelReasonMax:
		return fmt.Errorf("the reason is one line of at most %d characters", ParallelReasonMax)
	}
	return ValidateText(reason, ParallelReasonMax)
}

// SetRequestParallel sets (off: clears) task's parallel exception, by the
// request's sender, or the person (person: the caller proved it is no
// agent, as request priority does). The target is refused, and a done
// request. Off forgets no listed step. changed: the board moved.
func (b *Bus) SetRequestParallel(ctx context.Context, task, by, reason string, off, person bool) (changed bool, err error) {
	if !ValidName(task) || !ValidName(by) {
		return false, fmt.Errorf("invalid task or name")
	}
	if !off {
		if err := stepReason(reason); err != nil {
			return false, err
		}
	}
	_, err = b.changeTask(ctx, task, nil, func(rec *boardRecord, _ broker.Snapshot) (*decision, error) {
		changed = false
		if err := stepsChangeableBy(rec, by, person); err != nil {
			return nil, err
		}
		if off {
			if rec.req.Obj("parallel") == nil {
				return nil, nil
			}
			delete(rec.req, "parallel")
		} else {
			rec.req["parallel"] = broker.Object{"by": broker.String(by), "reason": broker.String(reason), "at": broker.Now()}.JSON()
		}
		changed = true
		return &decision{}, nil
	})
	return changed && err == nil, err
}

// stepsChangeableBy refuses anyone but the request's sender or the person (the
// target never, even as sender), and a done request.
func stepsChangeableBy(rec *boardRecord, by string, person bool) error {
	if err := tracked(rec); err != nil {
		return err
	}
	if !person && (rec.req.Str("from") != by || rec.req.Str("target") == by) {
		return refuseRequest("only the request's sender or the person may change its steps (the target never)")
	}
	if rec.state() == "done" {
		return refuseRequest("request already completed")
	}
	return nil
}

// AbandonStep closes task's open step on branch unmerged (its PR closed),
// by the sender or the person, never the target: it leaves open_steps, its
// head and reason go to abandoned_steps; the recorded branch's facts are
// cleared when it is that branch, and a request in review goes back to
// accepted. It returns the head abandoned ("" when none was recorded).
func (b *Bus) AbandonStep(ctx context.Context, task, branch, by, reason string, person bool) (string, error) {
	if !ValidName(task) || !ValidName(by) || !config.ValidBranchName(branch) {
		return "", fmt.Errorf("invalid task, name or branch")
	}
	if err := stepReason(reason); err != nil {
		return "", err
	}
	var head string
	_, err := b.changeTask(ctx, task, nil, func(rec *boardRecord, _ broker.Snapshot) (*decision, error) {
		if err := stepsChangeableBy(rec, by, person); err != nil {
			return nil, err
		}
		r, steps := rec.req, openStepsOf(rec.req)
		i := slices.Index(steps.names(), branch)
		if i < 0 {
			return nil, refuseRequest("no such open step on this request")
		}
		head = steps[i].Str("commit")
		steps.without(branch).set(r)
		abandoned := broker.Object{"branch": broker.String(branch), "reason": broker.String(reason), "by": broker.String(by), "at": broker.Now()}
		if head != "" {
			abandoned["head"] = broker.String(head)
		}
		r["abandoned_steps"] = broker.Array(append(r.List("abandoned_steps"), abandoned.JSON())...)
		if r.Str("branch") == branch {
			forgetReview(r)
		}
		if rec.state() == "review" {
			rec.e["state"] = broker.String("accepted")
		}
		rec.moved()
		return &decision{}, nil
	})
	if err != nil {
		return "", err
	}
	return head, nil
}

// forgetReview clears the last review's branch and facts.
func forgetReview(req broker.Object) {
	for _, n := range []string{"branch", "commit", "review_more", "review_base"} {
		delete(req, n)
	}
}
