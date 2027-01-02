package bus

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// The person's yes to merge a PR, and master's one check of it (spec
// docs/superpowers/specs/2026-11-29-merge-ready-design.md §6, step 3).
// busmon's m, then y or a click on its button (the word guardrail typed, on a
// guardrail row), writes the yes (TypedMergeApproval, busmon only:
// TestOnlyBusmonWritesMergeApprovals); `agentbus merge approved`, master's,
// checks and consumes it (MergeApproved). Each confirmation is its own ref,
// merge:<n>:<16 hex>, so no earlier yes is ever the one checked.

// MergeYesKey is {p}:mergeyes:pr<n>-<nonce>, the proof of one yes:
// its head, its writer and the Redis TIME it was written (ms), expiring after
// MergeUsedKeep. Under the broker ACL only busmon (and admin) may write it
// (aclPersonOnly): an agent, master included, can append a reply to the cmd
// stream that looks typed, never this key (reviewer-codex r1). With
// broker.acl off every client may write every key, as for any yes.
func MergeYesKey(project string, n int, nonce string) string {
	return project + ":mergeyes:" + "pr" + strconv.Itoa(n) + "-" + nonce
}

// yesProof adds to c the proof k of person's yes to merge at head, never in place
// of another.
func yesProof(c *broker.Change, k broker.Key, head, person string) {
	c.Guards = append(c.Guards, broker.Absent(k))
	c.Writes = append(c.Writes, broker.Put(k, broker.T("head"), broker.T(head)), broker.Put(k, broker.T("by"), broker.T(person)),
		broker.Put(k, broker.T("at"), broker.Now()), broker.Expire(k, MergeUsedKeep))
}

// MergeUsedKey is {p}:merge:used, the refs a check consumed, dated by the
// broker's time of their use: written only by MergeApproved; a
// forged member can only refuse a merge, never allow one.
func MergeUsedKey(project string) string { return project + ":merge:used" }

const mergeUsedKey broker.Key = "merge:used"

// MergeUsedKeep: a consumed ref is kept a day, past which its yes is
// expired anyway (merge.approval_max is at most a day).
const MergeUsedKeep = 24 * time.Hour

// MergeQueueFresh: the merge queue's last success must be at most two passes
// old (2 * the dispatcher's mergeQueueEvery, held by a test in
// internal/dispatchsvc) for a yes to pass (§6 step 4).
const MergeQueueFresh = 10 * time.Minute

// The refusals a caller tells apart; each is wrapped with its detail.
var (
	ErrMergeACLOff          = errors.New("the broker ACL is not enforced, so no merge yes can be proven: the person merges in their own shell, or turns broker.acl on (./setup.sh acl on)")
	ErrMergeApprovalUsed    = errors.New("this yes was already used: the person must confirm again")
	ErrMergeApprovalExpired = errors.New("this yes has expired: the person must confirm again")
	ErrMergeQueueNotCurrent = errors.New("the merge queue is not current: wait for its next pass")
	ErrMergeNotMergeable    = errors.New("the PR is not mergeable at that head")
	ErrMergeNoApproval      = errors.New("no yes from the person for this PR and head")
)

// errOldBroker is ErrMergeACLOff from a native broker, where broker.acl changes
// nothing: one whose build does not check who writes the person's records.
var errOldBroker error = oldBroker{}

type oldBroker struct{}

func (oldBroker) Error() string {
	return "the native broker that runs is older than its check of who says yes, so no yes can be proven: run agentbus broker restart, then give it again (broker.acl is Redis's alone)"
}

func (oldBroker) Is(target error) bool {
	return target == ErrMergeACLOff || target == ErrDrainACLOff || target == ErrInstallACLOff
}

const mergeRefPrefix = "merge:"

// MergeApprovalPR is the PR number of a ref of the form merge:<n>:<16 lower
// hex>, false for any other.
func MergeApprovalPR(ref string) (int, bool) {
	n, _, ok := mergeRefParts(ref)
	return n, ok
}

