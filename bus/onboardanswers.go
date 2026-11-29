package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

// The person's verbatim onboarding answers (onboarding §5.5, spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md): the
// architect's agentbus init keep copies each typed reply to an onboarding
// ask into {p}:onboarding:answers, field the reply's id, so the words
// outlive the cmd stream's roll. A record, not a proof (§13): nothing
// approves anything from it.

// OnboardingAsksTask is the task every onboarding ask carries (§5.1).
const OnboardingAsksTask = "onboarding"

// OnboardingAnswersKey is {p}:onboarding:answers.
func OnboardingAnswersKey(project string) string { return project + ":onboarding:answers" }

// OnboardingAnswer is one kept answer: the person's said, the question and
// ask it answers, and the reply entry's time (ms, from its stream id).
type OnboardingAnswer struct {
	Said string `json:"said"`
	QID  string `json:"qid"`
	Ask  string `json:"ask"`
	At   int64  `json:"at"`
}

// CheckOnboardingReply is e as a kept answer, or why it is none: a reply
// typed by the person (typed=yes, no intent), to an ask whose record is
// kept, of task onboarding, whose answer to the reply's question exists,
// is not withdrawn, is not the asker's, and says what the entry says (as
// TypedApproval reads an approval). A failed read is an error.
func (b *Bus) CheckOnboardingReply(ctx context.Context, e Event) (OnboardingAnswer, error) {
	switch {
	case e.Type != CmdReply:
		return OnboardingAnswer{}, fmt.Errorf("%s is a %s, not a reply", e.ID, e.Type)
	case !e.Actionable():
		return OnboardingAnswer{}, fmt.Errorf("%s is not typed by the person (typed=yes)", e.ID)
	}
	asks, err := b.Asks(ctx)
	if err != nil {
		return OnboardingAnswer{}, err
	}
	var ask *Ask
	for i := range asks {
		if asks[i].ID == e.Ref {
			ask = &asks[i]
		}
	}
	if ask == nil {
		return OnboardingAnswer{}, fmt.Errorf("%s answers ask %s, whose record is gone: it cannot be shown an onboarding ask", e.ID, e.Ref)
	}
	if ask.Task != OnboardingAsksTask {
		return OnboardingAnswer{}, fmt.Errorf("%s answers ask %s of task %q, not an onboarding ask", e.ID, e.Ref, ask.Task)
	}
	var ans *AskAnswer
	for _, q := range ask.Questions {
		if q.ID == e.QID {
			ans = q.Answer
		}
	}
	switch {
	case ans == nil:
		return OnboardingAnswer{}, fmt.Errorf("ask %s holds no answer to %s", e.Ref, e.QID)
	case ans.Withdrawn:
		return OnboardingAnswer{}, fmt.Errorf("ask %s's question %s was withdrawn", e.Ref, e.QID)
	case ans.By == ask.From:
		return OnboardingAnswer{}, fmt.Errorf("ask %s's question %s was answered by its asker %s", e.Ref, e.QID, ask.From)
	case ans.Value() != e.Said:
		return OnboardingAnswer{}, fmt.Errorf("ask %s's record no longer holds %s's answer to %s", e.Ref, e.ID, e.QID)
	}
	ms, err := strconv.ParseInt(strings.SplitN(e.ID, "-", 2)[0], 10, 64)
	if err != nil {
		return OnboardingAnswer{}, fmt.Errorf("entry id %q", e.ID)
	}
	return OnboardingAnswer{Said: e.Said, QID: e.QID, Ask: e.Ref, At: ms}, nil
}

// KeepOnboardingAnswer writes a, checked by CheckOnboardingReply, under the
// reply's id.
func (b *Bus) KeepOnboardingAnswer(ctx context.Context, replyID string, a OnboardingAnswer) error {
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return b.r.HSet(ctx, OnboardingAnswersKey(b.project), replyID, raw).Err()
}

// OnboardingAnswers are the kept answers by reply id; a field that does
// not decode is an error, never left out: an export must not drop words
// silently.
func (b *Bus) OnboardingAnswers(ctx context.Context) (map[string]OnboardingAnswer, error) {
	all, err := b.r.HGetAll(ctx, OnboardingAnswersKey(b.project)).Result()
	if err != nil {
		return nil, err
	}
	out := make(map[string]OnboardingAnswer, len(all))
	for id, raw := range all {
		var a OnboardingAnswer
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return nil, fmt.Errorf("kept answer %s unreadable: %w", id, err)
		}
		out[id] = a
	}
	return out, nil
}

// ErrNoOnboardingAnswer: no kept answer under that reply id.
var ErrNoOnboardingAnswer = errors.New("no kept answer")

// OnboardingAnswerOf is the kept answer under replyID.
func (b *Bus) OnboardingAnswerOf(ctx context.Context, replyID string) (OnboardingAnswer, error) {
	raw, err := b.r.HGet(ctx, OnboardingAnswersKey(b.project), replyID).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return OnboardingAnswer{}, fmt.Errorf("%w under %s", ErrNoOnboardingAnswer, replyID)
		}
		return OnboardingAnswer{}, err
	}
	var a OnboardingAnswer
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return OnboardingAnswer{}, fmt.Errorf("kept answer %s unreadable: %w", replyID, err)
	}
	return a, nil
}

// ForgetOnboardingAnswers deletes every kept answer and says how many there
// were (agentbus init forget-answers, the person's).
func (b *Bus) ForgetOnboardingAnswers(ctx context.Context) (int64, error) {
	n, err := b.r.HLen(ctx, OnboardingAnswersKey(b.project)).Result()
	if err != nil {
		return 0, err
	}
	return n, b.r.Del(ctx, OnboardingAnswersKey(b.project)).Err()
}
