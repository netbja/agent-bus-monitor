package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/netbja/agent-bus-monitor/review"
	"io"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/plan"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/setup"
)

// `agentbus deliver <branch>` (spec
// docs/superpowers/specs/2026-11-01-forge-delivery-design.md): the approved
// head of a branch, pushed and opened as a pull or merge request on the
// repository's forge, or handed to the person in local mode. Every external
// command goes through deliverDeps.Run; nothing leaves the machine before the
// 4-eyes proof bound to the head holds.

const deliverUsage = "usage: deliver <branch> [--task <plan-task>] [--subject <s>] [--base <b>] [--title <t>] [--body-file <path>] [--dry-run] [--single-approval <reason>]"

// deliverBodyMax keeps the body under GitHub's 65 536 characters.
const deliverBodyMax = 60000

// glabDescMax keeps glab's description argv under Linux's 128 KiB for one
// argument (MAX_ARG_STRLEN), whatever its runes weigh.
const glabDescMax = 100000

type deliverDeps struct {
	Run     setup.Runner
	Dir     string                   // the repository deliver runs in
	TempDir string                   // where the body file is written ("" = the system's)
	Setting func(name string) string // delivery.forge, delivery.base
	// ProjectBase is the base the project's template names ([delivery] base,
	// dev-branch-flow §4.1), above the machine's delivery.base; ok false
	// when it names none. nil = none.
	ProjectBase func() (base string, ok bool, err error)
	Verdicts    func(ctx context.Context, subject string) ([]bus.Verdict, error)
	Plan        func(ctx context.Context) (plan.File, bool, error)
	LinkPR      func(ctx context.Context, task string, n int) error
	LinkRef     func(ctx context.Context, task, ref string) error
	// Report tells master what was delivered; nil when master itself runs it.
	Report func(ctx context.Context, msg string) error
	// MayDeliver refuses a caller whose role may not deliver; nil = no check.
	MayDeliver func(self string) error
	// MarkDue marks the merge queue due after a delivery, so the dispatcher
	// passes at once and the PR is a row in For you within seconds
	// (merge-popup-setting, the person's choice A). nil = none.
	MarkDue func(ctx context.Context) error
	// Trace writes a delivery with one approval (--single-approval) to the
	// bus, where the person reads it. nil = none.
	Trace func(ctx context.Context, msg string) error
	// Audit writes the delivery's audit lines (audit step 2): push after the
	// push, deliver once delivered, deliver refused when the approvals stop
	// it. nil = none.
	Audit func(bus.AuditEntry)
	// Policy reads the project's single-approval settings (single-approval
	// §3.1), only when fewer than two reviewers approve the head. nil = off.
	Policy func() (smallPolicy, error)
	// RecordDelivered records the delivery link on the board request of the
	// subject (cleaning-up-agents §8.2): its task and state, "" when none
	// matched. nil = none.
	RecordDelivered func(ctx context.Context, subject, author string, l bus.DeliveredLink) (task, state string, err error)
}

// gitEnvRunner is the real runner for deliver: execRunner without an
// inherited GIT_DIR or GIT_WORK_TREE, so git reads the repository in Dir.
type gitEnvRunner struct{}

func (gitEnvRunner) Run(ctx context.Context, c setup.Cmd) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_DIR=") && !strings.HasPrefix(kv, "GIT_WORK_TREE=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, c.Env...)
	cmd.Dir = c.Dir
	if c.Stdout {
		return cmd.Output()
	}
	return cmd.CombinedOutput()
}

func (gitEnvRunner) LookPath(name string) (string, error) { return exec.LookPath(name) }

// planLinkByMaster is a non-master deliverer's plan link: a directive to
// master with the command to run, never a write of the plan's facts.
func planLinkByMaster(b *bus.Bus, self string) (func(context.Context, string, int) error, func(context.Context, string, string) error) {
	ask := func(ctx context.Context, command string) error {
		_, err := b.Cmd(bus.Composed(ctx), self, "master", bus.CmdDirective, "", "record the delivery in the plan: agentbus "+command)
		return err
	}
	return func(ctx context.Context, task string, n int) error {
			return ask(ctx, fmt.Sprintf("plan link %s --pr %d", task, n))
		},
		func(ctx context.Context, task, ref string) error { return ask(ctx, "plan link "+task+" --ref "+ref) }
}

