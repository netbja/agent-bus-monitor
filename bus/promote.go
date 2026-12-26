package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The typed promotion (busmon-future §6): master proposes a dev head for
// main, the person types yes in busmon's dialog, master checks the yes and
// then pushes. Never one key, never the ask alone: {p}:asks is
// agent-writable, so everything the person sees and binds comes from
// master's record {p}:promote:open (aclMasterOnly), and the yes is proven by
// {p}:promoteyes:<ask id> (aclPersonOnly), written with the answer in one
// change that guards the record.
//
//   - ProposePromotion: master's (agentbus promote propose).
//   - TypedPromotionApproval: busmon's dialog alone
//     (TestOnlyBusmonWritesPromotionApprovals).
//   - PromotionApproved: master's (agentbus promote approved), once.
//
// Not dev-branch-flow's full promote (step 4: the check run by the command,
// the {p}:promotions ledger).

// PromoteOpenKey is {p}:promote:open, master's open proposal: a hash of the
// ask id, the full sha, the commit count origin/main..sha, the check's lines
// (newline-joined) and the Redis TIME it was written (ms).
func PromoteOpenKey(project string) string { return project + ":promote:open" }

const (
	promoteOpenKey broker.Key = "promote:open"
	promoteUsedKey broker.Key = "promote:used"
)

// PromoteYesKey is {p}:promoteyes:<ask id>, the proof of the person's typed
// yes to that proposal: its question, choice, person, time and the sha. The
// ask id is the nonce (as InstallYesKey, DrainYesKey): an ask is answered
// once, and master learns it from the reply's ref.
func PromoteYesKey(project, askID string) string { return project + ":promoteyes:" + askID }

// PromoteUsedKey is {p}:promote:used, the asks whose yes a promotion used,
// dated by the broker's time (promote-noperm): master's, so master never deletes
// the person's proof (busmon's alone) and a yes still promotes once.
func PromoteUsedKey(project string) string { return project + ":promote:used" }

// PromoteUsedKeep is how long a used ask stays in PromoteUsedKey: the
// proof's own life (the ask's retention, its expiry, set with the answer),
// so a proof never outlives the record that it was used.
const PromoteUsedKeep = askRetention

// PromoteCheckMax and PromoteLineMax bound the check's lines master gives
// (§6.2: at most 12 lines of 200 runes).
const (
	PromoteCheckMax = 12
	PromoteLineMax  = 200
)

// promoteQIDPrefix starts a promotion's question id. The spec's
// "promote:<sha>" is no valid question id (ValidName); the id carries the
// sha's first 16 hex, and the record binds the whole sha.
const promoteQIDPrefix = "promote-"

// PromoteQID is the question id of a promotion of sha (a full sha).
func PromoteQID(sha string) string { return promoteQIDPrefix + sha[:16] }

// PromoteQuestion: qid is a promotion's question, whosever ask holds it.
func PromoteQuestion(qid string) bool { return strings.HasPrefix(qid, promoteQIDPrefix) }

// PromoteYes is the one option of a promotion's ask: busmon's dialog answers
// it; the ask panel's digits never do (§6.3).
const PromoteYes = "yes"

// ErrPromoteNoApproval: no proven yes of the person for this proposal.
var ErrPromoteNoApproval = errors.New("no typed yes from the person for this promotion")

// PromoteRecord is {p}:promote:open as read.
type PromoteRecord struct {
	Ask   string
	Sha   string
	Count int
	Check []string
	At    int64 // ms, Redis TIME
}

// validPromoteCheck: 1 to PromoteCheckMax lines, each 1 to PromoteLineMax
// runes of printable text (no control character: busmon draws them).
func validPromoteCheck(check []string) error {
	if len(check) == 0 || len(check) > PromoteCheckMax {
		return fmt.Errorf("the check has 1 to %d lines, not %d", PromoteCheckMax, len(check))
	}
	for i, l := range check {
		if strings.TrimSpace(l) == "" {
			return fmt.Errorf("check line %d is empty", i+1)
		}
		if !utf8.ValidString(l) {
			return fmt.Errorf("check line %d is not UTF-8", i+1)
		}
		if n := utf8.RuneCountInString(l); n > PromoteLineMax {
			return fmt.Errorf("check line %d is %d runes, at most %d", i+1, n, PromoteLineMax)
		}
		if strings.IndexFunc(l, unicode.IsControl) >= 0 {
			return fmt.Errorf("check line %d holds a control character", i+1)
		}
	}
	return nil
}

