package bus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
)

// PlanDraftKey holds the one draft plan awaiting the person's yes
// (onboarding §8.1, spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md). The
// architect writes it, so it is not master's only: the key decides
// nothing, TypedApproval does (§8.4).
func PlanDraftKey(project string) string { return project + ":plan:draft" }

const (
	planDraftKey broker.Key = "plan:draft"
	asksKey      broker.Key = "asks"
)

// PlanDraft is {p}:plan:draft: the file and the build sheet at a commit,
// what it replaces and stops (the qid's inputs), the adoption question and
// its ask, the recorder, and the Redis TIME of the write. File and Build
// are opaque bytes, as PlanRecord.File. BuildPath is where the build sheet
// was read (plan draft's --build), so plan load rereads the same file.
type PlanDraft struct {
	Plan      string `json:"plan"`
	Path      string `json:"path"`
	Commit    string `json:"commit"`
	Blob      string `json:"blob"` // git rev-parse <commit>:<path>: plan load re-reads it (plan-lifecycle §A4)
	File      string `json:"file"`
	Build     string `json:"build"`
	BuildPath string `json:"build_path"`
	Replaces  string `json:"replaces"` // the active plan's <path>@<commit> at drafting, "" none
	Stops     string `json:"stops"`    // the in-hand tasks the draft drops, sorted, comma-joined
	QID       string `json:"qid"`
	Ask       string `json:"ask"`
	By        string `json:"by"`
	At        int64  `json:"at"`

	raw string // the record as read, for a compare-and-set
}

// StopIDs are the record's stops as a list.
func (d PlanDraft) StopIDs() []string {
	if d.Stops == "" {
		return nil
	}
	return strings.Split(d.Stops, ",")
}

// PlanDraftQID is a draft's question id (§8.1 step 4): "plan-" and 16 hex
// digits of SHA-256(path, plan, build sheet, replaces, the stopped ids
// sorted and comma-joined), NUL between each. The person's yes binds them
// all.
func PlanDraftQID(path string, file, build []byte, replaces string, stops []string) string {
	h := sha256.New()
	for i, part := range [][]byte{[]byte(path), file, build, []byte(replaces), []byte(joinSorted(stops))} {
		if i > 0 {
			h.Write([]byte{0})
		}
		h.Write(part)
	}
	return "plan-" + hex.EncodeToString(h.Sum(nil))[:16]
}

func joinSorted(ids []string) string {
	s := append([]string(nil), ids...)
	sort.Strings(s)
	return strings.Join(s, ",")
}

// PlanDrafters may record a draft and ask its adoption (onboarding §8.1):
// never another agent, never the person, who approves drafts and so never
// asks. The record is writable by any agent, so the approval checks its
// recorder against this set too.
var PlanDrafters = map[string]bool{"master": true, "architect": true}

// The draft's errors.
var (
	// ErrDraftChanged: the record is not the one read (a concurrent draft,
	// a re-draft or a drop since).
	ErrDraftChanged = errors.New("the draft changed after the approval check: load again")
	// ErrNoDraft: no draft is recorded.
	ErrNoDraft = errors.New("no draft plan is recorded")
	// ErrDraftRecorded: a plain load while a draft is recorded.
	ErrDraftRecorded = errors.New("a draft plan is recorded: plan load loads only the approved draft (plan draft show)")
	// ErrActiveChanged: the active plan is not the one the draft replaces.
	ErrActiveChanged = errors.New("the active plan changed since the draft: the architect re-drafts")
	// ErrNotApproved: the person's yes does not hold as the plan is loaded.
	ErrNotApproved = errors.New("the person's yes to the draft no longer holds")
	// ErrInputChanged: an input derive read for a dropped task changed
	// between part 1 and the load (§8.5); part 1, run again, derives anew.
	ErrInputChanged = errors.New("a dropped task's state changed while loading: run plan load again")
)

// PlanDraft reads the draft; ok is false when none is recorded.
func (b *Bus) PlanDraft(ctx context.Context) (PlanDraft, bool, error) {
	got, err := b.k.Get(ctx, broker.Value(planDraftKey))
	if err != nil {
		return PlanDraft{}, false, err
	}
	return draftOf(got.Found[0])
}

// draftOf is the draft as stored; ok is false when there is none.
func draftOf(stored broker.Found) (d PlanDraft, ok bool, err error) {
	if !stored.Exists {
		return PlanDraft{}, false, nil
	}
	if err := json.Unmarshal([]byte(stored.Value), &d); err != nil {
		return PlanDraft{}, false, fmt.Errorf("plan draft record: %w", err)
	}
	d.raw = stored.Value
	return d, true, nil
}

