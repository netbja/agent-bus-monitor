package bus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
)

// The code-intel install ask (code-intel spec
// docs/superpowers/specs/2026-11-26-code-intel-design.md §10, §11 step 3b):
// an agent's agentbus code-intel install opens an ask, from that agent, that
// names each binary (version, source, checksum), the host and the directory;
// it installs on the person's yes. The question id binds the project, the
// host and the digest of what would be installed (the pins, the platform,
// the directory): a yes covers exactly that install, and a pin that moves
// makes it void. The yes is proven as the drain's is: busmon writes the
// proof key, the person's alone under the broker ACL (aclPersonOnly), with
// the answer in one script; an agent can answer the ask, never write it.

// The install question's two choices.
const (
	InstallYes = "Install"
	InstallNo  = "No"
)

// installQIDPrefix starts every install question id.
const installQIDPrefix = "codeintel-"

// InstallQID is the install question's id: codeintel-<first 16 hex of
// SHA-256(project, NUL, host, NUL, digest)>.
func InstallQID(project, host, digest string) string {
	sum := sha256.Sum256([]byte(project + "\x00" + host + "\x00" + digest))
	return installQIDPrefix + hex.EncodeToString(sum[:])[:16]
}

// InstallQuestion reports whether qid is an install question's id.
func InstallQuestion(qid string) bool { return strings.HasPrefix(qid, installQIDPrefix) }

// InstallTarget is where an install question would install: the host, the
// platform (GOOS/GOARCH) and the directory, the three inputs of its question
// id besides the pins and the project.
type InstallTarget struct {
	Host     string `json:"host"`
	Platform string `json:"platform"`
	Dir      string `json:"dir"`
}

// maxInstallField bounds each of the target's fields.
const maxInstallField = 200

// validateInstallTarget: an install question carries its target, and only
// an install question does; each field one printable line, 1 to 200
// characters.
func validateInstallTarget(q AskQuestion) error {
	switch {
	case !InstallQuestion(q.ID):
		return fmt.Errorf("an install target on question %q, which is no install question", q.ID)
	case q.Install == nil:
		return fmt.Errorf("install question %q has no target", q.ID)
	}
	for name, v := range map[string]string{"host": q.Install.Host, "platform": q.Install.Platform, "dir": q.Install.Dir} {
		if err := textField("install "+name, v, maxInstallField, true); err != nil {
			return err
		}
		if strings.ContainsFunc(v, func(r rune) bool { return !unicode.IsGraphic(r) }) {
			return fmt.Errorf("install %s: one line of printable characters", name)
		}
	}
	return nil
}

// InstallAskDef is the ask of step 3b: from agent, one question, header
// Code-intel, the binaries (one line each: name, version, source,
// checksum) in its context with the directory, and the two choices. The
// lines are cut to the context's limit, ending with how many more.
func InstallAskDef(agent, host, platform, dir, qid string, lines []string) AskDef {
	head := "On " + host + ", into " + dir + ", each built from its pinned source and kept only if its SHA-256 is the pin:"
	ctx := head
	tail := func(n int) string { return fmt.Sprintf("\n… and %d more (agentbus code-intel pins lists them)", n) }
	for i, l := range lines {
		next := ctx + "\n- " + l
		room := next // the last line needs no tail; any other keeps room for one
		if left := len(lines) - i - 1; left > 0 {
			room += tail(left)
		}
		if utf8.RuneCountInString(room) > askMaxContext {
			ctx += tail(len(lines) - i)
			break
		}
		ctx = next
	}
	return AskDef{From: agent, Title: "Install code-intel on " + host, Questions: []AskQuestion{{
		ID: qid, Header: "Code-intel", Context: ctx, Install: &InstallTarget{Host: host, Platform: platform, Dir: dir},
		Question: "Install code-intel's pinned binaries on " + host + " for " + agent + "?",
		Options: []AskOption{
			{Label: InstallYes, Description: "Build and install them; " + agent + " runs agentbus code-intel install again to do it. A checksum mismatch installs nothing."},
			{Label: InstallNo, Description: "Nothing is installed; code-intel stays off on this host (the grep fallback)."},
		}}}}
}

// InstallYesKey is {p}:installyes:<ask id>, the proof of the person's yes to
// an install ask: the question, the choice, who and when. Under the broker
// ACL only busmon (and admin) writes it (aclPersonOnly).
func InstallYesKey(project, askID string) string { return project + ":installyes:" + askID }

// ErrInstallACLOff: with the broker ACL off every client writes every key,
// so no install yes is proven; the person installs from their own shell.
var ErrInstallACLOff = errors.New("the broker ACL is not enforced, so no install yes can be proven: ask the person to run agentbus code-intel install in their own shell, or turn broker.acl on (./setup.sh acl on)")

