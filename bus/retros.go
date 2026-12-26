package bus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Retros (self-improving loop, step 2; spec
// docs/superpowers/specs/2026-11-24-self-improving-loop-design.md §4-§7):
// the {p}:retros hash, the working state of every filed retro.
//
//	<task>                 the retro's record (RetroRecord, JSON)
//	rej|<file>|<lesson>    a rejected proposal as an earlier release wrote
//	                       it here; master's next route or unreject moves it
//
// The rejected proposals themselves are {p}:retros:rejected, a master-only
// kind (security on retro-yes-parser): field <file>|<lesson>, normalised,
// value <task>#<n> (§6). Every agent reads it; only master writes it.
//
// A retro's ask is the retro author's (RetroSender), never master's: one is
// open at a time, the rest wait queued; the answers go to master.

// RetroSender is the author of every retro ask: a reserved name like
// SystemSender, never an agent's (agentbus ask refuses it, no role takes it).
// Its one ask slot is open:retro, so a retro never blocks master's asks.
const RetroSender = "retro"

// RetroAnswerTo is who a retro ask's answers go to, and wake: master runs
// route once the ask closes (§6).
const RetroAnswerTo = "master"

// RetroDocs is the role that applies a routed retro (the person's Q1 A).
const RetroDocs = "docs"

// RetroMaxRows: at most three proposals a retro (§4, the bloat guard).
const RetroMaxRows = 3

// A retro's states.
const (
	RetroQueued = "queued" // filed, its ask waiting for the retro slot
	RetroOpen   = "open"   // its ask is open, or answered and not routed yet
	RetroRouted = "routed" // retro-apply sent to docs, the outcomes recorded
	RetroClosed = "closed" // docs delivered it (retro close --pr)
)

// A proposal's outcome (§6): accepted only by RetroApproved.
const (
	OutcomeAccepted   = "accepted"
	OutcomeRejected   = "rejected"
	OutcomeLater      = "later"
	OutcomeUnanswered = "unanswered"
	// OutcomeUnverified: the person answered yes, but no reply entry proves
	// it any more (trimmed from the stream, not in the archive read): not
	// applied, and never rejected (foureyes on r1).
	OutcomeUnverified = "unverified"
	// OutcomeToConfirm: a yes with more words ("1 — yes, apply it …"):
	// neither the bare yes that approves nor a no; never applied, never
	// rejected, the person confirms it with a bare yes in a later retro.
	OutcomeToConfirm = "to confirm"
)

// ApprovalArchive reads the history archive's reply entries to ask askID
// (ref = askID), as Events; the CLI reads the archive (bus does not).
type ApprovalArchive func(ctx context.Context, askID string) ([]Event, error)

// SetApprovalArchive makes the approval checks (TypedApproval: retros, plan drafts) read the archive too (retro spec §5: the
// reply "stays in the stream or in the history archive"); nil: the stream
// alone. A failed archive read is an error, never a refusal.
func (b *Bus) SetApprovalArchive(f ApprovalArchive) { b.approvalArchive = f }

// ErrApprovalArchive marks a failed archive read.
var ErrApprovalArchive = errors.New("reading the history archive")

// ErrArchiveNotReady is an ApprovalArchive's answer while the project's
// archive is not made yet. A reply the stream holds stands, being the newest;
// one it no longer holds may be in there, so its absence is a failed read
// (ErrApprovalArchive), never "not answered".
var ErrArchiveNotReady = errors.New("a reply may be missed")

// RetroDestinations are a row's destination column's values (§4 point 4).
var RetroDestinations = []string{"skill", "context", "new skill"}

// RetroBlobAbsent is a new skill's recorded blob: its file absent on the
// base at propose time.
const RetroBlobAbsent = "absent"

// RetrosKey is the {p}:retros hash.
func RetrosKey(project string) string { return project + ":retros" }

const (
	retrosKey        broker.Key = "retros"
	retroRejectedKey broker.Key = "retros:rejected"
)

// RetroRow is one proposal: the table's columns, and the target file's git
// blob id read at propose time (RetroBlobAbsent for a new skill).
type RetroRow struct {
	N           int      `json:"n"`
	Lesson      string   `json:"lesson"`
	Evidence    []string `json:"evidence"`
	Destination string   `json:"destination"`
	File        string   `json:"file"`
	Change      string   `json:"change"`
	Blob        string   `json:"blob"`
	// Patch is the exact text, a unified diff of File against Blob, and
	// Digest its RetroPatchDigest (retro-peer §4.1, §10 step 2). A record
	// filed before step 2 has neither: retro apply refuses its rows.
	Patch  string `json:"patch,omitempty"`
	Digest string `json:"digest,omitempty"`
	// Scope is the proposer's tag, project or general, and Escalate its
	// escalate tag (§5, §7.1, step 3). ScopeRead is what propose's check
	// read: project stays project; general is read as project when its
	// added text names something of this project, ScopeWhy saying which
	// kind (never the value). A record filed before step 3 has none.
	Scope     string `json:"scope,omitempty"`
	Escalate  bool   `json:"escalate,omitempty"`
	ScopeRead string `json:"scope_read,omitempty"`
	ScopeWhy  string `json:"scope_why,omitempty"`
}

// RetroOutcome is a proposal's outcome at route, with the entry id that
// decided it ("" for unanswered).
type RetroOutcome struct {
	N       int    `json:"n"`
	Outcome string `json:"outcome"`
	Entry   string `json:"entry,omitempty"`
	// Digest is an accepted row's question digest at route
	// (RetroQuestionDigest): the text approved, which RetroAccepted holds
	// the row to (retro-peer-approval §6.4, reviewer-codex on baca405e).
	Digest string `json:"digest,omitempty"`
}

// RetroRecord is a filed retro.
type RetroRecord struct {
	Task      string         `json:"task"`
	Owner     string         `json:"owner"`
	Root      string         `json:"root"`
	Rows      []RetroRow     `json:"rows"`
	Notes     []string       `json:"notes,omitempty"` // the propose's notes for the person (a file past retro.prune_lines)
	State     string         `json:"state"`
	AskID     string         `json:"ask_id,omitempty"`
	CreatedAt int64          `json:"created_at"` // Redis TIME, Unix ms
	Outcomes  []RetroOutcome `json:"outcomes,omitempty"`
	Apply     string         `json:"apply,omitempty"` // the retro-apply request's task
	PR        int            `json:"pr,omitempty"`
}

// NormLesson is a lesson as the rejected list compares it: lower case,
// whitespace collapsed (§6).
func NormLesson(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// RetroRejectedKey is the rejected list, master's alone at the broker.
func RetroRejectedKey(project string) string { return project + ":retros:rejected" }

// rejectedHashField is a proposal's field in RetroRejectedKey.
func rejectedHashField(file, lesson string) string { return file + "|" + NormLesson(lesson) }

// rejectedField is the same proposal as an earlier release wrote it in
// {p}:retros: still read until master's next act moves it.
func rejectedField(file, lesson string) string {
	return legacyRejected + rejectedHashField(file, lesson)
}

const legacyRejected = "rej|"

// retroRejectedMoved is the list's field marking the legacy fields moved,
// once (security F1 on c32cc6d6): from then on no rej| field of {p}:retros
// is read or moved. It holds no "|", so it is never a proposal's field.
const retroRejectedMoved = "moved"

// moveRejected moves the legacy rej| fields, once (master's: it writes the
// master-only key): each is dropped from {p}:retros; only one that names a real
// rejection (legacyRejection) goes to the list, where a value already held
// stays. Then the move is marked done. A broker whose users.acl predates the
// master-only kind refuses it (ErrDenied): the fields then stay where they are,
// still read.
func (b *Bus) moveRejected(ctx context.Context) error {
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.All(retrosKey), broker.All(retroRejectedKey))
		if err != nil {
			return err
		}
		filed, list := got.Found[0], got.Found[1]
		if _, done := list.Fields[retroRejectedMoved]; done {
			return nil
		}
		c := broker.Change{Guards: []broker.Guard{broker.Unchanged(retrosKey, filed.Rev), broker.Unchanged(retroRejectedKey, list.Rev)},
			Writes: []broker.Write{broker.Put(retroRejectedKey, broker.T(retroRejectedMoved), broker.Int(got.Time.Unix()))}}
		for f, from := range filed.Fields {
			field, legacy := strings.CutPrefix(f, legacyRejected)
			if !legacy {
				continue
			}
			c.Writes = append(c.Writes, broker.Remove(retrosKey, f))
			if _, kept := list.Fields[field]; !kept && legacyRejection(filed.Fields, field, from) {
				c.Writes = append(c.Writes, broker.Put(retroRejectedKey, broker.T(field), broker.T(from)))
			}
		}
		_, err = b.k.Apply(ctx, c)
		return err
	})
}

