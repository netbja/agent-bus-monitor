package bus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
)

// The drain ask (quiet-update-drain spec
// docs/superpowers/specs/2026-11-30-quiet-update-drain-design.md §3, §4):
// after an update restarted a project's dispatcher on the target build, the
// updater asks the person whether to move the agents still on an older
// holder. The question id binds the project, the target build and the
// release tag, so a yes covers exactly one drain: a newer install, a new
// build, makes it void.

// UpdaterSender is the sender of the drain ask, the identity the updater's
// reports already use: reserved like SystemSender and RetroSender, so no
// agent opens or closes an ask under it (agentbus ask, rolecfg).
const UpdaterSender = "updater"

// ReservedSender reports a name agentbus's own asks are sent under, which no
// role may take and agentbus ask refuses.
func ReservedSender(name string) bool {
	return name == SystemSender || name == RetroSender || name == UpdaterSender
}

// The drain ask's three choices (§4).
const (
	DrainYes        = "Yes"
	DrainYesUnknown = "Yes, also move agents with unknown background work"
	DrainNo         = "No"
)

// DrainQID is the drain question's id: drain-<first 16 hex of
// SHA-256(project, NUL, build, NUL, tag)> (§3).
func DrainQID(project, build, tag string) string {
	sum := sha256.Sum256([]byte(project + "\x00" + build + "\x00" + tag))
	return "drain-" + hex.EncodeToString(sum[:])[:16]
}

// DrainAgent is an agent on an older holder build, as the ask names it:
// Unknown when its background work cannot be judged, NoResume when its
// conversation cannot be resumed (no answer to this ask moves it).
type DrainAgent struct {
	Name     string `json:"name"`
	Build    string `json:"build"`
	Unknown  bool   `json:"unknown,omitempty"`
	NoResume bool   `json:"no_resume,omitempty"`
}

// joinCapped joins parts with sep within max runes, ending with "and N more"
// when some do not fit.
func joinCapped(parts []string, sep string, max int) string {
	out := ""
	for i, p := range parts {
		next := p
		if i > 0 {
			next = out + sep + p
		}
		more := ""
		if left := len(parts) - i - 1; left > 0 {
			more = fmt.Sprintf(" and %d more", left)
		}
		if utf8.RuneCountInString(next+more) > max {
			if i == 0 {
				return fmt.Sprintf("%d agents", len(parts))
			}
			return out + fmt.Sprintf(" and %d more", len(parts)-i)
		}
		out = next
	}
	return out
}

// DrainAskDef is the ask of §4: from updater, one question, header Drain,
// the agents on old builds in its context, and the three choices; the
// second names the agents it adds, whose background state is unknown, and
// warns. An agent whose conversation cannot be resumed stays on every answer
// (dev-review D.2): that it starts a new one is asked in its own words, by
// holder drain, of its terminal.
func DrainAskDef(project, build, tag string, agents []DrainAgent) AskDef {
	var all, unknown []string
	stays := 0 // unknown too, and not moved by the second yes
	for _, a := range agents {
		all = append(all, a.Name+" ("+a.Build+")")
		switch {
		case a.Unknown && a.NoResume:
			stays++
		case a.Unknown:
			unknown = append(unknown, a.Name)
		}
	}
	rules := " Each is moved only when idle, and its conversation resumes; one whose conversation cannot be resumed stays. Agents at work are retried every 5 minutes until moved, while " + tag + " is the installed build."
	head := fmt.Sprintf("%d agent(s) run on an older holder: ", len(agents))
	ctx := head + joinCapped(all, ", ", askMaxContext-utf8.RuneCountInString(head+"."+rules)) + "." + rules
	warn := ": their background shells are killed when they move; an agent with background work running is still retried; one whose conversation cannot be resumed stays."
	two := "As Yes; no agent's background state is unknown now; an agent with background work running is still retried; one whose conversation cannot be resumed stays."
	if stays > 0 {
		two = "As Yes now: no agent whose background state is unknown has a conversation that can be resumed either, so it stays; an agent with background work running is still retried."
	}
	if len(unknown) > 0 {
		lead := "Also moves "
		two = lead + joinCapped(unknown, ", ", askMaxDescription-utf8.RuneCountInString(lead+warn)) + warn
	}
	return AskDef{From: UpdaterSender, Title: "Move " + project + "'s agents to " + tag, Questions: []AskQuestion{{
		ID: DrainQID(project, build, tag), Header: "Drain", Context: ctx,
		Question: "Move " + project + "'s agents from the older holder to " + tag + "?",
		Options: []AskOption{
			{Label: DrainYes, Recommended: true, Description: "Idle agents move; one with background work running is retried; one whose background state is unknown, or whose conversation cannot be resumed, stays (named in the report)."},
			{Label: DrainYesUnknown, Description: two},
			{Label: DrainNo, Description: "Nothing is moved; the older holder stays until agentbus holder drain " + project + "."},
		}}}}
}