// SetPlanDraft records d over prev, the record its caller read (the zero
// PlanDraft: none). Any other record refuses with ErrDraftChanged (§8.1
// step 7).
func (b *Bus) SetPlanDraft(ctx context.Context, d, prev PlanDraft) error {
	o, err := stamped(d)
	if err != nil {
		return err
	}
	return b.replaceDraft(ctx, prev, broker.Set(planDraftKey, o.JSON(), 0))
}

// DropPlanDraft deletes prev, the record its caller read; another refuses
// with ErrDraftChanged.
func (b *Bus) DropPlanDraft(ctx context.Context, prev PlanDraft) error {
	if prev.raw == "" {
		return ErrNoDraft
	}
	return b.replaceDraft(ctx, prev, broker.Drop(planDraftKey))
}

// replaceDraft does w while the draft is prev, as it was read.
func (b *Bus) replaceDraft(ctx context.Context, prev PlanDraft, w broker.Write) error {
	_, err := b.k.Apply(ctx, broker.Change{
		Guards: []broker.Guard{broker.ValueWas(planDraftKey, broker.Found{Exists: prev.raw != "", Value: prev.raw})},
		Writes: []broker.Write{w},
	})
	if failed(err, 0) {
		return ErrDraftChanged
	}
	return err
}

// PlanDraftApproved is §8.4's adoption check on the recorded draft: its
// qid recomputed from the bytes it stores is its qid, its ask is the
// adoption ask (adoptionAsk), and TypedApproval passes for its ask, qid and
// "yes". want is the adoption question its inputs give (plan draft builds
// it). It returns the approving entry.
func (b *Bus) PlanDraftApproved(ctx context.Context, d PlanDraft, want AskQuestion) (string, error) {
	if q := PlanDraftQID(d.Path, []byte(d.File), []byte(d.Build), d.Replaces, d.StopIDs()); q != d.QID {
		return "", fmt.Errorf("the draft's record does not hash to its qid (%s ≠ %s)", q, d.QID)
	}
	if err := b.adoptionAsk(ctx, d, want); err != nil {
		return "", err
	}
	return b.TypedApproval(ctx, d.Ask, d.QID, "yes")
}

// adoptionAsk: the record's recorder is a drafter, and its ask is kept,
// asked by that recorder, and holds want under the draft's qid (header,
// text and labels, SameQuestion). A yes to the qid in any other ask, or to
// another wording, adopts nothing (reviewer-codex on b1): the record is
// writable by any agent, the ask's author and wording are not.
func (b *Bus) adoptionAsk(ctx context.Context, d PlanDraft, want AskQuestion) error {
	if !PlanDrafters[d.By] {
		return fmt.Errorf("the draft was recorded by %q, who may not draft", d.By)
	}
	def, err := b.askDef(ctx, d.Ask)
	if errors.Is(err, ErrAskRefused) {
		return fmt.Errorf("the adoption ask %s is no longer kept: the draft must be asked again (plan draft)", d.Ask)
	}
	if err != nil {
		return err
	}
	return d.askedIn(def, want)
}

// askedIn is nil when def, d's ask, is its recorder's and holds want under d's
// qid; of two questions with that id, the last is the one that counts.
func (d PlanDraft) askedIn(def AskDef, want AskQuestion) error {
	if def.From != d.By {
		return fmt.Errorf("ask %s is %s's, not the draft's recorder %s", d.Ask, def.From, d.By)
	}
	asked := false
	for _, q := range def.Questions {
		if q.ID == d.QID {
			asked = want.ID == d.QID && SameQuestion(q, want)
		}
	}
	if !asked {
		return fmt.Errorf("ask %s does not hold the adoption question of this draft (%s)", d.Ask, d.QID)
	}
	return nil
}

// afterDraftCheck runs between LoadPlanDraft's two parts (a test's race).
var afterDraftCheck func()