// legacyRejection says whether a legacy rejected field (<file>|<lesson>,
// value <task>#<n>) is one route wrote: its retro, in filed, routed or closed, its
// row n recorded rejected, that row's file and lesson the field's. An agent
// could write any rej| field; only these become master's.
func legacyRejection(filed map[string]string, field, from string) bool {
	task, num, _ := strings.Cut(from, "#")
	n, err := strconv.Atoi(num)
	if err != nil || !ValidName(task) {
		return false
	}
	rec, err := retroOf(filed, task)
	if err != nil || (rec.State != RetroRouted && rec.State != RetroClosed) || n < 1 || n > len(rec.Rows) || n > len(rec.Outcomes) {
		return false
	}
	row := rec.Rows[n-1]
	return rec.Outcomes[n-1].Outcome == OutcomeRejected && rejectedHashField(row.File, row.Lesson) == field
}

// errOlderACL names the remedy when master's write to the rejected list is
// refused: users.acl was made before the kind existed.
const errOlderACL = "the broker's users.acl may predate the master-only rejected list: run ./setup.sh acl off then acl on"

// RetroApplyName is retro-apply-<task>, for docs; for a task too long for
// a valid name, its first 11 characters and 8 hex of its sha256.
func RetroApplyName(task string) string {
	const prefix = "retro-apply-"
	if name := prefix + task; len(name) <= 32 {
		return name
	}
	sum := sha256.Sum256([]byte(task))
	return prefix + task[:11] + "-" + hex.EncodeToString(sum[:4])
}