func realDeliverDeps(b *bus.Bus, self, dir string) deliverDeps {
	settings := config.Machine(os.Getenv)
	d := deliverDeps{
		Run: gitEnvRunner{}, Dir: dir,
		Setting: settings.String,
		ProjectBase: func() (string, bool, error) {
			return rolecfg.DeliveryBase(os.Getenv, b.Project())
		},
		Verdicts: b.Verdicts,
		Plan: func(ctx context.Context) (plan.File, bool, error) {
			rec, ok, err := b.Plan(ctx)
			if err != nil || !ok {
				return plan.File{}, ok, err
			}
			f, err := plan.Parse([]byte(rec.File))
			return f, err == nil, err
		},
		LinkPR: b.PlanLink, LinkRef: b.PlanLinkRef,
		RecordDelivered: b.RecordDelivered,
		MayDeliver:      deliverRoleCheck(os.Environ()),
		MarkDue:         b.MarkMergeQueueDue,
		Trace: func(ctx context.Context, msg string) error {
			_, err := b.Report(ctx, self, bus.ReportNote, msg)
			return err
		},
		Policy: func() (smallPolicy, error) { return projectSmallPolicy(os.Getenv, b.Project()) },
		Audit:  func(e bus.AuditEntry) { b.AuditAfter(context.Background(), e) },
	}
	if self != "master" {
		// The plan's writes are master's (ACL answer b): another deliverer
		// asks master to record the link.
		d.LinkPR, d.LinkRef = planLinkByMaster(b, self)
		d.Report = func(ctx context.Context, msg string) error {
			id, err := b.Report(ctx, self, bus.ReportNote, msg)
			if err == nil {
				_, err = b.Cmd(bus.Composed(ctx), self, "master", bus.CmdDirective, id, reportNotice(id, msg))
			}
			return err
		}
	}
	return d
}

type deliverOpts struct {
	branch, task, subject, base, title, bodyFile string
	dry                                          bool
	single                                       string // --single-approval: the emergency's reason
}

// deliverDescMax bounds a --body-file read; the body is capped after.
const deliverDescMax = 1 << 20

// deliverRoleCheck reads the manifest the launcher used (ROLES_TOML, else
// the repository's): only a role with delivers = true delivers (master and
// docs, forge-delivery answer 3), checked here before any git call whatever
// the command's spelling; the tool rules only echo it. The caller is
// AGENT_BUS_AGENT, which the identity guard requires inside an agent's terminal.
// Defence in depth, not a boundary: the bus is no boundary against the local
// user.
func deliverRoleCheck(env []string) func(self string) error {
	path, _ := manifestPath(env)
	return deliverRoleCheckFrom(env, path)
}

// deliverRoleCheckFrom fails closed (reviewer-codex): a manifest named by
// ROLES_TOML or AGENTBUS_REPO that cannot be read or loaded refuses anyone;
// with none configured, the one found at path is read, and if there is none
// an agent in its terminal (AGENTBUS_TERM_ID) is refused while a person outside the terminals may.
func deliverRoleCheckFrom(env []string, path string) func(self string) error {
	return func(self string) error {
		explicit := false
		for _, k := range []string{"ROLES_TOML", "AGENTBUS_REPO"} {
			if v, ok := lookupEnv(env, k); ok && v != "" {
				explicit = true
			}
		}
		if path == "" {
			if explicit {
				return errors.New("cannot read the manifest ROLES_TOML or AGENTBUS_REPO names, to check who delivers")
			}
		} else if _, err := os.Stat(path); err != nil {
			if explicit {
				return fmt.Errorf("cannot read %s to check who delivers: %v", path, err)
			}
			path = ""
		}
		if path == "" {
			if pane, ok := lookupEnv(env, "AGENTBUS_TERM_ID"); ok && pane != "" {
				return fmt.Errorf("cannot read a roles.toml to check that %s delivers (set ROLES_TOML); an agent's terminal never delivers unchecked", self)
			}
			return nil // a person outside the agents' terminals
		}
		m, err := rolecfg.Load(path)
		if err != nil {
			return fmt.Errorf("cannot read %s to check who delivers: %v", path, err)
		}
		if !m.MayDeliver(self) {
			return fmt.Errorf("%s may not deliver: only a role with delivers = true in %s pushes and opens requests (master and docs)", self, path)
		}
		return nil
	}
}

