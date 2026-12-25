package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/mission"
	"github.com/netbja/agent-bus-monitor/plan"
)

const planUsage = "usage: plan show [--json] | plan load [<qid>] | plan draft <path>@<commit>|--from <file> [--build <path>|none] | plan draft show [--json] | plan draft --drop | plan link <task> --pr <n> | plan attach <task> req:<task>|pr:<n> [--undo] [--reason <r>|--as <person>] | plan next [show] [--json] | plan next add|drop <item> [--reason <r>|--as <person>] | plan next draft <path> | plan done <task> | plan note <task> <text...> | plan priority <task> high|normal|low --as <person> | plan ignore <pr>|pr:<n>|req:<task> [--undo] [--reason <r>|--as <person>] | plan clear"

// planWrites are the plan verbs that write it: master's (priority is the
// person's, by its own rule).
var planWrites = map[string]bool{"load": true, "link": true, "done": true, "note": true, "ignore": true, "clear": true, "attach": true}

// runPlan publishes and reads the project's plan (spec
// docs/superpowers/specs/2026-10-22-plan-view-design.md). It writes Redis
// only, never the file; repo is where load reads the file from Git.
func runPlan(ctx context.Context, b *bus.Bus, repo string, getenv func(string) string, args []string, out, errw io.Writer) int {
	if len(args) == 0 {
		args = []string{"show"}
	}
	verb, rest := args[0], args[1:]
	if planWrites[verb] || verb == "next" && len(rest) > 0 && (rest[0] == "add" || rest[0] == "drop") {
		return planWrite(ctx, b, repo, getenv, verb, rest, out, errw)
	}
	return planVerb(ctx, b, repo, getenv, verb, rest, out, errw)
}

// planWrite runs a verb that writes the plan, for master or the person alone:
// bus.ACLRoleOf takes what runs under it as master's.
func planWrite(ctx context.Context, b *bus.Bus, repo string, getenv func(string) string, verb string, rest []string, out, errw io.Writer) int {
	if err := refusePlanWrite(ctx, getenv); err != nil {
		fmt.Fprintf(errw, "plan %s: %v\n", verb, err)
		return 2
	}
	return planVerb(ctx, b, repo, getenv, verb, rest, out, errw)
}