// ValidateRetro checks a record's own shape (§4): its names, the root
// cause, one to three rows numbered 1..n with every column filled, bus ids
// as evidence, a known destination. The checks that need git, the streams
// or the archive are the caller's (agentbus retro propose).
func ValidateRetro(r RetroRecord) error {
	if !ValidName(r.Task) || !ValidName(r.Owner) {
		return fmt.Errorf("retro: invalid task or owner")
	}
	if err := textField("root cause", r.Root, askMaxContext/4, true); err != nil {
		return fmt.Errorf("retro: %w", err)
	}
	if len(r.Rows) == 0 || len(r.Rows) > RetroMaxRows {
		return fmt.Errorf("retro: 1 to %d proposals, not %d", RetroMaxRows, len(r.Rows))
	}
	for i, row := range r.Rows {
		where := fmt.Sprintf("retro: row %d", i+1)
		if row.N != i+1 {
			return fmt.Errorf("%s is numbered %d: number them 1..n", where, row.N)
		}
		for _, f := range []struct {
			name, v string
			max     int
		}{{"lesson", row.Lesson, askMaxQuestion}, {"destination", row.Destination, 16}, {"file", row.File, 200}, {"change", row.Change, 600}, {"blob", row.Blob, 64}} {
			if err := textField(where+" "+f.name, f.v, f.max, true); err != nil {
				return err
			}
		}
		if strings.Contains(row.File, "|") {
			return fmt.Errorf("%s: a file name with | is not a destination", where)
		}
		if err := ValidRetroRow(row); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		if err := validRetroScope(row); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		if len(row.Evidence) == 0 {
			return fmt.Errorf("%s has no evidence: a bus id is required", where)
		}
		for _, id := range row.Evidence {
			if !streamIDPattern.MatchString(id) {
				return fmt.Errorf("%s: evidence %q is not a bus id", where, id)
			}
		}
		ok := false
		for _, d := range RetroDestinations {
			ok = ok || row.Destination == d
		}
		if !ok {
			return fmt.Errorf("%s: destination %q is not one of %s", where, row.Destination, strings.Join(RetroDestinations, ", "))
		}
	}
	return nil
}

var (
	retroSkillFileRE  = regexp.MustCompile(`^skills/[a-z0-9][a-z0-9_-]*/SKILL\.md$`)
	retroRoleFileRE   = regexp.MustCompile(`^roles/[a-z0-9][a-z0-9_-]*\.md$`)
	retroLessonFileRE = regexp.MustCompile(`^docs/memory/lessons/[A-Za-z0-9][A-Za-z0-9._-]*\.md$`)
)

// RetroDestinationFile says whether file fits destination (§4 point 4): an
// existing skill (skills/<name>/SKILL.md, roles/<name>.md), a context file
// (AGENTS.md, CLAUDE.md, docs/memory/lessons/<note>.md), or a new skill
// (skills/<name>/SKILL.md). Propose checks it, and apply again on the bytes
// it applies (retro-peer §4.1: nothing downstream trusts the row).
func RetroDestinationFile(dest, file string) bool {
	if !CleanRetroPath(file) {
		return false
	}
	skill := retroSkillFileRE.MatchString(file)
	switch dest {
	case "skill":
		return skill || retroRoleFileRE.MatchString(file)
	case "context":
		return file == "AGENTS.md" || file == "CLAUDE.md" || retroLessonFileRE.MatchString(file)
	case "new skill":
		return skill
	}
	return false
}

// ValidRetroRow is every check a row's bytes allow, with no git and no bus
// read: its file is a destination of its kind (RetroDestinationFile) and
// its patch is valid (validRetroPatch). ValidateRetro runs it at propose,
// RetroApplicable before an apply.
func ValidRetroRow(row RetroRow) error {
	if !RetroDestinationFile(row.Destination, row.File) {
		return fmt.Errorf("%s is not a %s destination (skills/<name>/SKILL.md, roles/<name>.md, AGENTS.md, CLAUDE.md, docs/memory/lessons/<note>.md)", row.File, row.Destination)
	}
	return validRetroPatch(row)
}

// RetroScopes are a row's scope tags (§7.1).
var RetroScopes = []string{"project", "general"}

// validRetroScope checks a row's scope (§7.1): a tag of RetroScopes, and a
// read result that is one too, project for a project row (never
// challenged), and a short why.
func validRetroScope(row RetroRow) error {
	if !slices.Contains(RetroScopes, row.Scope) || !slices.Contains(RetroScopes, row.ScopeRead) {
		return fmt.Errorf("scope %q read %q: each is project or general", row.Scope, row.ScopeRead)
	}
	if row.Scope == "project" && row.ScopeRead != "project" {
		return errors.New("a project row is read as project: general is only ever narrowed")
	}
	return textField("scope_why", row.ScopeWhy, 200, false)
}

// retroClassLine is the ask's Class line (§5): the rules that send a row to
// the person, or none matched. Routing to the peers is step 4: until then
// every row is the person's, and the line says so.
func retroClassLine(row RetroRow) string { return "Class: " + RetroClassText(row) }