func runDeliver(ctx context.Context, d deliverDeps, self string, args []string, out, errw io.Writer) int {
	if d.MayDeliver != nil {
		if err := d.MayDeliver(self); err != nil {
			fmt.Fprintf(errw, "deliver: %v\n", err)
			return 1
		}
	}
	var o deliverOpts
	args, o.task = extractFlag(args, "--task")
	args, o.subject = extractFlag(args, "--subject")
	args, o.base = extractFlag(args, "--base")
	args, o.title = extractFlag(args, "--title")
	args, o.bodyFile = extractFlag(args, "--body-file")
	args, o.dry = extractBool(args, "--dry-run")
	singleGiven := slices.Contains(args, "--single-approval")
	args, o.single = extractFlag(args, "--single-approval")
	o.single = strings.TrimSpace(o.single)
	if len(args) != 1 || singleGiven && o.single == "" {
		fmt.Fprintln(errw, deliverUsage)
		return 1
	}
	o.branch = args[0]
	head8 := "" // the head's first 8, once read: what the audit lines name
	audit := func(action, target, outcome, detail string) {
		if d.Audit != nil {
			d.Audit(bus.AuditEntry{Action: action, Actor: self, Target: target, Outcome: outcome, Detail: detail})
		}
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(errw, "deliver: "+format+"\n", a...)
		if code == 3 { // the approvals refused it: nothing delivered
			audit("deliver", o.branch, bus.AuditRefused, o.branch+" head "+head8+": not approved")
		}
		return code
	}
	if !config.ValidBranchName(o.branch) {
		return fail(1, "%q is not a valid branch name", o.branch)
	}
	if o.base == "" && d.ProjectBase != nil {
		b, ok, err := d.ProjectBase()
		if err != nil {
			return fail(1, "%v (or pass --base)", err)
		}
		if ok {
			o.base = b
		}
	}
	if o.base == "" {
		o.base = d.Setting("delivery.base")
	}
	if !config.ValidBranchName(o.base) || o.base == "HEAD" {
		return fail(1, "base %q is not a valid branch name", o.base)
	}
	// The description, read before anything leaves the machine.
	desc := ""
	if o.bodyFile != "" {
		st, err := os.Stat(o.bodyFile)
		if err != nil || !st.Mode().IsRegular() || st.Size() > deliverDescMax {
			return fail(1, "cannot read the body file %s (a regular file of at most 1 MiB)", o.bodyFile)
		}
		f, err := os.Open(o.bodyFile)
		if err != nil {
			return fail(1, "cannot read the body file %s: %v", o.bodyFile, err)
		}
		text, err := readDesc(f)
		f.Close()
		if err != nil {
			return fail(1, "cannot read the body file %s: %v", o.bodyFile, err)
		}
		desc = screenDesc(text)
	}
	git := func(args ...string) (string, error) {
		b, err := d.Run.Run(ctx, setup.Cmd{Name: "git", Args: args, Dir: d.Dir})
		return string(b), err
	}

	// 1. The head, resolved once: every later step names H.
	h, err := git("rev-parse", "--verify", "--quiet", "refs/heads/"+o.branch+"^{commit}")
	h = strings.TrimSpace(h)
	if len(h) >= 8 {
		head8 = h[:8]
	}
	if err != nil || !bus.ValidHead(h) {
		return fail(1, "no local branch %s", o.branch)
	}

	// The forge, from the machine's setting and origin.
	setting := d.Setting("delivery.forge")
	originURL, err := git("remote", "get-url", "origin")
	hasOrigin := err == nil && strings.TrimSpace(originURL) != ""
	if !hasOrigin && setting != "auto" && setting != string(forge.Local) {
		return fail(1, "delivery.forge is %s but there is no origin remote", setting)
	}
	f := forge.Resolve(setting, strings.TrimSpace(originURL), hasOrigin)
	if f.Note != "" {
		fmt.Fprintln(errw, f.Note)
	}
	// git push origin honours remote.origin.pushurl: a push target that is
	// not origin's repository would push to one place and open the request
	// on another (reviewer-codex). Compared as host/owner/repo, never printed
	// with user info.
	if f.Kind != forge.Local {
		pushURL, err := git("remote", "get-url", "--push", "origin")
		if err != nil {
			return fail(1, "cannot read origin's push URL")
		}
		fetchAt := forge.Resolve("auto", strings.TrimSpace(originURL), true)
		pushAt := forge.Resolve("auto", strings.TrimSpace(pushURL), true)
		if fetchAt.Host != pushAt.Host || fetchAt.Owner != pushAt.Owner || fetchAt.Repo != pushAt.Repo {
			return fail(1, "origin fetches from %s but pushes to %s (remote.origin.pushurl): deliver cannot tell which forge the request belongs on; make them the same repository",
				placeOf(fetchAt), placeOf(pushAt))
		}
	}

	// 2. Ahead of the base: origin's, fetched, in a forge mode; the local one in local mode.
	baseRef := "refs/heads/" + o.base
	if f.Kind != forge.Local {
		// An explicit refspec: a single-branch clone's or a narrowed fetch
		// refspec would leave origin/<base> absent or stale (foureyes).
		if _, err := git("fetch", "origin", "+refs/heads/"+o.base+":refs/remotes/origin/"+o.base); err != nil {
			return fail(1, "cannot read origin/%s", o.base)
		}
		baseRef = "refs/remotes/origin/" + o.base
	}
	n, err := git("rev-list", "--count", baseRef+".."+h)
	if c, cerr := strconv.Atoi(strings.TrimSpace(n)); err != nil || cerr != nil || c == 0 {
		return fail(1, "%s is not ahead of %s", o.branch, strings.TrimPrefix(strings.TrimPrefix(baseRef, "refs/remotes/"), "refs/heads/"))
	}

	// 3. The 4-eyes proof, bound to H.
	var task *plan.Task
	if o.task != "" && d.Plan != nil {
		if pf, ok, err := d.Plan(ctx); err == nil && ok {
			for i := range pf.Tasks {
				if pf.Tasks[i].ID == o.task {
					task = &pf.Tasks[i]
				}
			}
		}
	}
	subject := o.subject
	// A task naming a review or board subject gives it; one naming neither
	// keeps the branch's proof (G8 moved the plan's reading to the task id,
	// not deliver's).
	if subject == "" && task != nil && (task.Review != "" || task.Board != "") {
		subject = task.ReviewSubject()
	}
	if subject == "" {
		subject = o.branch
	}
	vs, err := d.Verdicts(ctx, subject)
	if err != nil {
		return fail(1, "cannot read the verdicts on %s: %v", subject, err)
	}
	state, idx := bus.RollUp(vs)
	if state != "APPROVED" || vs[idx].Head != h {
		found := "no approved head"
		if state == "APPROVED" && vs[idx].Head != "" {
			found = "approved head " + vs[idx].Head
		} else if state == "APPROVED" {
			found = "an approval that names no head (verdict --head)"
		}
		return fail(3, "%s is %s with %s; the branch head is %s: nothing delivered", subject, state, found, h)
	}
	approvals := approvalsOn(vs, h)
	// The approvals the head needs (claude-bp-guardrails-plan §3.2): under
	// review.depth = paths, its class's (review.Needed, the merge queue's own
	// rule), the class computed here from the diff about to be delivered,
	// never declared by its author; under off, both reviewers as before
	// (merge-popup-setting, the person's answer 3), or one for a small change
	// under the project's delivery.single_approval (single-approval §4,
	// deliversingle.go). The settings are read first: unreadable, the
	// strictest class applies.
	reviewers := bus.CurrentApprovers(vs, h)
	policy, policyRead := defaultPolicy, false
	var perr error
	if d.Policy != nil {
		if p, err := d.Policy(); err != nil {
			perr = err
		} else {
			policy, policyRead = p, true
		}
	}
	one := "" // the single-approval line the body and the trace carry
	enough := len(reviewers) >= 2
	class := review.None
	if perr != nil || policy.Depth == review.DepthPaths {
		c, why := reviewClass(git, baseRef, h)
		class = review.ClassAt(c, policy.Depth, perr)
		ok, need := review.Needed(class, reviewers, bus.StandingRejecters(vs))
		enough = ok
		if !ok && o.single == "" {
			if perr != nil {
				return fail(1, "cannot read the single-approval settings (review.depth among them): %v: the strictest rule applies, %s: nothing delivered", perr, need)
			}
			because := ""
			if why != "" {
				because = " (" + why + ")"
			}
			return fail(3, "%s@%s: %s%s: nothing delivered. In an emergency: --single-approval <reason>, written in the request and traced on the bus",
				subject, h, need, because)
		}
	} else if !enough && o.single == "" {
		if policy.Mode != "small" {
			return fail(3, "%s@%s has %d independent approval(s) (%s); both reviewers must approve the head: nothing delivered. "+
				"In an emergency: --single-approval <reason>, written in the request and traced on the bus", subject, h, len(reviewers), strings.Join(reviewers, ", "))
		}
		c, why := sizeOf(git, baseRef, h, policy)
		if why != "" {
			return fail(3, "%s@%s has 1 approval and its size is unknown (%s): nothing delivered", subject, h, why)
		}
		line, refusal := oneApproval(vs, subject, h, c, policy)
		if refusal != "" {
			return fail(3, "%s Nothing delivered.", refusal)
		}
		one, enough = line, true
	}

	// The commits and the body, every line through SafeText.
	log, err := git("log", "--reverse", "--format=%H%x09%s", baseRef+".."+h)
	if err != nil {
		return fail(1, "cannot list the commits of %s", o.branch)
	}
	var commits [][2]string
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		if sha, subj, ok := strings.Cut(line, "\t"); ok {
			commits = append(commits, [2]string{sha, subj})
		}
	}
	title := o.title
	if title == "" && task != nil {
		title = task.Title
	}
	if title == "" && len(commits) > 0 {
		title = commits[0][1]
	}
	title = deliverTitle(title, o.branch)
	body := deliverBody(title, commits, approvals, h, desc)
	switch {
	case one != "":
		body += "\n**" + one + "**\n"
	case o.single != "" && !enough:
		body += "\n**delivered with one approval: " + safeLine(o.single) + "** (agentbus deliver --single-approval)\n"
	default:
		o.single = "" // the needed approvals: no emergency to trace
	}

	link := func(prN int) int {
		if o.task == "" {
			return 0
		}
		var err error
		if prN > 0 {
			err = d.LinkPR(ctx, o.task, prN)
		} else {
			err = d.LinkRef(ctx, o.task, o.branch+"@"+h)
		}
		if err != nil {
			fmt.Fprintf(errw, "deliver: the delivery stands, but the plan link was not recorded: %v\n", err)
			return 2
		}
		return 0
	}
	// record writes the delivery link on the subject's board request, by the
	// author of the approve that names the head (cleaning-up-agents §8.2):
	// nothing matched records nothing, a failure leaves the delivery standing.
	record := func(prN int) {
		if d.RecordDelivered == nil || len(approvals) == 0 {
			return
		}
		task, state, err := d.RecordDelivered(ctx, subject, approvals[0].Author, bus.DeliveredLink{PR: prN, Head: h, Branch: o.branch, Base: o.base})
		switch {
		case err != nil:
			fmt.Fprintf(errw, "deliver: the delivery stands, but the request link was not recorded: %v\n", err)
		case state == "accepted":
			fmt.Fprintf(out, "recorded on request %s: its merge closes it once its owner is gone; if more steps follow, run agentbus request review %s --more\n", task, task)
		}
	}
	// tell runs once per delivery, never on a dry run or a refusal: it
	// reports to master, marks the merge queue due and traces an emergency.
	tell := func(msg string) {
		if d.Report != nil {
			if err := d.Report(ctx, msg); err != nil {
				fmt.Fprintf(errw, "deliver: telling master failed: %v\n", err)
			}
		}
		if d.MarkDue != nil {
			if err := d.MarkDue(ctx); err != nil {
				fmt.Fprintf(errw, "deliver: marking the merge queue due failed (it passes within 5 minutes): %v\n", err)
			}
		}
		if one != "" && d.Trace != nil {
			if err := d.Trace(ctx, fmt.Sprintf("%s@%s delivered on one approval: %s (%s)", subject, h, one, msg)); err != nil {
				fmt.Fprintf(errw, "deliver: tracing the single approval failed: %v\n", err)
			}
		}
		if o.single != "" && d.Trace != nil {
			if err := d.Trace(ctx, fmt.Sprintf("%s@%s delivered with one approval: %s (%s)", subject, h, o.single, msg)); err != nil {
				fmt.Fprintf(errw, "deliver: tracing the single approval failed: %v\n", err)
			}
		}
	}

	if o.dry {
		if f.Kind == forge.Local {
			fmt.Fprintf(out, "would hand %s (%s) to the person: git switch %s && git merge --no-ff %s\n", o.branch, h, o.base, h)
		} else {
			fmt.Fprintf(out, "would push %s to origin %s and deliver it on %s to %s\n", h, o.branch, f.Kind, o.base)
		}
		fmt.Fprintf(out, "title: %s\n\n%s", title, body)
		if !policyRead && d.Policy != nil {
			if p, err := d.Policy(); err == nil {
				policy = p
			}
		}
		size := "unknown"
		if c, why := sizeOf(git, baseRef, h, policy); why != "" {
			size += " (" + why + ")"
		} else {
			size = c.String()
		}
		fmt.Fprintf(out, "\nsize: %s (single-approval §3.2)\n", size)
		switch {
		case one != "":
			fmt.Fprintf(out, "approval: %s\n", one)
		case o.single != "":
			fmt.Fprintf(out, "approval: one, the emergency (--single-approval)\n")
		case class != review.None:
			fmt.Fprintf(out, "approval: %s, %s (%s)\n", class, review.Need(class), strings.Join(reviewers, ", "))
		default:
			fmt.Fprintf(out, "approval: two approvals (%s)\n", strings.Join(reviewers, ", "))
		}
		return 0
	}

	// Local: nothing pushed, nothing fetched; the person merges the approved commit.
	if f.Kind == forge.Local {
		code := link(0)
		record(0)
		cmd := fmt.Sprintf("git switch %s && git merge --no-ff %s", o.base, h)
		audit("deliver", o.branch, bus.AuditOK, o.branch+" head "+head8+" into "+o.base+", local: the person merges")
		fmt.Fprintf(out, "delivered %s@%s (local): the person merges with\n  %s\n", o.branch, h, cmd)
		tell(fmt.Sprintf("delivered %s@%s (local mode): the person merges with `%s`", o.branch, h, cmd))
		return code
	}

	// Push the checked commit, no upstream.
	if msg, err := git("push", "origin", h+":refs/heads/"+o.branch); err != nil {
		audit("push", o.branch, bus.AuditFailed, "head "+head8+" to origin")
		return fail(1, "push refused: %s", strings.TrimSpace(msg))
	}
	audit("push", o.branch, bus.AuditOK, "head "+head8+" to origin")

	prN, prURL := 0, ""
	switch f.Kind {
	case forge.GitHub:
		prN, prURL = deliverGitHub(ctx, d, o, title, body, errw)
	case forge.GitLab:
		prN, prURL = deliverGitLab(ctx, d, o, title, body, errw)
	}
	if prN > 0 {
		audit("deliver", "pr "+strconv.Itoa(prN), bus.AuditOK, o.branch+" head "+head8+" into "+o.base)
		code := link(prN)
		record(prN)
		fmt.Fprintf(out, "delivered %s: %s\n", o.branch, prURL)
		tell(fmt.Sprintf("delivered %s@%s: %s", o.branch, h, prURL))
		return code
	}
	// None: a remote with no forge adapter (master-idle §3.1): pushed, no
	// request page; the person merges the branch.
	if f.Kind == forge.None {
		audit("deliver", o.branch, bus.AuditOK, o.branch+" head "+head8+" into "+o.base+", no forge: the person merges")
		code := link(0)
		record(0)
		fmt.Fprintf(out, "pushed %s@%s (no forge): the person merges it into %s\n", o.branch, h, o.base)
		tell(fmt.Sprintf("pushed %s@%s (no forge): the person merges it into %s", o.branch, h, o.base))
		return code
	}
	// Link mode: the forge's own new-request page.
	page := linkPage(f, o.base, o.branch)
	code := link(0)
	record(0) // no pull request yet: the pass judges the head, as in local mode
	if page == "" {
		fmt.Fprintf(out, "pushed %s@%s; page unknown: origin names no owner and repository, open the request on %s by hand\n", o.branch, h, f.Kind)
		tell(fmt.Sprintf("pushed %s@%s; the request is to open on %s by hand (page unknown)", o.branch, h, f.Kind))
		return code
	}
	fmt.Fprintf(out, "pushed %s@%s; open the request at\n  %s\n", o.branch, h, page)
	tell(fmt.Sprintf("pushed %s@%s; the request is to open at %s", o.branch, h, page))
	return code
}