// planVerb runs one verb of plan; a write comes through planWrite.
func planVerb(ctx context.Context, b *bus.Bus, repo string, getenv func(string) string, verb string, rest []string, out, errw io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(errw, "plan %s: %v\n", verb, err)
		return 1
	}
	// The approval checks (plan load's draft, plan done's person checks,
	// plan draft show) read the history archive too (bus.TypedApproval).
	b.SetApprovalArchive(archivedReplies(b.Project(), projectArchive(b, getenv)))
	switch verb {
	case "draft": // master's or the architect's, by its own rule (onboarding §8.1)
		return runPlanDraft(ctx, b, repo, getenv, rest, out, errw)
	case "show":
		rest, asJSON := extractBool(rest, "--json")
		if len(rest) != 0 {
			break
		}
		return planShow(ctx, b, asJSON, time.Now(), out, errw)
	case "load": // the approved draft only (plan-lifecycle §A4, Q2)
		if len(rest) > 1 {
			break
		}
		msg, err := planLoad(ctx, b, repo, rest)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintln(out, msg)
		return 0
	case "link":
		rest, pr := extractFlag(rest, "--pr")
		rest, ref := extractFlag(rest, "--ref")
		if ref != "" {
			if pr != "" || len(rest) != 1 {
				break
			}
			if err := b.PlanLinkRef(ctx, rest[0], ref); err != nil {
				return fail(err)
			}
			fmt.Fprintf(out, "%s linked to %s\n", rest[0], ref)
			return 0
		}
		n, err := strconv.Atoi(strings.TrimPrefix(pr, "#"))
		if len(rest) != 1 || err != nil {
			break
		}
		if err := b.PlanLink(ctx, rest[0], n); err != nil {
			return fail(err)
		}
		fmt.Fprintf(out, "%s linked to #%d\n", rest[0], n)
		return 0
	case "attach": // plan-lifecycle §A1 rule 2: the task's work, tied by hand; a sort (§A3)
		if ok, err := planAttachCmd(ctx, b, getenv, rest, out); err != nil {
			return fail(err)
		} else if ok {
			return 0
		}
	case "next": // plan-lifecycle §A3: what the next plan's draft takes
		if ok, err := planNextCmd(ctx, b, repo, getenv, rest, out); err != nil {
			return fail(err)
		} else if ok {
			return 0
		}
	case "done":
		if len(rest) != 1 {
			break
		}
		if err := planDoneLinked(ctx, b, rest[0]); err != nil { // plan-lifecycle §A2: linked work's state is its own
			return fail(err)
		}
		entry, qid, err := planDonePerson(ctx, b, rest[0])
		if err != nil {
			return fail(err)
		}
		if entry != "" {
			if err := b.PlanDoneApproved(ctx, rest[0], entry, qid); err != nil {
				return fail(err)
			}
			fmt.Fprintf(out, "%s recorded done (the person's passes %s to %s)\n", rest[0], entry, qid)
			return 0
		}
		head, err := planDoneHead(ctx, b, repo, getenv, rest[0])
		if err != nil {
			return fail(err)
		}
		if head == "" {
			err = b.PlanDone(ctx, rest[0])
		} else {
			err = b.PlanDoneAt(ctx, rest[0], head)
		}
		if err != nil {
			return fail(err)
		}
		if head != "" {
			fmt.Fprintf(out, "%s recorded done at %s (its check approved there)\n", rest[0], head[:7])
			return 0
		}
		fmt.Fprintf(out, "%s recorded done\n", rest[0])
		return 0
	case "note":
		if len(rest) < 2 {
			break
		}
		if err := b.PlanNote(ctx, rest[0], strings.Join(rest[1:], " ")); err != nil {
			return fail(err)
		}
		fmt.Fprintf(out, "%s noted\n", rest[0])
		return 0
	case "priority": // the person's, as request priority (views-redesign §4, step 4b)
		if err := planPriority(ctx, b, rest, out); err != nil {
			return fail(err)
		}
		return 0
	case "ignore": // not plan work (notes, a release, a hotfix): a sort (§A3)
		if ok, err := planIgnoreCmd(ctx, b, getenv, rest, out); err != nil {
			return fail(err)
		} else if ok {
			return 0
		}
	case "clear":
		if len(rest) != 0 {
			break
		}
		if err := b.ClearPlan(ctx); err != nil {
			return fail(err)
		}
		fmt.Fprintln(out, "plan cleared")
		return 0
	}
	fmt.Fprintln(errw, planUsage)
	return 2
}

// refusePlanWrite: the plan's writes are master's and the person's (ACL answer
// b, broker-hardening step 4). Another agent is refused by its environment, and
// by the registered agent it runs under, whatever that environment says: the
// rule bus.ACLUserFor has for the broker's user. Defence in depth, as run reset;
// the ACL users enforce it.
func refusePlanWrite(ctx context.Context, getenv func(string) string) error {
	if a := getenv("AGENT_BUS_AGENT"); a != "" && a != "master" {
		return fmt.Errorf("the plan's writes are master's (this is %s's agent environment, AGENT_BUS_AGENT)", a)
	}
	switch caller, err := requestDeps.AgentCaller(ctx); { // "<project>/<agent>"
	case errors.Is(err, errNoAncestry):
	case err != nil:
		return fmt.Errorf("the plan's writes are master's, and it cannot be checked that no other agent runs this (%v)", err)
	case caller != "" && caller[strings.LastIndex(caller, "/")+1:] != "master":
		return fmt.Errorf("the plan's writes are master's, and this runs under the agent %s", caller)
	}
	return nil
}

// errPlanLoadMigration is the old form plan load <path>@<commit>, refused
// with or without an approved draft (plan-lifecycle §A4, Q2).
var errPlanLoadMigration = errors.New("plans are adopted through a draft and the person's yes: agentbus plan draft <path>@<commit>, then plan load")

// errNoDraftToLoad: plan load with no draft recorded.
var errNoDraftToLoad = errors.New("no draft is recorded: plans are adopted through a draft and the person's yes (agentbus plan draft <path>@<commit>, or plan draft --from <file>), then plan load")