// RetroClassText is a row's class in words, as the ask, propose's report
// and retro show give it.
func RetroClassText(row RetroRow) string {
	c := RetroClass(row.File, row.Patch, row.Escalate, DefaultRetroPeers)
	if !c.Escalate {
		return "no rule matched (routing to the peers comes later: you decide)"
	}
	return "to the person (" + strings.Join(c.Reasons, "; ") + ")"
}

// RetroScopeText is a row's scope in words: as read, and the tag and why
// when the check narrowed it; "" for a row filed before scopes.
func RetroScopeText(row RetroRow) string {
	if row.Scope == "" {
		return ""
	}
	return strings.TrimPrefix(retroScopeLine(row), "Scope: ")
}

// retroScopeLine is the ask's Scope line: the scope as read, and the tag
// and why when the check narrowed it.
func retroScopeLine(row RetroRow) string {
	if row.ScopeRead != "" && row.ScopeRead != row.Scope {
		return fmt.Sprintf("Scope: %s (tagged %s: %s)", row.ScopeRead, row.Scope, row.ScopeWhy)
	}
	return "Scope: " + row.Scope
}

// validRetroPatch checks a row's exact patch (§4.1): there, at most
// RetroMaxPatch bytes, read by ParseRetroPatch as a change of the row's
// file, from /dev/null exactly when the file is absent on the base, and
// with Digest its RetroPatchDigest.
func validRetroPatch(row RetroRow) error {
	if strings.ContainsAny(row.File+row.Blob, "\n\r") {
		return errors.New("a file or blob with a line break") // the digest keeps its fields apart by newlines
	}
	if row.Patch == "" {
		return errors.New("no patch: write the exact text as a unified diff of the file on the base")
	}
	if len(row.Patch) > RetroMaxPatch {
		return fmt.Errorf("its patch is %d bytes, over %d: a retro rule is a few sentences", len(row.Patch), RetroMaxPatch)
	}
	p, err := ParseRetroPatch(row.File, row.Patch)
	if err != nil {
		return err
	}
	if p.New != (row.Blob == RetroBlobAbsent) {
		return fmt.Errorf("a patch from /dev/null is for a file absent on the base, and only for it (blob %s)", row.Blob)
	}
	if row.Digest != RetroPatchDigest(row.File, row.Blob, row.Patch) {
		return errors.New("its digest is not the patch's (sha256 of file, blob and patch)")
	}
	return nil
}

// retroAskDef is the retro's ask (§4): from RetroSender, one question p<n>
// per proposal (the lesson; the root cause, file, change, evidence, the
// patch's digest and the patch itself as its context, so the person's yes
// binds the exact text: RetroQuestionDigest), each answered yes, no or
// later. of is the retro's place in the queue ("retro 1 of N").
func retroAskDef(r RetroRecord, of int) AskDef {
	d := AskDef{From: RetroSender, Title: fmt.Sprintf("retro 1 of %d: %s", of, r.Task)}
	for _, row := range r.Rows {
		ctx := fmt.Sprintf("Root cause: %s\nFile: %s (%s)\nChange: %s\nEvidence: %s", r.Root, row.File, row.Destination, row.Change, strings.Join(row.Evidence, ", "))
		for _, n := range r.Notes {
			ctx += "\nNote: " + n
		}
		if row.Scope != "" {
			ctx += "\n" + retroScopeLine(row)
		}
		if row.Patch != "" {
			ctx += "\n" + retroClassLine(row) + "\nDigest: " + row.Digest + "\nPatch:\n" + row.Patch
		}
		d.Questions = append(d.Questions, AskQuestion{ID: "p" + strconv.Itoa(row.N), Header: "Retro #" + strconv.Itoa(row.N), Question: row.Lesson, Context: ctx,
			Options: []AskOption{{Label: "yes", Description: "apply it"}, {Label: "no", Description: "reject it: never proposed again"}, {Label: "later", Description: "not now: a later retro may propose it again"}}})
	}
	return d
}