// placeOf names a remote's repository for a message: host/owner/repo, never
// the URL (it may hold user info).
func placeOf(f forge.Forge) string {
	if f.Host == "" {
		return "a local path"
	}
	return f.Host + "/" + f.Owner + "/" + f.Repo
}

// approvalsOn is every independent approve naming h, oldest first.
func approvalsOn(vs []bus.Verdict, h string) []bus.Verdict {
	var a []bus.Verdict
	for _, v := range vs {
		if v.Decision == "approve" && v.Reviewer != v.Author && v.Head == h {
			a = append(a, v)
		}
	}
	return a
}

// safeLine is s's first line, or [redacted] whole when it fails SafeText.
func safeLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	s = strings.TrimSpace(s)
	if !health.SafeText(s) {
		return health.Redacted
	}
	return s
}

func deliverTitle(t, branch string) string {
	t = safeLine(t)
	if t == "" {
		t = branch
	}
	if r := []rune(t); len(r) > 256 {
		t = string(r[:256])
	}
	return t
}

// screenDesc is a --body-file's text as it may reach the forge: control
// characters but tab dropped, and each line that looks like a credential
// replaced whole (health.Redact).
func screenDesc(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, l := range lines {
		l = strings.Map(func(r rune) rune {
			if r != '\t' && unicode.IsControl(r) {
				return -1
			}
			return r
		}, l)
		lines[i] = health.Redact(l)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// readDesc reads a --body-file through its bound: a file that grew past it
// after the size check is refused, never read whole (foureyes).
func readDesc(r io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(r, deliverDescMax+1))
	if err != nil {
		return "", err
	}
	if len(b) > deliverDescMax {
		return "", errors.New("larger than 1 MiB")
	}
	return string(b), nil
}

// deliverCut says the description was shortened to fit the request.
const deliverCut = "\n\n_(description cut to fit the request)_\n"

// deliverBody is the request's description: the title, then the given
// description (--body-file) or the commits' subjects, then the 4-eyes record
// and the footer. The part before the record is shortened so the whole fits
// both GitHub's runes and glab's argv bytes (foureyes). The record keeps half
// of each: past it, its oldest approvals are summed up in one line, never the
// newest nor the footer (reviewer-codex); each line is one screened line, so
// the newest always fits.
func deliverBody(title string, commits [][2]string, approvals []bus.Verdict, h, desc string) string {
	var head strings.Builder
	head.WriteString(title + "\n\n")
	if desc != "" {
		head.WriteString(desc + "\n")
		commits = nil
	} else {
		head.WriteString("## Commits\n")
	}
	for _, c := range commits {
		short := c[0]
		if len(short) > 7 {
			short = short[:7]
		}
		fmt.Fprintf(&head, "- `%s` %s\n", short, safeLine(c[1]))
	}
	lines := make([]string, len(approvals))
	for i, v := range approvals {
		at := time.UnixMilli(v.TS).UTC().Format("2006-01-02 15:04")
		ref := ""
		if v.Ref != "" {
			ref = " (`" + safeLine(v.Ref) + "`)"
		}
		lines[i] = fmt.Sprintf("- approved by %s at %s on `%s`%s: %s\n", v.Reviewer, at, h, ref, safeLine(v.Message))
	}
	record := func(drop int) string {
		var rec strings.Builder
		rec.WriteString("\n## 4-eyes\n")
		if drop > 0 {
			fmt.Fprintf(&rec, "- %d earlier approval(s) on this head: see agentbus verdicts\n", drop)
		}
		for _, l := range lines[drop:] {
			rec.WriteString(l)
		}
		rec.WriteString("\n🤖 Generated with agent-bus (`agentbus deliver`)\n")
		return rec.String()
	}
	drop := 0
	rs := record(0)
	for drop < len(lines)-1 && (utf8.RuneCountInString(rs) > deliverBodyMax/2 || len(rs) > glabDescMax/2) {
		drop++
		rs = record(drop)
	}
	hs := head.String()
	if utf8.RuneCountInString(hs+rs) <= deliverBodyMax && len(hs+rs) <= glabDescMax {
		return hs + rs
	}
	runes := deliverBodyMax - utf8.RuneCountInString(rs+deliverCut)
	bytes := glabDescMax - len(rs+deliverCut)
	if r := []rune(hs); len(r) > runes {
		hs = string(r[:runes])
	}
	return capBytes(hs, bytes) + deliverCut + rs
}

// cliReady: the forge CLI is on PATH and its own status command exits 0
// (its output is never read).
func cliReady(ctx context.Context, d deliverDeps, name string, errw io.Writer) bool {
	if _, err := d.Run.LookPath(name); err != nil {
		fmt.Fprintf(errw, "%s is not on PATH: link mode (install it, then %s auth login)\n", name, name)
		return false
	}
	if _, err := d.Run.Run(ctx, setup.Cmd{Name: name, Args: []string{"auth", "status"}, Dir: d.Dir}); err != nil {
		fmt.Fprintf(errw, "%s is not logged in: link mode (run %s auth login)\n", name, name)
		return false
	}
	return true
}

func deliverGitHub(ctx context.Context, d deliverDeps, o deliverOpts, title, body string, errw io.Writer) (int, string) {
	if !cliReady(ctx, d, "gh", errw) {
		return 0, ""
	}
	view := func() (int, string) {
		b, err := d.Run.Run(ctx, setup.Cmd{Name: "gh", Args: []string{"pr", "view", o.branch, "--json", "number,url,state"}, Dir: d.Dir, Stdout: true})
		var pr struct {
			Number int    `json:"number"`
			URL    string `json:"url"`
			State  string `json:"state"`
		}
		if err != nil || json.Unmarshal(b, &pr) != nil || pr.State != "OPEN" {
			return 0, ""
		}
		return pr.Number, pr.URL
	}
	if n, u := view(); n > 0 {
		return n, u
	}
	file, err := writeBody(d.TempDir, body)
	if err != nil {
		fmt.Fprintf(errw, "cannot write the body: %v: link mode\n", err)
		return 0, ""
	}
	defer os.Remove(file)
	if _, err := d.Run.Run(ctx, setup.Cmd{Name: "gh", Args: []string{"pr", "create", "--base", o.base, "--head", o.branch,
		"--title", title, "--body-file", file}, Dir: d.Dir}); err != nil {
		fmt.Fprintf(errw, "gh pr create failed (%v): link mode for this run\n", err)
		return 0, ""
	}
	return view()
}

// glab mr create takes the description only as an argument: the one argv
// exception, holding only SafeText lines (spec, "The steps per forge").
func deliverGitLab(ctx context.Context, d deliverDeps, o deliverOpts, title, body string, errw io.Writer) (int, string) {
	if !cliReady(ctx, d, "glab", errw) {
		return 0, ""
	}
	view := func() (int, string) {
		b, err := d.Run.Run(ctx, setup.Cmd{Name: "glab", Args: []string{"mr", "view", o.branch, "--output", "json"}, Dir: d.Dir, Stdout: true})
		var mr struct {
			IID    int    `json:"iid"`
			WebURL string `json:"web_url"`
			State  string `json:"state"`
		}
		if err != nil || json.Unmarshal(b, &mr) != nil || mr.State != "opened" {
			return 0, ""
		}
		return mr.IID, mr.WebURL
	}
	if n, u := view(); n > 0 {
		return n, u
	}
	if _, err := d.Run.Run(ctx, setup.Cmd{Name: "glab", Args: []string{"mr", "create", "--source-branch", o.branch,
		"--target-branch", o.base, "--title", title, "--description", capBytes(body, glabDescMax), "--yes"}, Dir: d.Dir}); err != nil {
		fmt.Fprintf(errw, "glab mr create failed (%v): link mode for this run\n", err)
		return 0, ""
	}
	return view()
}

// capBytes cuts s to at most n bytes on a rune boundary.
func capBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func writeBody(dir, body string) (string, error) {
	f, err := os.CreateTemp(dir, "agentbus-deliver-*.md")
	if err != nil {
		return "", err
	}
	if err := f.Chmod(0o600); err == nil {
		_, err = f.WriteString(body)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// pathEscape escapes each segment of a branch, keeping its slashes.
func pathEscape(s string) string {
	parts := strings.Split(s, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// linkPage is the forge's own page for a new request, built from origin
// (never fetched), each part escaped; "" when origin names no owner and
// repository (or no host, for GitLab).
func linkPage(f forge.Forge, base, branch string) string {
	if f.Owner == "" || f.Repo == "" || (f.Kind == forge.GitLab && f.Host == "") {
		return ""
	}
	repo := pathEscape(f.Owner) + "/" + url.PathEscape(f.Repo)
	switch f.Kind {
	case forge.GitHub:
		return "https://github.com/" + repo + "/compare/" + pathEscape(base) + "..." + pathEscape(branch) + "?expand=1"
	case forge.GitLab:
		return "https://" + f.Host + "/" + repo + "/-/merge_requests/new?merge_request%5Bsource_branch%5D=" +
			url.QueryEscape(branch) + "&merge_request%5Btarget_branch%5D=" + url.QueryEscape(base)
	case forge.Bitbucket:
		return "https://bitbucket.org/" + repo + "/pull-requests/new?source=" + url.QueryEscape(branch) + "&dest=" + url.QueryEscape(base)
	}
	return ""
}
