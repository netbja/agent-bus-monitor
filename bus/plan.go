package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/config"
)

// PlanKey holds the active plan (v0.22, spec
// docs/superpowers/specs/2026-10-22-plan-view-design.md): the parsed file,
// its path and commit, and the Redis TIME of the load. PlanFactsKey holds
// what master recorded per task (PR, done, note). Neither is in
// projectKinds: a plan alone never makes a project appear in --list.
func PlanKey(project string) string      { return project + ":plan" }
func PlanFactsKey(project string) string { return project + ":plan:facts" }

// PlanIgnoreKey is the set of PRs master said belong to no task of the
// loaded plan (plan-drift: notes, a release, a hotfix); a new load or a
// clear drops it with the plan.
func PlanIgnoreKey(project string) string { return project + ":plan:ignore" }

const (
	planKey       broker.Key = "plan"
	planFactsKey  broker.Key = "plan:facts"
	planIgnoreKey broker.Key = "plan:ignore"
)

// PlanRecord is {p}:plan.
type PlanRecord struct {
	Path     string   `json:"path"`
	Commit   string   `json:"commit"`
	LoadedAt int64    `json:"loaded_at"` // Unix ms, Redis TIME
	Tasks    []string `json:"tasks"`     // the task ids
	File     string   `json:"file"`      // the file's bytes, opaque
	// Approved is the reply entry of the person's yes when the plan was loaded
	// as an approved draft (onboarding §8.5); absent on a plain load.
	Approved string `json:"approved,omitempty"`
}

// PlanFact is what master recorded about one task. Times are Unix ms from
// Redis TIME; At is the newest of them.
type PlanFact struct {
	PR     int    `json:"pr,omitempty"`
	Ref    string `json:"ref,omitempty"` // <branch>@<sha>: a delivery with no PR (forge-delivery's link and local modes)
	Linked int64  `json:"linked,omitempty"`
	Done   int64  `json:"done,omitempty"`
	Note   string `json:"note,omitempty"`
	At     int64  `json:"at,omitempty"`
	// Priority (views-redesign §4, step 4b): the person's "high", "normal" or
	// "low", over the plan file's; absent = the file's. It is no progress, so At
	// keeps its time.
	Priority string `json:"priority,omitempty"`
	// Attached (plan-lifecycle §A1 rule 2): the requests and PRs tied to the
	// task by hand (plan attach), in the order attached.
	Attached   []PlanAttachment `json:"attached,omitempty"`
	PriorityBy string           `json:"priority_by,omitempty"`
	PriorityAt int64            `json:"priority_at,omitempty"` // Redis TIME, Unix ms
	// Head is the merged head plan done recorded for a task with a check
	// (onboarding §9.3); its done counts only at the head its approving
	// verdict checked (§9.2). Absent on every other done.
	Head string `json:"head,omitempty"`
	// Approved and ApprovedQID: a person's task with a check (onboarding
	// §9.4), the reply entry of their typed passes and the question id it
	// answered; plan done writes them, derive reads them.
	Approved    string `json:"approved,omitempty"`
	ApprovedQID string `json:"approved_qid,omitempty"`
}

// PlanAttachment is one item tied to a task by plan attach: req:<task> (a
// board entry) or pr:<n>, and when (Redis TIME, Unix ms).
type PlanAttachment struct {
	Item   string `json:"item"`
	At     int64  `json:"at"`
	By     string `json:"by,omitempty"`     // who attached it (plan-lifecycle §A3)
	Person bool   `json:"person,omitempty"` // the person did: master never undoes it
}

// PlanNoteMax bounds a task's note (one line).
const PlanNoteMax = 200

// ErrNoProject: the broker holds no key of this project, so a plan would
// create one nobody lists (most likely a mistyped project).
var ErrNoProject = errors.New("no such project on this broker")

// LoadPlan replaces the active plan. Facts of tasks still in the plan are
// kept, the others dropped, in the same change. A recorded draft refuses: it
// loads only through LoadPlanDraft (onboarding §8.5).
func (b *Bus) LoadPlan(ctx context.Context, path, commit string, file []byte, tasks []string) error {
	known, err := b.hasProjectKind(ctx)
	if err != nil {
		return err
	}
	if !known {
		return fmt.Errorf("%w: %s", ErrNoProject, b.project)
	}
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.All(planFactsKey))
		if err != nil {
			return err
		}
		c, err := planLoaded(PlanRecord{Path: path, Commit: commit, Tasks: tasks, File: string(file)}, got.Found[0])
		if err != nil {
			return err
		}
		c.Guards = append([]broker.Guard{broker.Absent(planDraftKey)}, c.Guards...)
		if _, err = b.k.Apply(ctx, c); failed(err, 0) {
			return ErrDraftRecorded
		}
		return err
	})
}