// RetroPropose files r (§4): checked (ValidateRetro, its ask), stored as
// queued with the Redis time, refused over cap retros since dayStart (0 =
// no cap), or when a row repeats a rejected proposal, in one change with these
// checks: a rejection master routes meanwhile is seen; then its ask is
// opened if the retro slot is free. It returns the record as stored.
func (b *Bus) RetroPropose(ctx context.Context, r RetroRecord, cap int, dayStart int64) (RetroRecord, error) {
	if err := ValidateRetro(r); err != nil {
		return RetroRecord{}, err
	}
	if err := ValidateAskDef(retroAskDef(r, 9)); err != nil {
		return RetroRecord{}, fmt.Errorf("retro: its ask: %w", err)
	}
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.All(retrosKey), broker.All(retroRejectedKey))
		if err != nil {
			return err
		}
		filed, list := got.Found[0], got.Found[1]
		_, moved := list.Fields[retroRejectedMoved]
		for i, row := range r.Rows {
			_, no := list.Fields[rejectedHashField(row.File, row.Lesson)]
			if !no && !moved { // the legacy fields, until master's move
				_, no = filed.Fields[rejectedField(row.File, row.Lesson)]
			}
			if no {
				return fmt.Errorf("retro: row %d repeats a rejected proposal (agentbus retro rejected --file %s)", i+1, row.File)
			}
		}
		if _, there := filed.Fields[r.Task]; there {
			return fmt.Errorf("retro: %s has a retro filed already (agentbus retro show %s)", r.Task, r.Task)
		}
		if cap > 0 && retrosSince(filed.Fields, dayStart) >= cap {
			return fmt.Errorf("retro: the project's retro.max_per_day (%d) is reached today: close it with agentbus retro none %s \"capped: <its signals>\"", cap, r.Task)
		}
		r.State, r.AskID, r.Outcomes, r.Apply, r.PR, r.CreatedAt = RetroQueued, "", nil, "", 0, got.Time.UnixMilli()
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		// The rejected list is master's alone: an agent may only read it (ACL answer a).
		_, err = b.k.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.Unchanged(retrosKey, filed.Rev), broker.Unchanged(retroRejectedKey, list.Rev).Reading()},
			Writes: []broker.Write{broker.Put(retrosKey, broker.T(r.Task), broker.T(string(raw)))}})
		return err
	})
	if err != nil {
		return RetroRecord{}, err
	}
	if _, err := b.openRetroAsk(ctx, r.Task); err != nil {
		return RetroRecord{}, fmt.Errorf("retro: %s filed queued, but its ask: %w", r.Task, err)
	}
	return b.Retro(ctx, r.Task)
}

// retrosSince counts the records in filed, {p}:retros as read, made at start or
// later. It goes by their time alone: one that a later build writes, and this one
// cannot read, counts too.
func retrosSince(filed map[string]string, start int64) (n int) {
	for f, v := range filed {
		var r map[string]any
		if strings.HasPrefix(f, legacyRejected) || json.Unmarshal([]byte(v), &r) != nil {
			continue
		}
		// A number, or a string that is one.
		if at, err := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(r["created_at"])), 64); err == nil && at >= float64(start) {
			n++
		}
	}
	return n
}

// Retro reads task's retro.
func (b *Bus) Retro(ctx context.Context, task string) (RetroRecord, error) {
	if !ValidName(task) {
		return RetroRecord{}, fmt.Errorf("retro: invalid task %q", task)
	}
	got, err := b.k.Get(ctx, broker.Fields(retrosKey, task))
	if err != nil {
		return RetroRecord{}, err
	}
	return retroOf(got.Found[0].Fields, task)
}

// retroOf is task's record in filed, {p}:retros as read.
func retroOf(filed map[string]string, task string) (r RetroRecord, err error) {
	raw, ok := filed[task]
	if !ok {
		return r, fmt.Errorf("retro: %s has no retro filed", task)
	}
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return RetroRecord{}, fmt.Errorf("retro: %s: %w", task, err)
	}
	return r, nil
}

// changeRetro applies f to task's record, and with it what f adds to the
// change, if nobody changed the record in between; it reads again otherwise. f
// also gets the rejected list, as it was at the same instant.
func (b *Bus) changeRetro(ctx context.Context, task string, f func(r *RetroRecord, rejected map[string]string, c *broker.Change) error) error {
	if !ValidName(task) {
		return fmt.Errorf("retro: invalid task %q", task)
	}
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Fields(retrosKey, task), broker.All(retroRejectedKey))
		if err != nil {
			return err
		}
		filed := got.Found[0].Fields
		rec, err := retroOf(filed, task)
		if err != nil {
			return err
		}
		c := broker.Change{Guards: []broker.Guard{broker.FieldIs(retrosKey, task, filed[task])}}
		if err := f(&rec, got.Found[1].Fields, &c); err != nil {
			return err
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		c.Writes = append(c.Writes, broker.Put(retrosKey, broker.T(task), broker.T(string(raw))))
		_, err = b.k.Apply(ctx, c)
		return err
	})
}

// retroUpdate applies f to task's record.
func (b *Bus) retroUpdate(ctx context.Context, task string, f func(*RetroRecord) error) error {
	return b.changeRetro(ctx, task, func(r *RetroRecord, _ map[string]string, _ *broker.Change) error { return f(r) })
}

// retros reads every record, oldest first.
func (b *Bus) retros(ctx context.Context) ([]RetroRecord, error) {
	filed, err := b.fields(ctx, retrosKey)
	if err != nil {
		return nil, err
	}
	return retrosOf(filed), nil
}

// retrosOf is every record in filed, {p}:retros as read, oldest first.
func retrosOf(filed map[string]string) []RetroRecord {
	var out []RetroRecord
	for f, v := range filed {
		var r RetroRecord
		if strings.HasPrefix(f, legacyRejected) || json.Unmarshal([]byte(v), &r) != nil {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].Task < out[j].Task
	})
	return out
}