// planLoad loads the recorded draft, the only plan load loads
// (plan-lifecycle §A4, Q2; onboarding §8.5): args are none, or the draft's
// question id. The file is re-read at the draft's commit, and refused
// unless its blob is the one drafted; then the draft's own checks (the
// person's yes, the active plan's derive, the script).
func planLoad(ctx context.Context, b *bus.Bus, repo string, args []string) (string, error) {
	if len(args) == 1 && strings.Contains(args[0], "@") {
		return "", errPlanLoadMigration
	}
	d, drafted, err := b.PlanDraft(ctx)
	if err != nil {
		return "", err
	}
	if !drafted {
		return "", errNoDraftToLoad
	}
	if len(args) == 1 && args[0] != d.QID {
		return "", fmt.Errorf("the recorded draft is %s, not %s (agentbus plan draft show)", d.QID, args[0])
	}
	path, commit := d.Path, d.Commit
	g := mission.Git{Repo: repo}
	if d.Blob == "" {
		return "", fmt.Errorf("the draft records no blob of %s: run plan draft again", path)
	}
	blob, err := g.Run(ctx, "rev-parse", "--verify", "--quiet", commit+":"+path)
	if err != nil {
		return "", fmt.Errorf("%s at %s cannot be read again (%v): run plan draft again", path, shortSHA(commit), err)
	}
	if blob = strings.TrimSpace(blob); blob != d.Blob {
		return "", fmt.Errorf("%s at %s is blob %s, not %s as drafted: run plan draft again", path, shortSHA(commit), shortSHA(blob), shortSHA(d.Blob))
	}
	data, err := g.Show(ctx, commit, path)
	if err != nil {
		return "", fmt.Errorf("%s not found at %s", path, shortSHA(commit))
	}
	f, err := plan.Parse(data)
	if err != nil {
		return "", err
	}
	if err := planMissions(ctx, g, commit, f); err != nil {
		return "", err
	}
	ids := make([]string, len(f.Tasks))
	for i, t := range f.Tasks {
		ids[i] = t.ID
	}
	var build []byte
	if d.BuildPath != "" && d.BuildPath != "none" {
		if build, err = g.Show(ctx, commit, d.BuildPath); err != nil {
			if d.Build != "" {
				return "", fmt.Errorf("%s not found at %s", d.BuildPath, shortSHA(commit))
			}
			build = nil // the draft had none: absent here too
		}
	}
	ov, report, inputs, err := draftLoadPart1(ctx, b, f, d)
	if err != nil {
		return "", err
	}
	if afterDraftDerive != nil {
		afterDraftDerive()
	}
	entry, err := b.LoadPlanDraft(ctx, path, commit, data, build, ids, func(qid string) bus.AskQuestion { return adoptionQuestion(f, path, qid, ov) }, inputs)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("loaded plan %s (%d tasks) from %s@%s, the draft the person approved (%s)", f.Plan, len(f.Tasks), path, shortSHA(commit), entry) + report, nil
}

// afterDraftDerive runs between the load's derive (part 1) and the rest
// (a test's race, onboarding §8.5).
var afterDraftDerive func()

// draftLoadPart1 is the load's derive over an active plan (onboarding
// §8.5, part 1): the raw inputs of every active task the draft omits and
// does not stop are read first, then the rows are derived. A row whose
// read failed refuses; an omitted task in hand must be one of the record's
// stops ("started since the draft" otherwise), and a stop no longer in hand
// is reported, not refused. It returns what the draft replaces, the
// report of the stopped tasks for master (§8.6), and the inputs the
// script compares.
func draftLoadPart1(ctx context.Context, b *bus.Bus, f plan.File, d bus.PlanDraft) (*overActive, string, []bus.DraftInput, error) {
	a, active, err := plan.Load(ctx, b)
	if err != nil || !active {
		return nil, "", nil, err // none: the script checks the draft replaced none
	}
	inDraft := map[string]bool{}
	for _, t := range f.Tasks {
		inDraft[t.ID] = true
	}
	stops := map[string]bool{}
	for _, id := range d.StopIDs() {
		stops[id] = true
	}
	var compared []plan.Task
	for _, t := range a.File.Tasks {
		if !inDraft[t.ID] && !stops[t.ID] {
			compared = append(compared, t)
		}
	}
	inputs, err := b.ReadDraftInputs(ctx, plan.DraftInputs(b.Project(), compared))
	if err != nil {
		return nil, "", nil, err
	}
	in, _ := plan.Read(ctx, b, a.File) // a failed read leaves its rows Unknown, refused below
	var report strings.Builder
	var finished []string
	for _, r := range plan.Derive(a.File, in) {
		id := r.Task.ID
		switch {
		case r.State == plan.Unknown:
			return nil, "", nil, fmt.Errorf("cannot tell whether %s is in hand: a read failed", id)
		case inDraft[id]:
		case plan.InHand(r) && !stops[id]:
			return nil, "", nil, fmt.Errorf("%s started since the draft: the architect re-drafts", id)
		case stops[id] && !plan.InHand(r):
			finished = append(finished, id)
		}
	}
	byID := map[string]plan.Task{}
	for _, t := range a.File.Tasks {
		byID[t.ID] = t
	}
	for _, id := range d.StopIDs() {
		t := byID[id]
		if slices.Contains(finished, id) {
			fmt.Fprintf(&report, "\nfinished before the load: %s (owner %s, board %s)", id, t.Owner, boardOrNone(t.Board))
			continue
		}
		fmt.Fprintf(&report, "\nstops %s (owner %s, board %s): tell its owner, then close its request (agent-bus-master)", id, t.Owner, boardOrNone(t.Board))
	}
	return overOf(a, true, f, d.StopIDs()), report.String(), inputs, nil
}

func boardOrNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// planMissions is onboarding §7.3: a mission task's check is its
// missions.json test, read at the plan's commit; a file that cannot be read
// refuses (plan load and plan draft).
func planMissions(ctx context.Context, g mission.Git, commit string, f plan.File) error {
	return plan.CheckMissions(f, func(change string) (map[string]string, error) {
		raw, err := g.Show(ctx, commit, "docs/changes/"+change+"/missions.json")
		if err != nil {
			return nil, err
		}
		mf, err := mission.Parse(raw)
		if err != nil {
			return nil, err
		}
		tests := map[string]string{}
		for _, m := range mf.Missions {
			tests[m.ID] = m.Test
		}
		return tests, nil
	})
}

// shortRef is <branch>@<sha> with the sha cut to 7, as git shows it.
func shortRef(ref string) string {
	if i := strings.LastIndex(ref, "@"); i >= 0 && len(ref)-i-1 > 7 { // the sha follows the last "@"
		branch, sha := ref[:i], ref[i+1:]
		return branch + "@" + sha[:7]
	}
	return ref
}

type planTaskJSON struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Owner     string   `json:"owner"`
	State     string   `json:"state"`
	Label     string   `json:"label"`
	PR        int      `json:"pr,omitempty"`
	Ref       string   `json:"ref,omitempty"`
	Verdict   string   `json:"verdict,omitempty"`
	Note      string   `json:"note,omitempty"`
	Reason    string   `json:"reason,omitempty"`
	WaitingOn []string `json:"waiting_on,omitempty"`
	Ask       string   `json:"ask,omitempty"`
	Quiet     bool     `json:"quiet,omitempty"`
	LastFact  int64    `json:"last_fact,omitempty"`
	Run       []string `json:"run,omitempty"` // what the person runs (plan-lifecycle §A6)
}

// planStaleLabel is whether plan show calls the plan stale: the
// dispatcher's plan-stale record in warn (health.PlanStale), at the broker's
// time. A failed read says so on errw and calls nothing stale.
func planStaleLabel(ctx context.Context, b *bus.Bus, errw io.Writer) bool {
	records, err := b.Health(ctx)
	if err != nil {
		fmt.Fprintln(errw, "plan show: health records unreadable: staleness not judged")
		return false
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		fmt.Fprintln(errw, "plan show: server time unavailable: staleness not judged")
		return false
	}
	return health.PlanStale(records, now.UnixMilli())
}