// planLoaded makes rec the plan, loaded now, over the facts as read: those of its
// tasks are kept, the others go. The ignored PRs and the unplanned work were
// judged for the old load: they go too (plan-lifecycle §A3).
func planLoaded(rec PlanRecord, facts broker.Found) (broker.Change, error) {
	o, err := broker.ObjectOf(rec)
	if err != nil {
		return broker.Change{}, err
	}
	o["loaded_at"] = broker.Now()
	writes := []broker.Write{broker.Set(planKey, o.JSON(), 0), broker.Drop(planIgnoreKey), broker.Drop(planUnplannedKey)}
	for id := range facts.Fields {
		if !slices.Contains(rec.Tasks, id) {
			writes = append(writes, broker.Remove(planFactsKey, id))
		}
	}
	return broker.Change{Guards: []broker.Guard{broker.Unchanged(planFactsKey, facts.Rev)}, Writes: writes}, nil
}

// ProjectKnown: the broker holds a key of this project, so it was set up
// (onboarding §4.1 step 2: agentbus init refuses a project it would create).
func (b *Bus) ProjectKnown(ctx context.Context) (bool, error) { return b.hasProjectKind(ctx) }

func (b *Bus) hasProjectKind(ctx context.Context) (bool, error) {
	keys, err := ProjectKeys(ctx, b.r, b.project)
	if err != nil {
		return false, err
	}
	for _, k := range keys {
		if _, ok := projectFromKey(k); ok {
			return true, nil
		}
	}
	return false, nil
}

// Plan reads the active plan; ok is false when none is loaded.
func (b *Bus) Plan(ctx context.Context) (PlanRecord, bool, error) {
	got, err := b.k.Get(ctx, broker.Value(planKey))
	if err != nil {
		return PlanRecord{}, false, err
	}
	return planOf(got.Found[0])
}

// planOf is the plan as stored; ok is false when there is none.
func planOf(stored broker.Found) (rec PlanRecord, ok bool, err error) {
	if !stored.Exists {
		return PlanRecord{}, false, nil
	}
	if err := json.Unmarshal([]byte(stored.Value), &rec); err != nil {
		return PlanRecord{}, false, fmt.Errorf("plan record: %w", err)
	}
	return rec, true, nil
}

// PlanFacts reads every task's recorded facts.
func (b *Bus) PlanFacts(ctx context.Context) (map[string]PlanFact, error) {
	return readRows[PlanFact](ctx, b, planFactsKey)
}

// ClearPlan deletes the plan, its facts and its unplanned work (plan:next,
// the next draft's, stays).
func (b *Bus) ClearPlan(ctx context.Context) error {
	_, err := b.k.Apply(ctx, broker.Change{Writes: []broker.Write{
		broker.Drop(planKey), broker.Drop(planFactsKey), broker.Drop(planIgnoreKey), broker.Drop(planUnplannedKey)}})
	return err
}

// PlanIgnored is the set of ignored PRs.
func (b *Bus) PlanIgnored(ctx context.Context) (map[int]bool, error) {
	got, err := b.k.Get(ctx, broker.Members(planIgnoreKey))
	if err != nil {
		return nil, err
	}
	out := map[int]bool{}
	for v := range got.Found[0].Members {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			out[n] = true
		}
	}
	return out, nil
}

// PlanLink records the PR of a task.
func (b *Bus) PlanLink(ctx context.Context, task string, pr int) error {
	if pr <= 0 {
		return fmt.Errorf("invalid PR number %d", pr)
	}
	return b.planFact(ctx, task, func(f broker.Object) {
		f["pr"], f["linked"] = broker.Int(int64(pr)), broker.Now()
		delete(f, "ref")
	})
}

// PlanLinkRef records a delivered ref of a task, <branch>@<full sha>, for
// a delivery that opened no PR (forge-delivery: link and local modes); it
// replaces a PR link, as a later PR link replaces it.
func (b *Bus) PlanLinkRef(ctx context.Context, task, ref string) error {
	i := strings.LastIndex(ref, "@") // a branch may hold "@": the sha follows the last one
	if i < 0 {
		return fmt.Errorf("a ref is <branch>@<full commit sha>, not %q", ref)
	}
	branch, sha := ref[:i], ref[i+1:]
	if len(branch) > 255 || !config.ValidBranchName(branch) || !ValidHead(sha) {
		return fmt.Errorf("a ref is <branch>@<full commit sha>, not %q", ref)
	}
	return b.planFact(ctx, task, func(f broker.Object) {
		f["ref"], f["linked"] = broker.String(ref), broker.Now()
		delete(f, "pr")
	})
}

// PlanDone records that the person merged the task (or did their step).
func (b *Bus) PlanDone(ctx context.Context, task string) error {
	return b.planFact(ctx, task, doneBy)
}