// openRetroAsk opens queued task's ask when the retro slot is free (true),
// else leaves it queued (false).
func (b *Bus) openRetroAsk(ctx context.Context, task string) (bool, error) {
	rec, err := b.Retro(ctx, task)
	if err != nil || rec.State != RetroQueued {
		return false, err
	}
	all, err := b.retros(ctx)
	if err != nil {
		return false, err
	}
	waiting := 0
	for _, r := range all {
		if r.State == RetroQueued {
			waiting++
		}
	}
	id, _, err := b.Ask(ctx, retroAskDef(rec, max(1, waiting)), "")
	if err != nil && errors.Is(err, ErrAskRefused) && strings.Contains(err.Error(), askOpenWhy) {
		return false, nil // the slot is taken: it stays queued
	}
	if err != nil {
		return false, err
	}
	err = b.retroUpdate(ctx, task, func(r *RetroRecord) error {
		r.State, r.AskID = RetroOpen, id
		return nil
	})
	return err == nil, err
}

// RetroApproved is the one check of an approval (§5): proposal n of task's
// retro is approved only by a reply entry with typed=yes, ref the retro's
// ask, qid p<n> and said=yes; while the ask's record is kept, its answer to
// p<n> must be the choice yes too. It returns that entry's id, or why not.
// The cmd stream is read, then the archive when one is set
// (SetApprovalArchive): an entry in neither approves nothing.
// Under the enforced broker ACL the yes must also be proven
// (retro-peer-approval §6.4): busmon's proof key for that question, the
// person who answered and the row's text as it stands now
// (retroYesProven). With the ACL off it is today's check alone (the
// person's Q1); a probe that cannot tell approves nothing.
func (b *Bus) RetroApproved(ctx context.Context, task string, n int) (string, error) {
	rec, err := b.Retro(ctx, task)
	if err != nil {
		return "", err
	}
	if n < 1 || n > len(rec.Rows) {
		return "", fmt.Errorf("retro: %s has no proposal %d", task, n)
	}
	if rec.AskID == "" {
		return "", fmt.Errorf("retro: %s was not asked yet (queued)", task)
	}
	id, err := b.TypedApproval(ctx, rec.AskID, "p"+strconv.Itoa(n), "yes") // onboarding §8.4
	if err != nil {
		return "", fmt.Errorf("retro: %s #%d: %w", task, n, err)
	}
	switch err := b.MergeACLEnforced(ctx); {
	case errors.Is(err, ErrMergeACLOff):
		return id, nil // nothing is proven with the ACL off: today's check (Q1)
	case err != nil:
		return "", fmt.Errorf("retro: %s #%d: cannot tell whether the broker ACL is on, so the yes is not proven: %w", task, n, err)
	}
	if err := b.retroYesProven(ctx, rec, n); err != nil {
		return "", fmt.Errorf("retro: %s #%d: %w", task, n, err)
	}
	return id, nil
}

// typedReply is the person's typed reply to question qid of ask askID: the
// reply entry with typed=yes, that ref and that qid (the last one), from
// the cmd stream and the archive.
func (b *Bus) typedReply(ctx context.Context, askID, qid string) (Event, bool, error) {
	evs, err := b.Thread(ctx, askID)
	if err != nil {
		return Event{}, false, err
	}
	var notReady error
	if b.approvalArchive != nil {
		old, err := b.approvalArchive(ctx, askID)
		if errors.Is(err, ErrArchiveNotReady) {
			notReady = err
		} else if err != nil {
			return Event{}, false, fmt.Errorf("%w: %v", ErrApprovalArchive, err)
		}
		evs = append(old, evs...) // archived ones are older; a copy in both is the same entry
	}
	var found Event
	ok := false
	for _, e := range evs {
		if e.Type == CmdReply && e.Ref == askID && e.QID == qid && e.Actionable() { // status-summary §4.3: an intent never approves
			found, ok = e, true
		}
	}
	if !ok && notReady != nil {
		return Event{}, false, fmt.Errorf("%w: %w", ErrApprovalArchive, notReady)
	}
	return found, ok, nil
}

// yesWord finds the word yes in an answer ("1 — yes, apply it").
var yesWord = regexp.MustCompile(`(^|[^\p{L}\p{N}])yes($|[^\p{L}\p{N}])`)