// LoadPlanDraft loads the recorded draft (§8.5): file and build are the
// bytes read from Git at commit, want the adoption question they give for
// a qid, inputs the raw values derive read for the tasks the draft drops
// while not in hand (ReadDraftInputs, read before the caller derived).
// Part 1, here, recomputes the qid from them, the active plan and the
// record's stops, and checks the person's yes (TypedApproval, with the
// archive when one is set). Part 2, runPlanLoadDraft, re-checks what the
// broker holds, inputs included, and only then sets the plan, keeping the
// facts of tasks still in it and deleting the ignore set and the draft. It
// returns the approving entry, kept as PlanRecord.Approved.
func (b *Bus) LoadPlanDraft(ctx context.Context, path, commit string, file, build []byte, tasks []string, want func(qid string) AskQuestion, inputs []DraftInput) (string, error) {
	d, ok, err := b.PlanDraft(ctx)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNoDraft
	}
	replaces := ""
	if rec, ok, err := b.Plan(ctx); err != nil {
		return "", err
	} else if ok {
		replaces = rec.Path + "@" + rec.Commit
	}
	if q := PlanDraftQID(path, file, build, replaces, d.StopIDs()); q != d.QID {
		return "", fmt.Errorf("this file is not the draft the person approved (qid %s ≠ %s)", q, d.QID)
	}
	q := want(d.QID)
	if err := b.adoptionAsk(ctx, d, q); err != nil {
		return "", fmt.Errorf("a draft awaits the person's yes: %w", err)
	}
	entry, err := b.TypedApproval(ctx, d.Ask, d.QID, "yes")
	if err != nil {
		return "", fmt.Errorf("a draft awaits the person's yes: %w", err)
	}
	if afterDraftCheck != nil {
		afterDraftCheck()
	}
	return entry, b.runPlanLoadDraft(ctx, draftLoadArgs{qid: d.QID, ask: d.Ask, path: path, commit: commit,
		file: string(file), build: string(build), entry: entry, tasks: tasks, question: q, inputs: inputs})
}

type draftLoadArgs struct {
	qid, ask, path, commit, file, build, entry string
	tasks                                      []string
	question                                   AskQuestion  // the adoption question, as adoptionAsk checks it
	inputs                                     []DraftInput // as read in part 1
}

// runPlanLoadDraft re-reads all the approval rests on, and loads the draft while
// it is as read: the draft itself, the plan it replaces, its ask, kept, asked by
// its recorder, a drafter, and holding that question (adoptionAsk, again), the
// person's yes to it, and every input.
func (b *Bus) runPlanLoadDraft(ctx context.Context, a draftLoadArgs) error {
	inputs, err := b.draftReads(a.inputs)
	if err != nil {
		return err
	}
	answer := a.ask + "|a|" + a.qid
	reads := append([]broker.Read{broker.Value(planDraftKey), broker.Value(planKey), broker.All(planFactsKey),
		broker.Fields(asksKey, a.ask, answer), broker.Entries(cmdKey, a.entry)}, inputs...)
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, reads...)
		if err != nil {
			return err
		}
		draft, plan, facts, asks, reply := got.Found[0], got.Found[1], got.Found[2], got.Found[3], got.Found[4]
		d, ok, err := draftOf(draft)
		if err != nil {
			return err
		}
		if !ok || d.QID != a.qid || d.Ask != a.ask || d.Path != a.path || d.File != a.file || d.Build != a.build {
			return ErrDraftChanged
		}
		active, ok, err := planOf(plan)
		if err != nil {
			return err
		}
		if replaces := active.Path + "@" + active.Commit; ok && replaces != d.Replaces || !ok && d.Replaces != "" {
			return ErrActiveChanged
		}
		if !d.approved(asks.Fields[a.ask], asks.Fields[answer], reply.Entries[a.entry].Fields, a.question) {
			return ErrNotApproved
		}
		c, err := planLoaded(PlanRecord{Path: a.path, Commit: a.commit, Tasks: a.tasks, File: a.file, Approved: a.entry}, facts)
		if err != nil {
			return err
		}
		for i, x := range a.inputs {
			found := got.Found[len(got.Found)-len(a.inputs)+i]
			if x.as(found) != x {
				return ErrInputChanged
			}
			c.Guards = append(c.Guards, x.still(b.project, found).Reading())
		}
		// The reply needs no guard: an entry never changes, and one the journal no
		// longer holds is no refusal (TypedApproval found it in the archive).
		c.Guards = append([]broker.Guard{broker.ValueWas(planDraftKey, draft), broker.ValueWas(planKey, plan),
			broker.FieldWas(asksKey, a.ask, asks.Fields), broker.FieldWas(asksKey, answer, asks.Fields)}, c.Guards...)
		c.Writes = append(c.Writes, broker.Drop(planDraftKey))
		_, err = b.k.Apply(ctx, c)
		return err
	})
}

// approved is whether the person's yes to d holds: ask and answer are as the asks
// hold them, "" for none, and reply the entry of the yes, nil when the journal no
// longer has it.
func (d PlanDraft) approved(ask, answer string, reply map[string]string, want AskQuestion) bool {
	var def AskDef
	var a AskAnswer
	if !PlanDrafters[d.By] || json.Unmarshal([]byte(ask), &def) != nil || d.askedIn(def, want) != nil ||
		json.Unmarshal([]byte(answer), &a) != nil || a.Choice != "yes" || a.Withdrawn || a.By == d.By {
		return false
	}
	return reply == nil || reply["type"] == CmdReply && reply["ref"] == d.Ask && reply["qid"] == d.QID && reply["typed"] == "yes" && reply["said"] == "yes"
}