// OpenDrainAsk opens def from updater, replacing updater's open ask in this
// project when there is one (one slot per sender: an earlier install's ask is
// superseded; its question id differs, so no answer carries over).
func (b *Bus) OpenDrainAsk(ctx context.Context, def AskDef) (string, error) {
	if def.From != UpdaterSender {
		return "", fmt.Errorf("a drain ask is updater's, not %s's", def.From)
	}
	for try := 0; try < 3; try++ {
		open, err := b.r.HGet(ctx, AsksKey(b.project), "open:"+UpdaterSender).Result()
		if errors.Is(err, redis.Nil) {
			open = ""
		} else if err != nil {
			return "", err
		}
		if open != "" {
			st, err := b.r.HGet(ctx, AsksKey(b.project), open+"|s").Result()
			if err != nil && !errors.Is(err, redis.Nil) {
				return "", err
			}
			if st != "open" {
				open = ""
			}
		}
		id, _, err := b.Ask(ctx, def, open)
		if err == nil {
			return id, nil
		}
		// The slot changed between the read and the script: read it again.
		if !errors.Is(err, ErrAskRefused) || !(strings.Contains(err.Error(), askOpenWhy) || strings.Contains(err.Error(), "is not this agent's open ask")) {
			return "", err
		}
	}
	return "", errors.New("updater's open ask kept changing: not opened")
}

// DrainChoice is the person's answer to the drain question, as the
// updater's tick reads it (§5 step 1): DrainYes or DrainYesUnknown when
// TypedApproval proves it, DrainNo for a No, "" while it is not answered or
// was answered by updater itself, or withdrawn. A yes that TypedApproval
// does not prove, and any failed read, is an error: the tick keeps the
// record and runs nothing.
func (b *Bus) DrainChoice(ctx context.Context, askID, qid string) (string, error) {
	raw, err := b.r.HGet(ctx, AsksKey(b.project), askID+"|a|"+qid).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var a AskAnswer
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return "", fmt.Errorf("the answer to %s %s cannot be read: %w", askID, qid, err)
	}
	switch {
	case a.Withdrawn || a.By == UpdaterSender:
		return "", nil
	case a.Choice == DrainNo:
		return DrainNo, nil
	case a.Choice == DrainYes || a.Choice == DrainYesUnknown:
		if _, err := b.TypedApproval(ctx, askID, qid, a.Choice); err != nil {
			return "", err
		}
		if err := b.drainYesProven(ctx, askID, qid, a); err != nil {
			return "", err
		}
		return a.Choice, nil
	}
	return "", nil
}

