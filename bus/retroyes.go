package bus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

// The person's yes to a retro row, proven (retro-peer-approval §6.4, §10
// step 1). A typed yes alone is forgeable: {p}:asks and {p}:cmd are
// agent-writable. So busmon writes a proof key with the answer, in the one
// answer script, as for the merge, drain and install yeses: under the
// broker ACL only busmon (and admin) writes it (aclPersonOnly). The proof
// carries the digest of the question busmon showed; RetroApproved compares
// it with the question the row gives now, so a row rewritten after the yes
// approves nothing. With the ACL off nothing is proven, and RetroApproved
// keeps today's check (the person's answer to Q1: trust as the rest of the
// bus); busmon still writes the proof.

// retroQID is the retro ask's question id for proposal n.
func retroQID(n int) string { return "p" + strconv.Itoa(n) }

// RetroYesKey is {p}:retroyes:<task>-p<n>-<ask id>, the proof of the
// person's yes to proposal n of task's retro, asked in that ask (the ask id
// is the spec's nonce: a new ask, a new key). A hash: qid, choice, by, at
// and digest; the ask's retention.
func RetroYesKey(project, task string, n int, askID string) string {
	return project + ":retroyes:" + task + "-" + retroQID(n) + "-" + askID
}

// RetroQuestionDigest is the digest of a retro question as the person is
// shown it: its id, header, question and context, JSON-encoded so that no
// field's bytes can move into its neighbour's; hex SHA-256. The options are
// the same for every row and are left out.
func RetroQuestionDigest(q AskQuestion) string {
	raw, _ := json.Marshal([]string{q.ID, q.Header, q.Question, q.Context})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// retroQuestionNow is proposal n's question as rec gives it now.
func retroQuestionNow(rec RetroRecord, n int) (AskQuestion, bool) {
	for _, q := range retroAskDef(rec, 1).Questions {
		if q.ID == retroQID(n) {
			return q, true
		}
	}
	return AskQuestion{}, false
}

// TypedRetroApproval is busmon's yes to a retro row: the answer and the
// proof (RetroYesKey, busmon's alone under the ACL, with digest) in one
// script. digest is RetroQuestionDigest of the question busmon showed; it
// must be the ask's question now, or the person said yes to another text.
// Refused for a choice that is no yes, an ask that is not a retro's or that
// no retro record names, a question the ask does not hold. busmon only
// (TestOnlyBusmonWritesRetroApprovals).
func (b *Bus) TypedRetroApproval(ctx context.Context, person, askID, qid, choice, digest string) (string, int, error) {
	if !ValidName(person) {
		return "", 0, fmt.Errorf("invalid person %q", person)
	}
	if choice != "yes" {
		return "", 0, fmt.Errorf("%q is not a yes to the retro", choice)
	}
	n, err := strconv.Atoi(strings.TrimPrefix(qid, "p"))
	if err != nil || n < 1 || retroQID(n) != qid {
		return "", 0, fmt.Errorf("%q is not a retro question", qid)
	}
	def, err := b.askDef(ctx, askID)
	if err != nil {
		return "", 0, err
	}
	if def.From != RetroSender {
		return "", 0, fmt.Errorf("%w: ask %s is not a retro's", ErrAskRefused, askID)
	}
	var shown *AskQuestion
	for i := range def.Questions {
		if def.Questions[i].ID == qid {
			shown = &def.Questions[i]
		}
	}
	if shown == nil {
		return "", 0, fmt.Errorf("%w: ask %s holds no question %s", ErrAskRefused, askID, qid)
	}
	if RetroQuestionDigest(*shown) != digest {
		return "", 0, fmt.Errorf("%w: retro question %s changed since busmon showed it: read it again", ErrAskRefused, qid)
	}
	task, err := b.retroOfAsk(ctx, askID)
	if err != nil {
		return "", 0, err
	}
	return b.answerProof(ctx, askID, qid, person, choice, "", RetroYesKey(b.project, task, n, askID), digest)
}

// retroOfAsk is the task whose retro was asked in askID.
func (b *Bus) retroOfAsk(ctx context.Context, askID string) (string, error) {
	all, err := b.retros(ctx)
	if err != nil {
		return "", err
	}
	for _, r := range all {
		if r.AskID == askID {
			return r.Task, nil
		}
	}
	return "", fmt.Errorf("%w: no retro was asked in %s", ErrAskRefused, askID)
}

// retroYesProven checks the proof of the person's yes to proposal n of
// rec, under the enforced ACL: the key exists, names that question, the
// choice yes and the person who answered it, and its digest is the
// question the row gives now.
func (b *Bus) retroYesProven(ctx context.Context, rec RetroRecord, n int) error {
	qid := retroQID(n)
	p, err := b.r.HGetAll(ctx, RetroYesKey(b.project, rec.Task, n, rec.AskID)).Result()
	if err != nil {
		return fmt.Errorf("the retro yes's proof: %w", err)
	}
	if len(p) == 0 {
		return errors.New("no proof of the person's yes (busmon writes it when the person answers yes on the ask's page)")
	}
	raw, err := b.r.HGet(ctx, AsksKey(b.project), rec.AskID+"|a|"+qid).Result()
	if errors.Is(err, redis.Nil) {
		return fmt.Errorf("the ask's answer to %s is gone: the proof cannot be matched to it", qid)
	}
	if err != nil {
		return err
	}
	var a AskAnswer
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return fmt.Errorf("the answer to %s cannot be read: %w", qid, err)
	}
	if p["qid"] != qid || p["choice"] != "yes" || p["by"] != a.By { // the answer itself is yes: TypedApproval checked it
		return fmt.Errorf("the proof is %s's %q to %s, not %s's yes to %s", p["by"], p["choice"], p["qid"], a.By, qid)
	}
	now, ok := retroQuestionNow(rec, n)
	if !ok || p["digest"] != RetroQuestionDigest(now) {
		return errors.New("the row changed since the person's yes: that yes approves the text shown then, not this one")
	}
	return nil
}