// InstallProvable is nil when an install yes can be proven: the broker
// enforces its ACL (MergeACLEnforced's probe); ErrInstallACLOff, or the
// probe's failure, otherwise.
func (b *Bus) InstallProvable(ctx context.Context) error {
	err := b.MergeACLEnforced(ctx)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrMergeACLOff):
		return fmt.Errorf("%w (%v)", ErrInstallACLOff, err)
	}
	return fmt.Errorf("cannot tell whether the broker ACL is on, so no install yes is proven: %w", err)
}

// holdsQuestion: def has the question qid.
func holdsQuestion(def AskDef, qid string) bool {
	for _, q := range def.Questions {
		if q.ID == qid {
			return true
		}
	}
	return false
}

// TypedInstallApproval is busmon's answer of a yes to an install ask: the
// proof (InstallYesKey, busmon's alone under the ACL) and the answer (the
// reply typed=yes) in one script, on the ask named. Refused with the ACL off,
// for a question that is no install question or that the ask does not hold,
// or a choice that is no yes. busmon only (TestOnlyBusmonWritesInstallApprovals).
func (b *Bus) TypedInstallApproval(ctx context.Context, person, askID, qid, choice string) (string, int, error) {
	if !ValidName(person) {
		return "", 0, fmt.Errorf("invalid person %q", person)
	}
	if choice != InstallYes {
		return "", 0, fmt.Errorf("%q is not a yes to the install", choice)
	}
	if !InstallQuestion(qid) {
		return "", 0, fmt.Errorf("%q is not an install question", qid)
	}
	def, err := b.askDef(ctx, askID)
	if err != nil {
		return "", 0, err
	}
	if !holdsQuestion(def, qid) {
		return "", 0, fmt.Errorf("%w: ask %s holds no question %s", ErrAskRefused, askID, qid)
	}
	if err := b.InstallProvable(ctx); err != nil {
		return "", 0, err
	}
	return b.answer(ctx, askID, qid, person, choice, "", InstallYesKey(b.project, askID))
}

// Install answer states, as InstallAnswer reads them.
const (
	InstallOpen     = "open"     // asked, not answered yet
	InstallApproved = "approved" // the person's yes, proven
	InstallRefused  = "refused"  // the person's No
)

// InstallAnswer is the newest ask from agent that holds question qid, and
// its state: "" when there is none (or it was withdrawn); InstallOpen;
// InstallRefused for a No; InstallApproved only for the person's typed yes
// with busmon's proof under the enforced ACL. A yes not proven, and any
// failed read, is an error: nothing is installed.
func (b *Bus) InstallAnswer(ctx context.Context, agent, qid string) (string, string, error) {
	asks, err := b.Asks(ctx)
	if err != nil {
		return "", "", err
	}
	newest := ""
	var at int64
	for _, a := range asks {
		if a.From != agent {
			continue
		}
		for _, q := range a.Questions {
			if q.ID == qid && (newest == "" || a.CreatedAt >= at) {
				newest, at = a.ID, a.CreatedAt
			}
		}
	}
	if newest == "" {
		return "", "", nil
	}
	raw, err := b.r.HGet(ctx, AsksKey(b.project), newest+"|a|"+qid).Result()
	if errors.Is(err, redis.Nil) {
		st, err := b.r.HGet(ctx, AsksKey(b.project), newest+"|s").Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return "", "", err
		}
		if st == "open" {
			return newest, InstallOpen, nil
		}
		return "", "", nil // withdrawn or closed unanswered
	}
	if err != nil {
		return "", "", err
	}
	var a AskAnswer
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return "", "", fmt.Errorf("the answer to %s %s cannot be read: %w", newest, qid, err)
	}
	switch {
	case a.Withdrawn:
		return "", "", nil
	case a.Choice == InstallNo:
		return newest, InstallRefused, nil
	case a.Choice != InstallYes:
		return "", "", fmt.Errorf("ask %s's answer %q is no choice of the install", newest, a.Choice)
	}
	if _, err := b.TypedApproval(ctx, newest, qid, InstallYes); err != nil {
		return "", "", err
	}
	if err := b.InstallProvable(ctx); err != nil {
		return "", "", err
	}
	p, err := b.r.HGetAll(ctx, InstallYesKey(b.project, newest)).Result()
	if err != nil {
		return "", "", fmt.Errorf("the install yes's proof: %w", err)
	}
	if len(p) == 0 {
		return "", "", fmt.Errorf("no proof of the person's yes to %s (busmon writes it when the person answers)", newest)
	}
	if p["qid"] != qid || p["choice"] != a.Choice || p["by"] != a.By {
		return "", "", fmt.Errorf("the proof of %s is %s's %q to %s, not %s's %q to %s", newest, p["by"], p["choice"], p["qid"], a.By, a.Choice, qid)
	}
	return newest, InstallApproved, nil
}
