package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The next plan at a release (plan-lifecycle §A4, step 3b).

// maxDirections is how many of NEXT-DIRECTIONS.md's first items the
// skeleton takes: the nearest version's, never the whole file.
const maxDirections = 5

// planNextDraft writes the next plan's skeleton to path (relative to the
// repository): the active plan's tasks not done, the plan:next items and
// NEXT-DIRECTIONS.md's first items. It is the drafter's to finish, commit
// and plan draft --from. It never writes over a file; with no plan loaded,
// or a read it cannot make, it writes nothing.
func planNextDraft(ctx context.Context, b *bus.Bus, repo, caller, path string, out io.Writer) error {
	if !bus.PlanDrafters[caller] {
		return errors.New("the next plan's drafts are master's or the architect's")
	}
	a, active, err := plan.Load(ctx, b)
	if err != nil {
		return err
	}
	if !active {
		return errors.New("no plan is loaded: nothing to carry (write the plan, then plan draft --from it)")
	}
	in, errs := plan.Read(ctx, b, a.File) // a failed read leaves its rows Unknown: NextDraft refuses them
	next, err := b.PlanNext(ctx)
	if err != nil {
		return fmt.Errorf("plan:next: %w", err)
	}
	md, err := os.ReadFile(filepath.Join(repo, "NEXT-DIRECTIONS.md"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		md = nil // no file, no direction
	case err != nil:
		return fmt.Errorf("NEXT-DIRECTIONS.md: %w", err)
	}
	f, carry, err := plan.NextDraft(a.File, plan.Derive(a.File, in), next, plan.Directions(md, maxDirections))
	if err != nil {
		if len(errs) > 0 {
			err = fmt.Errorf("%w (%v)", err, errors.Join(errs...))
		}
		return err
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	full := path
	if !filepath.IsAbs(full) {
		full = filepath.Join(repo, path)
	}
	w, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err // fs.ErrExist names the file: never written over
	}
	if _, err := w.Write(append(data, '\n')); err != nil {
		w.Close()
		os.Remove(full)
		return err
	}
	if err := w.Close(); err != nil {
		os.Remove(full)
		return err
	}
	list := func(name string, ids []string) string {
		s := fmt.Sprintf("%s %d", name, len(ids))
		if len(ids) > 0 {
			s += ": " + strings.Join(ids, ", ")
		}
		return s
	}
	_, err = fmt.Fprintf(out, "%s written (plan %s): %s; %s; %s.\nFill the goal, each new task's owner, title and check, then commit it and run: agentbus plan draft --from %s\n",
		path, f.Plan, list("carried", carry.Carried), list("next", carry.Next), list("directions", carry.Directions), path)
	return err
}

// carryLine is a context line's budget in runes: two lines and their
// break fit the question's 600, so a long first line never hides the second.
const carryLine = 299

// carryContext is what the question tells the person beside the state
// diff: the plan:next items the draft does not carry, and the unplanned
// items nobody sorted, for the person to sort in busmon (never tasks), one
// line each, each clipped alone. A read that failed says so: it is never
// an empty list.
func carryContext(ctx context.Context, b *bus.Bus, draft plan.File) string {
	in := map[string]bool{}
	for _, t := range draft.Tasks {
		in[t.ID] = true
	}
	var nextLine string
	next, err := b.PlanNext(ctx)
	var a plan.Active
	if err == nil { // the ids plan next draft gave the items depend on the active plan
		var active bool
		if a, active, err = plan.Load(ctx, b); err == nil && !active {
			err = errors.New("no plan is loaded")
		}
	}
	if err != nil {
		nextLine = fmt.Sprintf("next items: not read (%v)", err)
	} else {
		ids := plan.NextTaskIDs(a.File, next)
		var miss []string
		for i, it := range next {
			if !in[ids[i]] {
				miss = append(miss, strings.TrimSpace(it.Item+" "+it.Title))
			}
		}
		nextLine = fmt.Sprintf("next items not in the draft %d", len(miss))
		if len(miss) > 0 {
			nextLine += ": " + strings.Join(miss, "; ")
		}
	}
	var unLine string
	if u, err := b.PlanUnplanned(ctx); err != nil {
		unLine = fmt.Sprintf("unplanned: not read (%v)", err)
	} else {
		var keys []string
		for _, it := range plan.Unsorted(u.Items) {
			keys = append(keys, strings.TrimSpace(it.Key+" "+it.Title))
		}
		unLine = fmt.Sprintf("unplanned not sorted %d", len(keys))
		if len(keys) > 0 {
			unLine += " (sort them in busmon): " + strings.Join(keys, "; ")
		}
	}
	return clipRunes(nextLine, carryLine) + "\n" + clipRunes(unLine, carryLine)
}
