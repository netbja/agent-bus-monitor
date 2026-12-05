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

// RetroQuestion is proposal n's question as rec gives it now: what the
// person's yes is bound to (RetroQuestionDigest).
func RetroQuestion(rec RetroRecord, n int) (AskQuestion, bool) { return retroQuestionNow(rec, n) }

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

// retroOfAsk is the task whose retro was asked in askID. {p}:retros is
// agent-writable, so two records naming one ask (a decoy copying the
// other's rows) are refused: the yes would go to whichever is read first
// (security N1 on baca405e).
func (b *Bus) retroOfAsk(ctx context.Context, askID string) (string, error) {
	all, err := b.retros(ctx)
	if err != nil {
		return "", err
	}
	var tasks []string
	for _, r := range all {
		if r.AskID == askID {
			tasks = append(tasks, r.Task)
		}
	}
	switch len(tasks) {
	case 0:
		return "", fmt.Errorf("%w: no retro was asked in %s", ErrAskRefused, askID)
	case 1:
		return tasks[0], nil
	}
	return "", fmt.Errorf("%w: more than one retro names ask %s (%s): ask master to withdraw the wrong one", ErrAskRefused, askID, strings.Join(tasks, ", "))
}

// RetroAccepted is whether proposal n of a routed retro may be applied as
// accepted: its outcome is accepted with the digest route recorded, and the
// row's question now has that digest (a row rewritten after route is not
// the text approved). Under the enforced ACL the person's proof must hold
// too (retroYesProven), so an outcome written accepted by hand in the
// agent-writable record passes nothing; the ACL off keeps the digest's
// binding alone (Q1); a probe that cannot tell accepts nothing. The proof
// lives as long as the ask: a row applied later must be asked again.
func (b *Bus) RetroAccepted(ctx context.Context, rec RetroRecord, n int) error {
	var o *RetroOutcome
	for i := range rec.Outcomes {
		if rec.Outcomes[i].N == n {
			o = &rec.Outcomes[i]
		}
	}
	q, ok := retroQuestionNow(rec, n)
	switch {
	case o == nil || !ok:
		return fmt.Errorf("retro: %s has no routed proposal %d", rec.Task, n)
	case o.Outcome != OutcomeAccepted:
		return fmt.Errorf("retro: %s #%d is %s, not accepted", rec.Task, n, o.Outcome)
	case o.Digest == "":
		return fmt.Errorf("retro: %s #%d was routed with no digest of its text: ask the person again", rec.Task, n)
	case RetroQuestionDigest(q) != o.Digest:
		return fmt.Errorf("retro: %s #%d changed after the person's yes: not the text approved, do not apply it", rec.Task, n)
	}
	switch err := b.MergeACLEnforced(ctx); {
	case errors.Is(err, ErrMergeACLOff):
		return nil
	case err != nil:
		return fmt.Errorf("retro: %s #%d: cannot tell whether the broker ACL is on, so the yes is not proven: %w", rec.Task, n, err)
	}
	if err := b.retroYesProven(ctx, rec, n); err != nil {
		return fmt.Errorf("retro: %s #%d: %w", rec.Task, n, err)
	}
	return nil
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

// RetroApplicable is what retro apply asks of proposal n (§6.1, §10 step
// 2): the row, when it is accepted and still the text approved
// (RetroAccepted), carries a patch (a record filed before exact patches
// does not), passes every check its bytes allow again (ValidRetroRow: the
// destination allowlist, the one parser, the size cap, the digest), and its
// approving entry is a bus id (it becomes docs' Approved-By trailer). With
// the ACL off an agent can rewrite a row and its outcome together (Q1):
// these checks still keep the commit to a retro's destinations and to one
// file (security R2-1 on 1be2fc94).
func (b *Bus) RetroApplicable(ctx context.Context, rec RetroRecord, n int) (RetroRow, error) {
	if err := b.RetroAccepted(ctx, rec, n); err != nil {
		return RetroRow{}, err
	}
	var row RetroRow
	for _, r := range rec.Rows {
		if r.N == n {
			row = r
		}
	}
	if row.Patch == "" {
		return RetroRow{}, fmt.Errorf("retro: %s #%d was filed before exact patches: nothing to apply, a fresh retro proposes it again", rec.Task, n)
	}
	if err := ValidRetroRow(row); err != nil {
		return RetroRow{}, fmt.Errorf("retro: %s #%d: %w", rec.Task, n, err)
	}
	for _, o := range rec.Outcomes {
		if o.N == n && !streamIDPattern.MatchString(o.Entry) {
			return RetroRow{}, fmt.Errorf("retro: %s #%d: its approving entry %q is not a bus id", rec.Task, n, o.Entry)
		}
	}
	return row, nil
}