// RetroOutcomes are each proposal's outcome (§6): accepted only when
// RetroApproved passes; unverified for a yes it cannot prove (never
// rejected); later for a later; to confirm for an answer that says yes in
// more words; rejected for any other answer; unanswered
// for none, or a question withdrawn. A failed read is an error; with an
// archive not ready yet, a row whose reply is not in the stream is one too,
// unless the ask's record says it has no answer.
func (b *Bus) RetroOutcomes(ctx context.Context, task string) ([]RetroOutcome, error) {
	rec, err := b.Retro(ctx, task)
	if err != nil {
		return nil, err
	}
	var out []RetroOutcome
	for _, row := range rec.Rows {
		o := RetroOutcome{N: row.N, Outcome: OutcomeUnanswered}
		if id, err := b.RetroApproved(ctx, task, row.N); err == nil {
			o.Outcome, o.Entry = OutcomeAccepted, id
			if q, ok := retroQuestionNow(rec, row.N); ok {
				o.Digest = RetroQuestionDigest(q)
			}
			out = append(out, o)
			continue
		} // a failed archive read fails retroReply below too: an error, never an outcome
		if rec.AskID == "" {
			out = append(out, o)
			continue
		}
		qid := "p" + strconv.Itoa(row.N)
		e, typed, err := b.typedReply(ctx, rec.AskID, qid)
		missed := err // the reply may be in an archive not ready yet
		if err != nil && !errors.Is(err, ErrArchiveNotReady) {
			return nil, err
		}
		value, answered := "", false
		asks, err := b.askOf(ctx, rec.AskID, qid)
		if err != nil {
			return nil, err
		}
		if a, kept, err := asks.answer(rec.AskID, qid); kept {
			value, answered = a.Value(), !a.Withdrawn
		} else if err == nil && typed { // the ask's record is gone: the reply entry is the record
			value, answered = e.Said, true
		}
		if missed != nil { // only the ask's own record settles it, saying there is no answer
			if _, kept := asks[rec.AskID]; answered || !kept {
				return nil, fmt.Errorf("retro: %s #%d: %w", task, row.N, missed)
			}
		}
		if answered {
			switch v := strings.ToLower(strings.TrimSpace(value)); v {
			case "later":
				o.Outcome = OutcomeLater
			case "yes": // a yes not proven: never a rejection
				o.Outcome = OutcomeUnverified
			default:
				if yesWord.MatchString(v) { // a yes with words: the person's, never a no
					o.Outcome = OutcomeToConfirm
					break
				}
				o.Outcome = OutcomeRejected
			}
			if typed {
				o.Entry = e.ID
			}
		}
		out = append(out, o)
	}
	return out, nil
}

// RetroRoute is master's act once task's ask has closed (§6): answered, or
// withdrawn. It records the outcomes and the rejected proposals, sends
// retro-apply-<task> to docs whatever the answers, and opens the next
// queued retro's ask. It returns that retro's task ("" for none).
func (b *Bus) RetroRoute(ctx context.Context, task string) (string, error) {
	rec, err := b.Retro(ctx, task)
	if err != nil {
		return "", err
	}
	if rec.State != RetroOpen || rec.AskID == "" {
		return "", fmt.Errorf("retro: %s is %s: only an asked retro is routed", task, rec.State)
	}
	asks, err := b.askOf(ctx, rec.AskID, "")
	if err != nil {
		return "", err
	}
	if asks[rec.AskID+"|s"] == "open" {
		return "", fmt.Errorf("retro: %s's ask %s is still open: wait for the answers, or agentbus retro withdraw %s", task, rec.AskID, task)
	}
	outs, err := b.RetroOutcomes(ctx, task)
	if err != nil {
		return "", err
	}
	if err := b.moveRejected(ctx); err != nil && !errors.Is(err, broker.ErrDenied) {
		return "", err
	}
	var list, legacy []broker.Write
	for _, o := range outs {
		if o.Outcome == OutcomeRejected {
			row, from := rec.Rows[o.N-1], broker.T(task+"#"+strconv.Itoa(o.N))
			list = append(list, broker.Put(retroRejectedKey, broker.T(rejectedHashField(row.File, row.Lesson)), from))
			legacy = append(legacy, broker.Put(retrosKey, broker.T(rejectedField(row.File, row.Lesson)), from))
		}
	}
	if len(list) > 0 {
		_, err := b.k.Apply(ctx, broker.Change{Writes: list})
		if errors.Is(err, broker.ErrDenied) { // an older users.acl: the legacy fields, read and moved later
			_, err = b.k.Apply(ctx, broker.Change{Writes: legacy})
		}
		if err != nil {
			return "", err
		}
	}
	apply := RetroApplyName(task)
	body := fmt.Sprintf("Apply the retro of %s: read it with agentbus retro show %s and apply only its accepted rows, one commit each "+
		"on retro/%s from origin/dev (trailers Retro: %s #<n> and Approved-By: <entry id>), with its record "+
		"docs/memory/retros/<date>-%s.md written from retro show; deliver it, then agentbus retro close %s --pr <n>.",
		task, task, task, task, task, task)
	if _, err := b.requestBy(ctx, apply, SystemSender, RetroDocs, "", body, 0, false, "", false); err != nil {
		return "", fmt.Errorf("retro: sending %s to %s: %w", apply, RetroDocs, err)
	}
	if err := b.retroUpdate(ctx, task, func(r *RetroRecord) error {
		r.State, r.Outcomes, r.Apply = RetroRouted, outs, apply
		return nil
	}); err != nil {
		return "", err
	}
	all, err := b.retros(ctx)
	if err != nil {
		return "", err
	}
	for _, r := range all {
		if r.State != RetroQueued {
			continue
		}
		opened, err := b.openRetroAsk(ctx, r.Task)
		if err != nil || !opened {
			return "", err
		}
		return r.Task, nil
	}
	return "", nil
}

// RetroUnreject clears row n's rejection of a routed or closed retro,
// recorded by the parser that read a yes with words as a no (master's act):
// refused unless the person's answer reads to confirm now and the row is
// recorded rejected with the rejected list naming it; the field removed and
// the row's outcome set to confirm in one fenced write.
func (b *Bus) RetroUnreject(ctx context.Context, task string, n int) error {
	err := b.moveRejected(ctx)
	if err == nil {
		err = b.unreject(ctx, task, n)
	}
	if errors.Is(err, broker.ErrDenied) {
		return fmt.Errorf("retro unreject: the broker refused the rejected list (%w); master's alone, or %s", err, errOlderACL)
	}
	return err
}