// mergeRefParts are a merge:<n>:<16 lower hex> ref's number and nonce.
func mergeRefParts(ref string) (int, string, bool) {
	rest, ok := strings.CutPrefix(ref, mergeRefPrefix)
	if !ok {
		return 0, "", false
	}
	num, nonce, ok := strings.Cut(rest, ":")
	if !ok || len(nonce) != 16 || !isLowerHex(nonce) || num == "" || num[0] == '0' || !isAllDigits(num) || len(num) > 12 {
		return 0, "", false
	}
	n, err := strconv.Atoi(num)
	if err != nil || n < 1 {
		return 0, "", false
	}
	return n, nonce, true
}

func isLowerHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// TypedMergeApproval writes the person's yes to merge PR n at head. Its reply
// says typed=yes, the mark TypedApproval asks for: here it means that the
// person answered this question in busmon, with a key, a click or the word, not
// that the text is theirs. It writes
// first its proof (MergeYesKey, busmon's alone under the ACL), then a reply to
// master, typed=yes, human=yes, ref merge:<n>:<nonce> (16 hex from
// crypto/rand), qid head, said yes, which wakes master, then its record for the
// screens (mergeasked.go). It returns the ref and the entry id, and writes the
// approval's audit line. busmon only (guard test
// above).
func (b *Bus) TypedMergeApproval(ctx context.Context, person string, n int, head string) (ref, id string, err error) {
	return b.typedMergeApproval(ctx, person, n, head, false)
}

// typedMergeApproval is the one writer of both: guard also writes the
// guardrail proof (GuardYesKey), with the merge proof or neither.
func (b *Bus) typedMergeApproval(ctx context.Context, person string, n int, head string, guard bool) (ref, id string, err error) {
	if !ValidName(person) {
		return "", "", fmt.Errorf("invalid person %q", person)
	}
	if n < 1 {
		return "", "", fmt.Errorf("invalid PR number %d", n)
	}
	if !ValidHead(head) {
		return "", "", fmt.Errorf("the head must be a full commit SHA, not %q", head)
	}
	if err := b.MergeACLEnforced(ctx); err != nil {
		return "", "", err
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", err
	}
	nonce := hex.EncodeToString(raw[:])
	ref = mergeRefPrefix + strconv.Itoa(n) + ":" + nonce
	var c broker.Change
	yesProof(&c, b.record(MergeYesKey(b.project, n, nonce)), head, person)
	if guard {
		yesProof(&c, b.record(GuardYesKey(b.project, n, nonce)), head, person)
	}
	if _, err := b.k.Apply(ctx, c); errors.Is(err, broker.ErrConflict) {
		return "", "", errors.New("a merge yes with this nonce exists")
	} else if err != nil {
		return "", "", err
	}
	text := fmt.Sprintf("approve & merge PR %d at %s", n, head)
	id, err = b.cmd(ctx, person, "master", CmdReply, ref, text, map[string]string{
		"human": "yes", "typed": "yes", "qid": head, "said": "yes",
	})
	if err != nil {
		return "", "", err
	}
	detail := "merge yes written at " + head + " (" + ref + ")"
	if guard {
		detail = "merge yes with the guardrail word written at " + head + " (" + ref + ")"
	}
	// Display only (mergeasked.go): the yes is with master whatever happens
	// here. No error: busmon reads one as a yes not sent, and the person would
	// give it again.
	if err := b.putAsked(ctx, MergeSaidField(n, head), person); err != nil {
		detail += "; its card is not marked for another busmon: " + err.Error()
	}
	b.AuditAfter(ctx, mergeApprovalAudit(person, n, id, AuditOK, detail))
	return ref, id, nil
}