// DrainApproved is holder drain --approved's gate (§5.2): askID is updater's
// ask in this project, it holds the question of DrainQID(project, build,
// tag), and the person typed one of the two yes choices to it. It returns
// that choice; anything else, a failed read included, is an error.
func (b *Bus) DrainApproved(ctx context.Context, askID, build, tag string) (string, error) {
	def, err := b.askDef(ctx, askID)
	if err != nil {
		return "", fmt.Errorf("ask %s: %w", askID, err)
	}
	if def.From != UpdaterSender {
		return "", fmt.Errorf("ask %s is %s's, not updater's", askID, def.From)
	}
	qid := DrainQID(b.project, build, tag)
	has := false
	for _, q := range def.Questions {
		has = has || q.ID == qid
	}
	if !has {
		return "", fmt.Errorf("ask %s is not the drain of %s to %s (%s)", askID, b.project, tag, build)
	}
	var whys []string
	for _, c := range []string{DrainYes, DrainYesUnknown} {
		_, err := b.TypedApproval(ctx, askID, qid, c)
		if err == nil {
			// The typed reply and the answer are writable by any agent:
			// busmon's proof is the person's (security F1).
			a, err := b.drainAnswer(ctx, askID, qid)
			if err != nil {
				return "", err
			}
			if err := b.drainYesProven(ctx, askID, qid, a); err != nil {
				return "", err
			}
			return c, nil
		}
		whys = append(whys, err.Error())
	}
	return "", errors.New(strings.Join(whys, "; "))
}

// DrainYesKey is {p}:drainyes:<ask id>, the proof of the person's typed yes
// to updater's drain ask: the question, the choice, who and when. Under the
// broker ACL only busmon (and admin) writes it (aclPersonOnly), as the
// merge yes's proof: an agent can answer the ask and append a typed-looking
// reply, never this key (security on quiet-update-drain-build, F1).
func DrainYesKey(project, askID string) string { return project + ":drainyes:" + askID }

// ErrDrainACLOff: with the broker ACL off every client writes every key, so
// no drain yes is proven; the person drains by hand.
var ErrDrainACLOff = errors.New("the broker ACL is not enforced, so no drain yes can be proven: run agentbus holder drain <project> in your own shell, or turn broker.acl on (./setup.sh acl on)")

// drainACL is nil when the broker enforces its ACL (MergeACLEnforced's
// probe); ErrDrainACLOff, or the probe's failure, otherwise.
func (b *Bus) drainACL(ctx context.Context) error {
	err := b.MergeACLEnforced(ctx)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrMergeACLOff):
		return fmt.Errorf("%w (%v)", ErrDrainACLOff, err)
	}
	return fmt.Errorf("cannot tell whether the broker ACL is on, so no drain yes is proven: %w", err)
}

// TypedDrainApproval is busmon's answer of a yes to updater's drain ask:
// the proof (DrainYesKey, busmon's alone under the ACL) and the answer (the
// reply typed=yes) in one script, on the ask named, not a replacement. Refused with the ACL off, for
// another sender's ask, a question it does not hold, or a choice that is no
// yes. busmon only (TestOnlyBusmonWritesDrainApprovals).
func (b *Bus) TypedDrainApproval(ctx context.Context, person, askID, qid, choice string) (string, int, error) {
	if !ValidName(person) {
		return "", 0, fmt.Errorf("invalid person %q", person)
	}
	if choice != DrainYes && choice != DrainYesUnknown {
		return "", 0, fmt.Errorf("%q is not a yes to the drain", choice)
	}
	def, err := b.askDef(ctx, askID)
	if err != nil {
		return "", 0, err
	}
	if def.From != UpdaterSender {
		return "", 0, fmt.Errorf("ask %s is %s's, not updater's", askID, def.From)
	}
	if err := b.drainACL(ctx); err != nil {
		return "", 0, err
	}
	// One script writes the proof and the answer: an agent's answer cannot
	// land between them and take the proof (reviewer-codex on f1a98e73).
	return b.answer(ctx, askID, qid, person, choice, "", DrainYesKey(b.project, askID))
}