func (b *Bus) unreject(ctx context.Context, task string, n int) error {
	return b.changeRetro(ctx, task, func(rec *RetroRecord, rejected map[string]string, c *broker.Change) error {
		if rec.State != RetroRouted && rec.State != RetroClosed {
			return fmt.Errorf("retro: %s is %s: only a routed or closed retro has rejections", task, rec.State)
		}
		if n < 1 || n > len(rec.Rows) || n > len(rec.Outcomes) {
			return fmt.Errorf("retro: %s has no row %d", task, n)
		}
		if rec.Outcomes[n-1].Outcome != OutcomeRejected {
			return fmt.Errorf("retro: %s #%d is %s, not recorded rejected", task, n, rec.Outcomes[n-1].Outcome)
		}
		now, err := b.RetroOutcomes(ctx, task)
		if err != nil {
			return err
		}
		if now[n-1].Outcome != OutcomeToConfirm {
			return fmt.Errorf("retro: %s #%d: the person's answer reads %s now: it rejects it, or it is not a yes with words", task, n, now[n-1].Outcome)
		}
		rec.Outcomes[n-1].Outcome = OutcomeToConfirm
		field, from := rejectedHashField(rec.Rows[n-1].File, rec.Rows[n-1].Lesson), task+"#"+strconv.Itoa(n)
		v, listed := rejected[field]
		if !listed {
			v = "no row"
		}
		if v != from {
			return fmt.Errorf("retro: %s #%d: the rejected list names %s for this lesson, not this row: left as is", task, n, v)
		}
		c.Guards = append(c.Guards, broker.FieldIs(retroRejectedKey, field, from))
		c.Writes = append(c.Writes, broker.Remove(retroRejectedKey, field))
		return nil
	})
}

// RetroWithdraw closes task's open retro ask (master's act, §6): its
// unanswered questions stay unanswered; route follows.
func (b *Bus) RetroWithdraw(ctx context.Context, task string) error {
	rec, err := b.Retro(ctx, task)
	if err != nil {
		return err
	}
	if rec.State != RetroOpen || rec.AskID == "" {
		return fmt.Errorf("retro: %s is %s: no open ask to withdraw", task, rec.State)
	}
	return b.Withdraw(ctx, RetroSender, rec.AskID)
}

// RetroClose records docs' delivery of a routed retro (retro close --pr).
func (b *Bus) RetroClose(ctx context.Context, task string, pr int) error {
	if pr <= 0 {
		return fmt.Errorf("retro: --pr takes the pull request's number")
	}
	return b.retroUpdate(ctx, task, func(r *RetroRecord) error {
		if r.State != RetroRouted {
			return fmt.Errorf("retro: %s is %s: only a routed retro is closed", task, r.State)
		}
		r.State, r.PR = RetroClosed, pr
		return nil
	})
}

// RejectedRow is a rejected proposal (§6): its file, normalised lesson,
// and the retro and row it came from.
type RejectedRow struct {
	File, Lesson, From string
}

// RetroRejected lists the rejected proposals on file ("" for all), sorted.
// The list is the master-only key, with any rej| field an earlier release
// left in {p}:retros that master's acts have not moved yet.
func (b *Bus) RetroRejected(ctx context.Context, file string) ([]RejectedRow, error) {
	got, err := b.records(ctx, []broker.Read{broker.All(retroRejectedKey), broker.All(retrosKey)})
	if err != nil {
		return nil, err
	}
	list := got.Found[0].Fields
	if _, moved := list[retroRejectedMoved]; !moved { // the legacy fields, until master's move
		for f, v := range got.Found[1].Fields {
			if rest, ok := strings.CutPrefix(f, legacyRejected); ok {
				if _, kept := list[rest]; !kept {
					list[rest] = v
				}
			}
		}
	}
	var out []RejectedRow
	for rest, v := range list {
		i := strings.Index(rest, "|") // a file holds no | (ValidateRetro)
		if i < 0 {
			continue
		}
		r := RejectedRow{File: rest[:i], Lesson: rest[i+1:], From: v}
		if file == "" || r.File == file {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Lesson < out[j].Lesson
	})
	return out, nil
}

// EntryExists says whether id is an entry of a stream a retro cites as
// evidence (§4): the cmd, report, notify and status streams, the events
// stream, or the verdict ledger. The history archive is the caller's.
func (b *Bus) EntryExists(ctx context.Context, id string) (bool, error) {
	if !streamIDPattern.MatchString(id) {
		return false, nil
	}
	var reads []broker.Read
	for _, k := range []broker.Key{eventsKey, "verdicts", cmdKey, "report", "notify", "status"} {
		reads = append(reads, broker.Entries(k, id))
	}
	got, err := b.records(ctx, reads)
	return slices.ContainsFunc(got.Found, func(f broker.Found) bool { return len(f.Entries) > 0 }), err
}
