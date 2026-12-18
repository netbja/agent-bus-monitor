package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
)

// The typed promotion (busmon-future §6): master proposes a dev head for
// main, the person types yes in busmon's dialog, master checks the yes and
// then pushes. Never one key, never the ask alone: {p}:asks is
// agent-writable, so everything the person sees and binds comes from
// master's record {p}:promote:open (aclMasterOnly), and the yes is proven by
// {p}:promoteyes:<ask id> (aclPersonOnly), written with the answer in one
// script that re-reads the record.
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

// PromoteYesKey is {p}:promoteyes:<ask id>, the proof of the person's typed
// yes to that proposal: its question, choice, person, time and the sha. The
// ask id is the nonce (as InstallYesKey, DrainYesKey): an ask is answered
// once, and master learns it from the reply's ref.
func PromoteYesKey(project, askID string) string { return project + ":promoteyes:" + askID }

// PromoteUsedKey is {p}:promote:used, the asks whose yes a promotion used,
// scored by Redis TIME (promote-noperm): master's, so master never deletes
// the person's proof (busmon's alone) and a yes still promotes once.
func PromoteUsedKey(project string) string { return project + ":promote:used" }

// PromoteUsedKeep is how long a used ask stays in PromoteUsedKey: the
// proof's own life (the ask's retention, its PEXPIRE in the answer script),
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

// promoteOpenWrite: KEYS[1] {p}:promote:open; ARGV ask, sha, count, check.
// The record is replaced whole, stamped with Redis TIME.
var promoteOpenWrite = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('DEL', KEYS[1])
redis.call('HSET', KEYS[1], 'ask', ARGV[1], 'sha', ARGV[2], 'count', ARGV[3], 'check', ARGV[4], 'at', tostring(now))
return 1`)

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
	replaces := ""
	if rec, ok, err := b.PromoteOpen(ctx); err != nil {
		return "", err
	} else if ok {
		open, err := b.r.HGet(ctx, AsksKey(b.project), "open:master").Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return "", err
		}
		if open == rec.Ask {
			replaces = open
		}
	}
	id, _, err := b.Ask(ctx, promoteAskDef(sha), replaces)
	if err != nil {
		return "", err
	}
	if err := promoteOpenWrite.Run(ctx, b.r, []string{PromoteOpenKey(b.project)}, id, sha, strconv.Itoa(count), strings.Join(check, "\n")).Err(); err != nil {
		return "", err
	}
	return id, nil
}

// PromoteOpen reads {p}:promote:open; false when there is none, or it is not
// whole (no ask or no full sha: drawn as nothing).
func (b *Bus) PromoteOpen(ctx context.Context) (PromoteRecord, bool, error) {
	h, err := b.r.HGetAll(ctx, PromoteOpenKey(b.project)).Result()
	if err != nil {
		return PromoteRecord{}, false, err
	}
	return promoteRecordOf(h)
}

func promoteRecordOf(h map[string]string) (PromoteRecord, bool, error) {
	if len(h) == 0 || h["ask"] == "" || !ValidHead(h["sha"]) {
		return PromoteRecord{}, false, nil
	}
	rec := PromoteRecord{Ask: h["ask"], Sha: h["sha"]}
	rec.Count, _ = strconv.Atoi(h["count"])
	rec.At, _ = strconv.ParseInt(h["at"], 10, 64)
	if h["check"] != "" {
		rec.Check = strings.Split(h["check"], "\n")
	}
	return rec, true, nil
}

func promotionAudit(actor, askID, id, outcome, detail string) AuditEntry {
	return AuditEntry{Action: "promotion-approval", Actor: actor, Human: "yes", Typed: "yes", Target: "ask " + askID, Ref: id, Outcome: outcome, Detail: detail}
}

// TypedPromotionApproval is the person's typed yes in busmon's dialog (§6.2
// step 2): under the enforced ACL, the answer to master's ask askID and the
// proof PromoteYesKey holding sha, in the one answer script, which refuses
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
	id, _, err := b.answerGuarded(ctx, askID, PromoteQID(sha), person, PromoteYes, "", PromoteYesKey(b.project, askID), "", PromoteOpenKey(b.project), sha)
	if err != nil {
		return "", err
	}
	b.AuditAfter(ctx, promotionAudit(person, askID, id, AuditOK, "promotion yes written for "+sha))
	return id, nil
}

// promoteConsume: KEYS {p}:promote:open, {p}:promote:used; ARGV sha, ask
// id, PromoteUsedKeep in ms, the proof's key. The record must name the ask
// and the sha, the proof hold that sha and a yes, and the ask not be used
// yet; then the ask is recorded used (by Redis TIME) and the record
// deleted: one yes promotes once. The proof is the person's (busmon's alone
// under the ACL) and only read: it is named in ARGV, not KEYS, because the
// broker checks a script's KEYS for read and write, which master's user has
// not on it; its HMGET is checked as the read it is (promote-noperm).
// Returns the record's count, check and time, or an error code.
var promoteConsume = redis.NewScript(`
local o = redis.call('HMGET', KEYS[1], 'ask', 'sha', 'count', 'check', 'at')
if not o[1] then return redis.error_reply('PROMOTE_NONE no promotion is open') end
if o[1] ~= ARGV[2] then return redis.error_reply('PROMOTE_ASK the open promotion is another ask') end
if o[2] ~= ARGV[1] then return redis.error_reply('PROMOTE_SHA the open promotion is another sha') end
local p = redis.call('HMGET', ARGV[4], 'sha', 'choice')
if not p[1] then return redis.error_reply('PROMOTE_PROOF busmon wrote no proof (a reply alone is not the person yes)') end
if p[1] ~= ARGV[1] or p[2] ~= 'yes' then return redis.error_reply('PROMOTE_PROOF the proof is not a yes to this sha') end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', now - tonumber(ARGV[3]))
if redis.call('ZADD', KEYS[2], 'NX', now, ARGV[2]) == 0 then return redis.error_reply('PROMOTE_USED this yes was already used') end
redis.call('DEL', KEYS[1])
return {o[3] or '', o[4] or '', o[5] or ''}`)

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
	if !ValidHead(sha) || ref == "" {
		return PromoteRecord{}, fmt.Errorf("%w: a full sha and the yes's ref (the ask id) are needed", ErrPromoteNoApproval)
	}
	res, err := promoteConsume.Run(ctx, b.r, []string{PromoteOpenKey(b.project), PromoteUsedKey(b.project)}, sha, ref, PromoteUsedKeep.Milliseconds(), PromoteYesKey(b.project, ref)).StringSlice()
	if err != nil {
		if msg := err.Error(); strings.HasPrefix(msg, "PROMOTE_") {
			_, why, _ := strings.Cut(msg, " ")
			return PromoteRecord{}, fmt.Errorf("%w: %s", ErrPromoteNoApproval, why)
		}
		return PromoteRecord{}, err
	}
	rec, _, _ := promoteRecordOf(map[string]string{"ask": ref, "sha": sha, "count": res[0], "check": res[1], "at": res[2]})
	b.AuditAfter(ctx, promotionAudit(actor, ref, ref, AuditOK, "promotion yes used for "+sha))
	return rec, nil
}