// PlanDoneAt records the task done at head, the merged head plan done
// checked (onboarding §9.3): done and head in the same change, so a done
// never stands without the head it was checked at.
func (b *Bus) PlanDoneAt(ctx context.Context, task, head string) error {
	if !ValidHead(head) {
		return fmt.Errorf("invalid head %q", head)
	}
	return b.planFact(ctx, task, func(f broker.Object) {
		doneBy(f)
		f["head"] = broker.String(head)
	})
}

// doneBy makes a fact done now, with nothing of what an earlier done rested on.
func doneBy(f broker.Object) {
	f["done"] = broker.Now()
	for _, n := range []string{"head", "approved", "approved_qid"} {
		delete(f, n)
	}
}

// PlanDoneApproved records a person's task with a check done (onboarding
// §9.4): done, the reply entry of their typed passes and the question id it
// answered, in the same change.
func (b *Bus) PlanDoneApproved(ctx context.Context, task, entry, qid string) error {
	if entry == "" || !strings.HasPrefix(qid, "check-") {
		return fmt.Errorf("an approval is a reply entry and a check- question id")
	}
	return b.planFact(ctx, task, func(f broker.Object) {
		doneBy(f)
		f["approved"], f["approved_qid"] = broker.String(entry), broker.String(qid)
	})
}

// validAttachment: req:<a valid name> or pr:<a positive number>.
func validAttachment(item string) bool {
	if k, ok := strings.CutPrefix(item, "req:"); ok {
		return ValidName(k)
	}
	if s, ok := strings.CutPrefix(item, "pr:"); ok {
		n, err := strconv.Atoi(s)
		return err == nil && n > 0 && strconv.Itoa(n) == s
	}
	return false
}

// PlanNote records a one-line note on a task.
func (b *Bus) PlanNote(ctx context.Context, task, note string) error {
	if note == "" || len([]rune(note)) > PlanNoteMax || strings.ContainsAny(note, "\r\n") {
		return fmt.Errorf("a note is one line of 1 to %d characters", PlanNoteMax)
	}
	return b.planFact(ctx, task, func(f broker.Object) { f["note"] = broker.String(note) })
}

// SetPlanPriority sets a plan task's level, as the person by: priority,
// priority_by and priority_at (Redis TIME). normal is stored too, so it wins
// over the plan file's level. The same level as stored writes nothing
// (changed false). The
// task's other facts and their time are kept: a priority is no progress. A
// request sent for the task later starts at this level (RequestBy).
func (b *Bus) SetPlanPriority(ctx context.Context, task, level, by string) (changed bool, err error) {
	if !ValidPriority(level) {
		return false, fmt.Errorf("priority must be high, normal or low")
	}
	if !ValidName(by) {
		return false, fmt.Errorf("invalid person %q", by)
	}
	err = b.changeFact(ctx, task, func(f broker.Object) bool {
		if changed = f.Str("priority") != level; changed {
			f["priority"], f["priority_by"], f["priority_at"] = broker.String(level), broker.String(by), broker.Now()
		}
		return changed
	})
	return changed && err == nil, err
}

// planFact has set change what is recorded about task, its progress now.
func (b *Bus) planFact(ctx context.Context, task string, set func(f broker.Object)) error {
	return b.changeFact(ctx, task, func(f broker.Object) bool {
		set(f)
		f["at"] = broker.Now()
		return true
	})
}

// changeFact has set change what is recorded about task, a task of the loaded
// plan; nothing is written when it answers false.
func (b *Bus) changeFact(ctx context.Context, task string, set func(f broker.Object) bool) error {
	if !ValidName(task) {
		return fmt.Errorf("invalid task %q", task)
	}
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(planKey), broker.Fields(planFactsKey, task))
		if err != nil {
			return err
		}
		plan, ok, err := planOf(got.Found[0])
		switch {
		case err != nil:
			return err
		case !ok:
			return errors.New("no plan is loaded (a draft and the person's yes: agentbus plan draft <path>@<commit>, then plan load)")
		case !slices.Contains(plan.Tasks, task):
			return fmt.Errorf("task %q is not in the loaded plan", task)
		}
		f, err := factOf(got.Found[1], task)
		if err != nil || !set(f) {
			return err
		}
		_, err = b.k.Apply(ctx, broker.Change{
			Guards: []broker.Guard{broker.ValueWas(planKey, got.Found[0]), broker.FieldWas(planFactsKey, task, got.Found[1].Fields)},
			Writes: []broker.Write{broker.Put(planFactsKey, broker.T(task), f.JSON())},
		})
		return err
	})
}

// factOf is what is recorded about task, every member of it, as read in facts.
func factOf(facts broker.Found, task string) (broker.Object, error) {
	raw, ok := facts.Fields[task]
	if !ok {
		return broker.Object{}, nil
	}
	f, err := broker.ParseObject(raw)
	if err != nil {
		return nil, fmt.Errorf("the facts of task %q: %w", task, err)
	}
	return f, nil
}