// promoteAskDef is master's ask for sha: one question, its one option.
func promoteAskDef(sha string) AskDef {
	return AskDef{From: "master", Title: "Promote dev " + sha[:8] + " to main", Questions: []AskQuestion{{
		ID: PromoteQID(sha), Header: "Promotion", Question: "Promote dev " + sha[:8] + " to main ?",
		Context: "Answered only in busmon's promotion dialog (v on the Needs you row), where yes is typed; no digit or text answer approves.",
		Options: []AskOption{{Label: PromoteYes, Recommended: true, Description: "typed in busmon's dialog"}},
	}}}
}

// ProposePromotion is master's proposal of dev's sha for main (§6.2 step 1):
// it opens master's ask (replacing master's open ask only when it is the
// promotion the record names), then writes {p}:promote:open. count is the
// commits origin/main..sha; check the check's lines. It returns the ask id.
func (b *Bus) ProposePromotion(ctx context.Context, sha string, count int, check []string) (string, error) {
	if !ValidHead(sha) {
		return "", fmt.Errorf("the sha must be a full commit SHA, not %q", sha)
	}
	if count < 1 {
		return "", fmt.Errorf("a promotion moves main by at least one commit, not %d", count)
	}
	if err := validPromoteCheck(check); err != nil {
		return "", err
	}
	rec, ok, err := b.PromoteOpen(ctx)
	if err != nil {
		return "", err
	}
	id, _, err := b.ask(ctx, promoteAskDef(sha), func(a askRows) string {
		if open := a.open("master"); ok && open == rec.Ask {
			return open
		}
		return ""
	})
	if err != nil {
		return "", err
	}
	put := func(f string, v broker.Text) broker.Write { return broker.Put(promoteOpenKey, broker.T(f), v) }
	// The record is replaced whole.
	_, err = b.k.Apply(ctx, broker.Change{Writes: whole(promoteOpenKey, []broker.Write{put("ask", broker.T(id)), put("sha", broker.T(sha)),
		put("count", broker.Int(int64(count))), put("check", broker.T(strings.Join(check, "\n"))), put("at", broker.Now())}, 0)})
	if err != nil {
		return "", err
	}
	return id, nil
}

// PromoteOpen reads {p}:promote:open; false when there is none, or it is not
// whole (no ask or no full sha: drawn as nothing).
func (b *Bus) PromoteOpen(ctx context.Context) (PromoteRecord, bool, error) {
	h, err := b.fields(ctx, promoteOpenKey)
	if err != nil {
		return PromoteRecord{}, false, err
	}
	rec, ok := promoteRecordOf(h)
	return rec, ok, nil
}

func promoteRecordOf(h map[string]string) (PromoteRecord, bool) {
	if len(h) == 0 || h["ask"] == "" || !ValidHead(h["sha"]) {
		return PromoteRecord{}, false
	}
	rec := PromoteRecord{Ask: h["ask"], Sha: h["sha"]}
	rec.Count, _ = strconv.Atoi(h["count"])
	rec.At, _ = strconv.ParseInt(h["at"], 10, 64)
	if h["check"] != "" {
		rec.Check = strings.Split(h["check"], "\n")
	}
	return rec, true
}

func promotionAudit(actor, askID, id, outcome, detail string) AuditEntry {
	return AuditEntry{Action: "promotion-approval", Actor: actor, Human: "yes", Typed: "yes", Target: "ask " + askID, Ref: id, Outcome: outcome, Detail: detail}
}