// MergeACLEnforced is nil when the broker enforces its ACL for this client
// (reviewer-codex r2: the proof is person-only only then): this connection is
// an ACL user, not default, and the default user cannot log in, neither with
// no password nor with any password this host knows (this connection's own and
// its broker URL's, REDIS_URL's whatever user it names, REDIS_PASSWORD, redis.env, the historical default, each ACL
// user's redis-<user>.env). A probe that cannot
// tell is an error: unknown is never enforced. The native broker has no users: it
// enforces the same by looking at the process that writes, and says so (Hello).
func (b *Bus) MergeACLEnforced(ctx context.Context) error {
	if b.mergeACL != nil {
		return b.mergeACL(ctx)
	}
	if b.native {
		h, err := b.k.Hello(ctx)
		if err != nil {
			return fmt.Errorf("cannot tell whether the broker checks who says yes: %w", err)
		}
		if !h.PersonOnly {
			return errOldBroker
		}
		return nil // it refuses the proof to any process but the person's
	}
	who, err := b.r.Do(ctx, "ACL", "WHOAMI").Text()
	if err != nil {
		return fmt.Errorf("cannot tell whether the broker ACL is on: %w", err)
	}
	if who == "default" {
		return fmt.Errorf("%w (this client is the default user)", ErrMergeACLOff)
	}
	return defaultUserOff(ctx, b.r.Options(), append(sharedPasswords(os.Getenv), b.conn.passwords()...))
}

// passwords are the passwords of the connection in use: the one it logs in
// with and the one its broker was given with. sharedPasswords reads this
// process's environment, which need not name that broker.
func (c *Conn) passwords() []string {
	var out []string
	if pw := c.r.Options().Password; pw != "" {
		out = append(out, pw)
	}
	if c.given != "" {
		out = append(out, c.given)
	}
	return out
}

// SetMergeACLCheck replaces MergeACLEnforced's broker probe (tests); nil
// restores it.
func (b *Bus) SetMergeACLCheck(f func(context.Context) error) { b.mergeACL = f }

// sharedPasswords are the default user's passwords this host knows, "" (no
// password) first.
func sharedPasswords(getenv func(string) string) []string {
	out := []string{"", LegacyPassword}
	if u := getenv("REDIS_URL"); u != "" {
		// Whatever user the URL names: a default user that reuses that
		// password logs in with it too (reviewer-codex r3).
		if opt, err := redis.ParseURL(u); err == nil && opt.Password != "" {
			out = append(out, opt.Password)
		}
	}
	if pw, err := resolvePassword(getenv); err == nil && pw != "" {
		out = append(out, pw)
	}
	for _, role := range ACLRoles { // each ACL user's file this host can read: a default user may reuse one
		if pw, err := ReadPassword(UserPasswordFile(getenv, role)); err == nil && pw != "" {
			out = append(out, pw)
		}
	}
	return out
}

// defaultUserOff: a connection as the default user with each password is
// refused by the broker (NOAUTH, WRONGPASS, disabled); one that answers PING
// means the default user is on. Each password is tried once: the broker logs
// every refusal, in a log it caps.
func defaultUserOff(ctx context.Context, base *redis.Options, passwords []string) error {
	tried := map[string]bool{}
	for _, pw := range passwords {
		if tried[pw] {
			continue
		}
		tried[pw] = true
		opt := *base
		opt.Username, opt.Password, opt.CredentialsProvider, opt.CredentialsProviderContext, opt.DB = "", pw, nil, nil, 0
		opt.MaxRetries, opt.PoolSize, opt.MinIdleConns = 0, 1, 0
		c := redis.NewClient(&opt)
		err := c.Ping(ctx).Err()
		c.Close()
		switch {
		case err == nil:
			return fmt.Errorf("%w (the default user logs in)", ErrMergeACLOff)
		case strings.Contains(err.Error(), "NOAUTH"), strings.Contains(err.Error(), "WRONGPASS"), strings.Contains(err.Error(), "disabled"):
		default:
			return fmt.Errorf("cannot tell whether the default user is off: %w", err)
		}
	}
	return nil
}

func mergeApprovalAudit(actor string, n int, id, outcome, detail string) AuditEntry {
	return AuditEntry{Action: "merge-approval", Actor: actor, Human: "yes", Typed: "yes", Target: "PR " + strconv.Itoa(n), Ref: id, Outcome: outcome, Detail: detail}
}