// drainAnswer is the recorded answer to askID's question qid.
func (b *Bus) drainAnswer(ctx context.Context, askID, qid string) (AskAnswer, error) {
	var a AskAnswer
	raw, err := b.r.HGet(ctx, AsksKey(b.project), askID+"|a|"+qid).Result()
	if err != nil {
		return a, fmt.Errorf("the answer to %s %s: %w", askID, qid, err)
	}
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return a, fmt.Errorf("the answer to %s %s cannot be read: %w", askID, qid, err)
	}
	return a, nil
}

// drainYesProven is nil when the broker enforces its ACL and busmon's proof
// for askID names this question, the answer's choice and its person. A
// failed read, a missing or different proof, is an error.
func (b *Bus) drainYesProven(ctx context.Context, askID, qid string, a AskAnswer) error {
	if err := b.drainACL(ctx); err != nil {
		return err
	}
	p, err := b.r.HGetAll(ctx, DrainYesKey(b.project, askID)).Result()
	if err != nil {
		return fmt.Errorf("the drain yes's proof: %w", err)
	}
	if len(p) == 0 {
		return fmt.Errorf("no proof of the person's yes to %s (busmon writes it when the person answers)", askID)
	}
	if p["qid"] != qid || p["choice"] != a.Choice || p["by"] != a.By {
		return fmt.Errorf("the proof of %s is %s's %q to %s, not %s's %q to %s", askID, p["by"], p["choice"], p["qid"], a.By, a.Choice, qid)
	}
	return nil
}

// keepAnswered: KEYS asks, the ask's DrainYesKey. ARGV id, retention ms.
// Pushes an answered ask's expiry, and its proof's when there is one, to
// now + retention; ASK_GONE or ASK_NOT_ANSWERED otherwise.
var keepAnswered = redis.NewScript(sweepLua + `
local now = nowms()
local st = redis.call('HGET', KEYS[1], ARGV[1] .. '|s')
if not st then return redis.error_reply('ASK_GONE') end
if st ~= 'answered' then return redis.error_reply('ASK_NOT_ANSWERED') end
redis.call('HSET', KEYS[1], ARGV[1] .. '|e', tostring(now + tonumber(ARGV[2])))
if redis.call('EXISTS', KEYS[2]) == 1 then redis.call('PEXPIRE', KEYS[2], ARGV[2]) end
return 1`)

// KeepDrainAsk keeps updater's answered drain ask readable for another
// askRetention (quiet-update-drain Q2: a yes holds until a newer install,
// and the gate reads who asked): the updater calls it at each tick while
// the drain is pending. Any other ask, or one not answered, is refused.
func (b *Bus) KeepDrainAsk(ctx context.Context, askID string) error {
	def, err := b.askDef(ctx, askID)
	if err != nil {
		return fmt.Errorf("ask %s: %w", askID, err)
	}
	if def.From != UpdaterSender {
		return fmt.Errorf("ask %s is %s's, not updater's", askID, def.From)
	}
	return askErr(keepAnswered.Run(ctx, b.r, []string{AsksKey(b.project), DrainYesKey(b.project, askID)}, askID, askRetention.Milliseconds()).Err())
}

// DrainApprovalNow is the newest ask from updater in this project, when the
// person typed a yes to it for build and tag (§5.3: the health check stays
// amber while that drain retries): its id and the choice.
func (b *Bus) DrainApprovalNow(ctx context.Context, build, tag string) (string, string, error) {
	asks, err := b.Asks(ctx)
	if err != nil {
		return "", "", err
	}
	newest := ""
	var at int64
	for _, a := range asks {
		if a.From == UpdaterSender && (newest == "" || a.CreatedAt >= at) {
			newest, at = a.ID, a.CreatedAt
		}
	}
	if newest == "" {
		return "", "", errors.New("no drain ask")
	}
	c, err := b.DrainApproved(ctx, newest, build, tag)
	if err != nil {
		return "", "", err
	}
	return newest, c, nil
}