// TypedPromotionApproval is the person's typed yes in busmon's dialog (§6.2
// step 2): under the enforced ACL, the answer to master's ask askID and the
// proof PromoteYesKey holding sha, in the one change of the answer, refused
// unless {p}:promote:open names askID and sha; the reply goes to master,
// typed=yes, human=yes, ref askID, qid the promotion's, said yes. It returns
// the reply's id, and writes the audit line. busmon only (guard test).
func (b *Bus) TypedPromotionApproval(ctx context.Context, person, askID, sha string) (string, error) {
	if !ValidName(person) {
		return "", fmt.Errorf("invalid person %q", person)
	}
	if askID == "" {
		return "", errors.New("no ask named")
	}
	if !ValidHead(sha) {
		return "", fmt.Errorf("the sha must be a full commit SHA, not %q", sha)
	}
	if err := b.MergeACLEnforced(ctx); err != nil {
		return "", err
	}
	id, _, err := b.answer(ctx, askID, PromoteQID(sha), person, PromoteYes, "", &proof{key: b.record(PromoteYesKey(b.project, askID)), sha: sha})
	if err != nil {
		return "", err
	}
	b.AuditAfter(ctx, promotionAudit(person, askID, id, AuditOK, "promotion yes written for "+sha))
	return id, nil
}

// PromotionApproved is master's check before pushing sha to main on the
// person's yes ref (the ask id, the reply's ref; §6.2 step 3): the
// argument's sha, the open record's and the proof's are one full sha and
// the proof is the record's ask's and the ask not used yet; then the ask is
// recorded used (PromoteUsedKey) and the record deleted, so one yes promotes
// once; the person's proof is left to its own expiry (promote-noperm). It returns the record. Refusals wrap
// ErrPromoteNoApproval (ErrMergeACLOff with the ACL off) and consume
// nothing.
func (b *Bus) PromotionApproved(ctx context.Context, actor, sha, ref string) (PromoteRecord, error) {
	if err := b.MergeACLEnforced(ctx); err != nil {
		return PromoteRecord{}, err
	}
	if !ValidHead(sha) || !streamIDPattern.MatchString(ref) {
		return PromoteRecord{}, fmt.Errorf("%w: a full sha and the yes's ref (the ask id) are needed", ErrPromoteNoApproval)
	}
	no := func(why string) error { return fmt.Errorf("%w: %s", ErrPromoteNoApproval, why) }
	var rec PromoteRecord
	// The proof is the person's: master may read it, not write it (promote-noperm).
	yes := b.record(PromoteYesKey(b.project, ref))
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.All(promoteOpenKey), broker.Fields(yes, "sha", "choice"))
		if err != nil {
			return err
		}
		open, proof := got.Found[0], got.Found[1].Fields
		switch {
		case open.Fields["ask"] == "":
			return no("no promotion is open")
		case open.Fields["ask"] != ref:
			return no("the open promotion is another ask")
		case open.Fields["sha"] != sha:
			return no("the open promotion is another sha")
		case proof["sha"] == "":
			return no("busmon wrote no proof (a reply alone is not the person yes)")
		case proof["sha"] != sha || proof["choice"] != PromoteYes:
			return no("the proof is not a yes to this sha")
		}
		rec, _ = promoteRecordOf(open.Fields)
		_, err = b.k.Apply(ctx, broker.Change{
			Guards: []broker.Guard{broker.NotMember(promoteUsedKey, ref), broker.Unchanged(promoteOpenKey, open.Rev),
				broker.FieldIs(yes, "sha", sha).Reading(), broker.FieldIs(yes, "choice", PromoteYes).Reading()},
			Writes: []broker.Write{broker.RemoveOlder(promoteUsedKey, PromoteUsedKeep), broker.AddDated(promoteUsedKey, ref), broker.Drop(promoteOpenKey)}})
		if failed(err, 0) {
			return no("this yes was already used")
		}
		return err
	})
	if err != nil {
		return PromoteRecord{}, err
	}
	b.AuditAfter(ctx, promotionAudit(actor, ref, ref, AuditOK, "promotion yes used for "+sha))
	return rec, nil
}