// MergeApproved is master's check before merging PR n at head on the
// person's yes ref (§6): ref is merge:<n>:<16 hex>; its proof (MergeYesKey,
// which only busmon may write under the ACL) names that head; TypedApproval
// finds the typed reply at that ref and head; the proof is at most max old by
// Redis TIME;
// the merge queue is current evidence and lists n at head mergeable; then
// the yes is consumed, once. It returns the yes's entry id. Any failure,
// a failed read included, is an error and consumes nothing (an expired yes
// and a consumed one excepted: they were already spent). The use and the
// expiry each write an audit line, as actor.
func (b *Bus) MergeApproved(ctx context.Context, actor string, n int, head, ref string, max time.Duration) (string, error) {
	if err := b.MergeACLEnforced(ctx); err != nil {
		return "", err
	}
	got, nonce, ok := mergeRefParts(ref)
	if !ok || got != n {
		return "", fmt.Errorf("%w: %q is not a merge:%d:<nonce> ref", ErrMergeNoApproval, ref, n)
	}
	if !ValidHead(head) {
		return "", fmt.Errorf("the head must be a full commit SHA, not %q", head)
	}
	proof, err := b.fields(ctx, b.record(MergeYesKey(b.project, n, nonce)))
	if err != nil {
		return "", err
	}
	if len(proof) == 0 {
		return "", fmt.Errorf("%w: busmon wrote no proof for %s (a reply alone is not the person's yes)", ErrMergeNoApproval, ref)
	}
	if proof["head"] != head {
		return "", fmt.Errorf("%w: the yes %s is for another head", ErrMergeNoApproval, ref)
	}
	at, err := strconv.ParseInt(proof["at"], 10, 64)
	if err != nil || at <= 0 {
		return "", fmt.Errorf("%w: the proof of %s has no time", ErrMergeNoApproval, ref)
	}
	id, err := b.TypedApproval(ctx, ref, head, "yes")
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrMergeNoApproval, err)
	}
	hello, err := b.k.Hello(ctx)
	if err != nil {
		return "", err
	}
	end := time.UnixMilli(at + max.Milliseconds()) // its last millisecond
	if hello.Time.UnixMilli() > end.UnixMilli() {
		return "", b.mergeExpired(ctx, actor, n, id, head, ref, max)
	}
	rec, err := b.MergeQueue(ctx)
	if err != nil {
		return "", err
	}
	if !rec.Fresh(hello.Time) {
		return "", ErrMergeQueueNotCurrent
	}
	if !mergeableAt(rec, n, head) {
		return "", fmt.Errorf("%w: PR %d is not listed mergeable at %s in the last pass", ErrMergeNotMergeable, n, head[:12])
	}
	if guardrailAt(rec, n, head) { // claude-bp §2.3: a guardrail or unclassified row needs the person's word
		if err := b.checkGuardYes(ctx, n, nonce, head, proof["by"]); err != nil {
			return "", err
		}
	}
	_, err = b.k.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.NotAfter(end), broker.NotMember(mergeUsedKey, ref)},
		Writes: []broker.Write{broker.RemoveOlder(mergeUsedKey, MergeUsedKeep), broker.AddDated(mergeUsedKey, ref)}})
	switch {
	case failed(err, 0):
		return "", b.mergeExpired(ctx, actor, n, id, head, ref, max)
	case failed(err, 1):
		return "", ErrMergeApprovalUsed
	case err != nil:
		return "", err
	}
	b.AuditAfter(ctx, mergeApprovalAudit(actor, n, id, AuditOK, "merge yes used at "+head+" ("+ref+")"))
	return id, nil
}

func (b *Bus) mergeExpired(ctx context.Context, actor string, n int, id, head, ref string, max time.Duration) error {
	b.AuditAfter(ctx, mergeApprovalAudit(actor, n, id, AuditRefused, "merge yes expired at "+head+" ("+ref+")"))
	return fmt.Errorf("%w (older than %s)", ErrMergeApprovalExpired, max)
}

// mergeableAt: the record lists PR n at head, Mergeable (green, or amber on
// CI not read alone), in its items or its blocked rows.
func mergeableAt(rec MergeQueueRecord, n int, head string) bool {
	for _, it := range append(append([]MergeItem{}, rec.Items...), rec.Blocked...) {
		if it.Number == n && it.Head == head && it.Mergeable {
			return true
		}
	}
	return false
}