func planShow(ctx context.Context, b *bus.Bus, asJSON bool, now time.Time, out, errw io.Writer) int {
	act, ok, err := plan.Load(ctx, b)
	if err != nil {
		fmt.Fprintf(errw, "plan show: %v\n", err)
		return 1
	}
	if !ok {
		fmt.Fprintln(errw, "plan show: no plan is loaded (a draft and the person's yes: agentbus plan draft <path>@<commit>, then plan load)")
		return 1
	}
	in, errs := plan.Read(ctx, b, act.File)
	rows := plan.Derive(act.File, in)
	done, total := plan.Count(rows)
	for _, e := range errs {
		fmt.Fprintf(errw, "plan show: %v\n", e)
	}
	fg := planForge(ctx)
	code := 0
	if len(errs) > 0 {
		code = 1
	}
	stale := planStaleLabel(ctx, b, errw)
	if asJSON {
		js := struct {
			Plan     string         `json:"plan"`
			Goal     string         `json:"goal"`
			Path     string         `json:"path"`
			Commit   string         `json:"commit"`
			LoadedAt int64          `json:"loaded_at"`
			Stale    bool           `json:"stale,omitempty"`
			Done     int            `json:"done"`
			Total    int            `json:"total"`
			Tasks    []planTaskJSON `json:"tasks"`
		}{Plan: act.File.Plan, Goal: act.File.Goal, Path: act.Record.Path, Commit: act.Record.Commit,
			LoadedAt: act.Record.LoadedAt, Stale: stale, Done: done, Total: total}
		for _, r := range rows {
			js.Tasks = append(js.Tasks, planTaskJSON{ID: r.Task.ID, Title: r.Task.Title, Owner: r.Task.Owner, State: string(r.State),
				Label: rowLabel(r, now), PR: r.PR, Ref: r.Ref, Verdict: r.Verdict, Note: r.Note, Reason: r.Reason, WaitingOn: r.WaitingOn,
				Ask: r.Ask, Quiet: plan.Quiet(r, now), LastFact: r.LastFact, Run: plan.PersonCommand(r, fg)})
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		enc.Encode(js)
		return code
	}
	head := fmt.Sprintf("plan %s %d/%d · %s · loaded %s ago (%s)", act.File.Plan, done, total, act.File.Goal,
		plan.Age(act.Record.LoadedAt, now), short7(act.Record.Commit))
	if stale {
		head += " · stale (master: ask the drafter for the next plan)"
	}
	fmt.Fprintln(out, head)
	for _, s := range plan.Order {
		var group []plan.Row
		for _, r := range rows {
			if r.State == s {
				group = append(group, r)
			}
		}
		if len(group) == 0 {
			continue
		}
		fmt.Fprintf(out, "\n%s (%d)\n", plan.Label(s), len(group))
		for _, r := range group {
			fmt.Fprintf(out, "  %-16s %s  [%s]%s\n", r.Task.ID, r.Task.Title, r.Task.Owner, rowDetails(r, now))
			for _, c := range plan.PersonCommand(r, fg) {
				fmt.Fprintf(out, "      Run: %s\n", c)
			}
		}
	}
	return code
}

// rowLabel is the state as a row reads it.
func rowLabel(r plan.Row, now time.Time) string {
	if r.State == plan.Done {
		return plan.DoneLabel(r, now)
	}
	return plan.Label(r.State)
}

func rowDetails(r plan.Row, now time.Time) string {
	var parts []string
	if r.PR > 0 {
		parts = append(parts, fmt.Sprintf("#%d", r.PR))
	}
	if r.Ref != "" {
		parts = append(parts, "ref "+shortRef(r.Ref))
	}
	if r.Verdict != "" && r.State != plan.Done {
		parts = append(parts, r.Verdict)
	}
	if r.State == plan.Done {
		parts = append(parts, plan.DoneLabel(r, now))
	} else if r.Reason != "" {
		parts = append(parts, r.Reason)
	}
	if len(r.WaitingOn) > 0 && r.State == plan.Upcoming {
		parts = append(parts, "waiting on "+strings.Join(r.WaitingOn, ", "))
	}
	if r.Ask != "" {
		parts = append(parts, "ask "+r.Ask)
	}
	if plan.Quiet(r, now) {
		parts = append(parts, "quiet "+plan.Age(r.LastFact, now))
	}
	if r.Note != "" {
		parts = append(parts, r.Note)
	}
	if len(parts) == 0 {
		return ""
	}
	return "  " + strings.Join(parts, " · ")
}

func short7(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

// planForge is the forge a merge's command names (plan-lifecycle §A6): the
// one deliver uses, delivery.forge and this checkout's origin; with no
// origin, local (no command). A seam for tests.
var planForge = func(ctx context.Context) forge.Forge {
	origin, err := exec.CommandContext(ctx, "git", "remote", "get-url", "origin").Output()
	has := err == nil && strings.TrimSpace(string(origin)) != ""
	return forge.Resolve(config.Machine(os.Getenv).String("delivery.forge"), strings.TrimSpace(string(origin)), has)
}
