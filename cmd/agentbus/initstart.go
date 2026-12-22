package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/mission"
	"github.com/netbja/agent-bus-monitor/onboard"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// agentbus init [--existing] [--resume | --replace] and init wrap-up
// (onboarding §4.1, §4.4, step d2): the person's commands. Each refuses an
// agent caller, starts the architect when it is not running, and sends it
// one directive, human=yes and never typed=yes: agentbus composes its text
// (§4.1 step 7). init writes nothing else: no draft key, no file of the
// onboarding's branch (the architect's, §6.1).

// initHost is the part of the project's holder init uses: whether the
// architect runs (the strict look), and its start.
type initHost = termhost.SoleStarter

// initDeps are what init reads from the host (fakes in tests).
type initDeps struct {
	Repo     string
	Getenv   func(string) string
	Ancestor func(context.Context) (string, error) // nil: the process tree is not checked
	Host     func() (initHost, error)
	Roles    func() ([]string, error) // the roles manifest's roles
	Base     func() (string, error)   // the project's delivery base
	Terminal func() bool              // stdin is a terminal (--replace asks)
	In       io.Reader                // the answer to --replace's question
	// ACL is the broker's reviewer additions and drift at init's end
	// (acl-sync §2), as lines; nil: not checked.
	ACL func(ctx context.Context) []string
	// WayOut is how to end a holder that gives no answer (silentHolderHelp);
	// nil: not said.
	WayOut func(error) string
}

func liveInitDeps(project, repo string) initDeps {
	return initDeps{Repo: repo, Getenv: os.Getenv, Ancestor: agentcaller.Ancestor,
		Host: func() (initHost, error) { return holder.NewHost(project, holder.BuildID(), os.Getenv) },
		Roles: func() ([]string, error) {
			path, err := manifestPath(os.Environ())
			if err != nil {
				return nil, err
			}
			m, err := rolecfg.Load(path)
			if err != nil {
				return nil, err
			}
			return m.RoleNames(), nil
		},
		Base: func() (string, error) {
			b, _, err := forge.ProjectDeliveryBase(os.Getenv, project)
			return b, err
		},
		Terminal: stdinIsTerminal, In: os.Stdin, WayOut: wayOutOf(project),
		ACL: func(ctx context.Context) []string { return initACL(ctx, liveACLDeps(os.Getenv)) }}
}

// onboardArchitect is the role that runs an onboarding (§3: "archi").
const onboardArchitect = "architect"

// initGuard is step 1: the person's act, never an agent's (the guard of
// agentbus answer); "" for the person.
func initGuard(ctx context.Context, d initDeps, what string) string {
	return agentcaller.Refuse(ctx, d.Getenv, d.Ancestor, what, "agentbus init")
}

// initSetUp is step 2: the broker answers and holds the project's keys, and
// the roles manifest defines master and the architect.
func initSetUp(ctx context.Context, b *bus.Bus, d initDeps) error {
	p := b.Project()
	known, err := b.ProjectKnown(ctx)
	if err != nil {
		return fmt.Errorf("the broker does not answer (%v): agentbus setup installs it, agentbus start %s starts the project", err, p)
	}
	if !known {
		return fmt.Errorf("project %s has no key on this broker: set it up with agentbus setup, or start it with agentbus start %s", p, p)
	}
	roles, err := d.Roles()
	if err != nil {
		return fmt.Errorf("cannot read the roles manifest (%v): agentbus setup installs it", err)
	}
	for _, want := range []string{"master", onboardArchitect} {
		found := false
		for _, r := range roles {
			found = found || r == want
		}
		if !found {
			return fmt.Errorf("the roles manifest defines no %s role: agentbus setup installs the standard roles", want)
		}
	}
	return nil
}

// ensureArchitect is step 6: the architect started, as agentbus pop starts
// it, unless a live terminal of the holder already runs it. A holder that
// does not answer, or whose terminals cannot be read, leaves it unknown:
// refused, never read as "not running", which would start a second
// architect beside the running one (foureyes on d2). So is one silent
// holder among several (the strict look, dev-review D.6).
func ensureArchitect(ctx context.Context, d initDeps, project string, out io.Writer) error {
	h, err := d.Host()
	if err != nil {
		return fmt.Errorf("cannot start the %s: the project's holder: %w (agentbus start %s starts it)", onboardArchitect, err, project)
	}
	unknown := func(why string) error {
		return fmt.Errorf("cannot tell whether the %s runs (%s): agentbus agents shows it, agentbus start %s starts the holder", onboardArchitect, why, project)
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	look, err := h.Look(c)
	switch {
	case err != nil:
		return unknown("the project's holders: " + err.Error())
	case look.Answered == 0 && len(look.Silent) == 0:
		return unknown("no holder of the project answers")
	}
	if _, ok := look.Live(onboardArchitect); ok {
		return nil
	}
	t, err := termhost.StartSole(ctx, h, termhost.Spec{Project: project, Name: onboardArchitect})
	switch {
	case errors.Is(err, termhost.ErrRoleLive): // another started it meanwhile
		return nil
	case errors.Is(err, termhost.ErrHoldersUnknown):
		if d.WayOut != nil {
			return fmt.Errorf("%w\n%s", unknown(err.Error()), strings.TrimRight(d.WayOut(err), "\n"))
		}
		return unknown(err.Error())
	case err != nil:
		return fmt.Errorf("pop %s: %w (agentbus start %s starts the holder)", onboardArchitect, err, project)
	}
	fmt.Fprintln(out, popStarted(onboardArchitect, t.ID))
	return nil
}

// remoteOnboard reads whether origin holds branch onboard/<project>, with
// git ls-remote of that one ref: no fetch, no ref written (§4.1 step 4).
// mergequeue.RemoteTips lists every head but refuses an origin without the
// base, which a new project's may lack. It never prompts: it runs in a
// session of its own, with no controlling terminal, and see
// noninteractiveGit. has is false with no origin remote; err is a remote
// that cannot be read, or one it cannot read without a possible prompt.
func remoteOnboard(ctx context.Context, repo, project string) (has bool, err error) {
	g := mission.Git{Repo: repo}
	remotes, err := g.Run(ctx, "remote")
	if err != nil {
		return false, err
	}
	if !hasWord(remotes, "origin") {
		return false, nil
	}
	env, err := noninteractiveGit(ctx, g, os.Environ())
	if err != nil {
		return false, err
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, "git", "-c", "credential.helper=", "-c", "core.askPass=", "ls-remote", "--heads", "origin", "refs/heads/onboard/"+project)
	cmd.Dir = repo
	cmd.Env = env
	// Its own session: no controlling terminal, so nothing it runs (ssh,
	// or a wrapper of any name) can open /dev/tty to prompt
	// (reviewer-codex on d2 r4); stdin is nil and the askpass programs are
	// gone. The whole session is killed at the timeout.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	if err := cmd.Run(); err != nil {
		return false, fmt.Errorf("git ls-remote origin: %v: %s", err, strings.TrimSpace(e.String()))
	}
	return strings.TrimSpace(o.String()) != "", nil
}

// askpassVars are the programs git and ssh would show a prompt with.
var askpassVars = []string{"GIT_ASKPASS", "SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", "GIT_SSH_COMMAND", "GIT_TERMINAL_PROMPT"}

// noninteractiveGit is base made safe for a git command that must never
// prompt (reviewer-codex on d2): git's terminal prompt off, no askpass
// program, and ssh run as the person's own command (GIT_SSH_COMMAND, else
// core.sshCommand, else ssh) with -o BatchMode=yes right after the program,
// so it is ssh's first value (ssh keeps the first) and a BatchMode=no of
// theirs cannot win: a host key to confirm or a passphrase fails instead of
// asking. A command that cannot be proven to honour that is refused, so the
// caller skips the read: shell syntax (git runs the command through sh), a
// program that is not ssh (a wrapper may drop the option), or GIT_SSH alone
// (a program, no options).
func noninteractiveGit(ctx context.Context, g mission.Git, base []string) ([]string, error) {
	lookup := func(k string) string {
		for i := len(base) - 1; i >= 0; i-- {
			if name, v, ok := strings.Cut(base[i], "="); ok && name == k {
				return v
			}
		}
		return ""
	}
	ssh := strings.TrimSpace(lookup("GIT_SSH_COMMAND")) // blanks are unset (foureyes on d2 r5)
	if ssh == "" {
		out, err := g.Run(ctx, "config", "core.sshCommand")
		var ee *exec.ExitError
		if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 1) { // 1: not set
			return nil, err
		}
		ssh = strings.TrimSpace(out)
	}
	if ssh == "" && lookup("GIT_SSH") != "" {
		return nil, errors.New("GIT_SSH names a program that cannot be told not to prompt: origin not read")
	}
	if ssh == "" {
		ssh = "ssh"
	}
	if strings.ContainsAny(ssh, "\"'`$;&|<>(){}*?[]~#\\\n") {
		return nil, fmt.Errorf("the ssh command %q is shell syntax, which cannot be shown to stay non-interactive: origin not read", ssh)
	}
	words := strings.Fields(ssh)
	if path.Base(words[0]) != "ssh" {
		return nil, fmt.Errorf("the ssh command %q runs %s, not ssh, which may not honour BatchMode: origin not read", ssh, words[0])
	}
	ssh = strings.Join(append([]string{words[0], "-o", "BatchMode=yes"}, words[1:]...), " ")
	env := make([]string, 0, len(base)+3)
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(askpassVars, name) {
			env = append(env, kv)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "SSH_ASKPASS_REQUIRE=never", "GIT_SSH_COMMAND="+ssh), nil
}

func hasWord(s, w string) bool {
	for _, f := range strings.Fields(s) {
		if f == w {
			return true
		}
	}
	return false
}

// detectMode is step 5: existing when the base branch (local, else origin's
// as fetched) holds a commit with a file other than README*, LICENSE*,
// .gitignore and .gitattributes at the repository's root; greenfield
// otherwise, a base with no commit included. existing forces it.
func detectMode(ctx context.Context, repo, base string, existing bool) (string, error) {
	g := mission.Git{Repo: repo}
	ref := ""
	for _, r := range []string{"refs/heads/" + base, "refs/remotes/origin/" + base} {
		_, err := g.ResolveCommit(ctx, r)
		if errors.Is(err, mission.ErrUnknownCommit) {
			continue
		}
		if err != nil {
			return "", err // git failed: never read as greenfield
		}
		ref = r
		break
	}
	if existing {
		return onboard.ModeExisting, nil
	}
	if ref == "" {
		return onboard.ModeGreenfield, nil
	}
	names, err := g.Run(ctx, "log", "--format=", "--name-only", "--no-renames", ref)
	if err != nil {
		return "", err
	}
	for _, f := range strings.Split(names, "\n") {
		if f = strings.TrimSpace(f); f != "" && !scaffoldFile(f) {
			return onboard.ModeExisting, nil
		}
	}
	return onboard.ModeGreenfield, nil
}

// scaffoldFile is a file that does not make a repository existing.
func scaffoldFile(f string) bool {
	if path.Dir(f) != "." {
		return false
	}
	return strings.HasPrefix(f, "README") || strings.HasPrefix(f, "LICENSE") || f == ".gitignore" || f == ".gitattributes"
}

// runInitStart is agentbus init [--existing] [--resume | --replace] (§4.1).
func runInitStart(ctx context.Context, b *bus.Bus, d initDeps, args []string, out, errw io.Writer) int {
	args, existing := extractBool(args, "--existing")
	args, resume := extractBool(args, "--resume")
	args, replace := extractBool(args, "--replace")
	if len(args) != 0 || (resume && replace) {
		fmt.Fprintln(errw, initUsage)
		return 2
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(errw, "init: "+format+"\n", a...)
		return code
	}
	what := "starting an onboarding"
	switch {
	case resume:
		what = "resuming an onboarding"
	case replace:
		what = "replacing an onboarding's draft"
	}
	if why := initGuard(ctx, d, what); why != "" {
		return fail(2, "%s", why)
	}
	p := b.Project()
	if err := initSetUp(ctx, b, d); err != nil {
		return fail(1, "%v", err)
	}
	g := mission.Git{Repo: d.Repo}
	top, err := g.Run(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return fail(1, "not in the project's repository (%v): run agentbus init there", err)
	}
	top = strings.TrimSpace(top)
	var stdin io.Reader = strings.NewReader("")
	if d.In != nil {
		stdin = d.In
	}
	in := bufio.NewReader(stdin)             // one reader of stdin for every question of the run
	askDeliveryBase(ctx, b, d, top, in, out) // delivery-base-ui §5: before the base is read
	base, err := d.Base()
	if err != nil {
		return fail(1, "the project's delivery base: %v", err)
	}
	b.SetApprovalArchive(archivedReplies(p, projectArchive(b, d.Getenv)))
	f, err := readInitFacts(ctx, b, g)
	if err != nil {
		return fail(2, "%v", err)
	}
	onRemote, rerr := remoteOnboard(ctx, top, p)
	if rerr != nil {
		fmt.Fprintf(errw, "init: warning: cannot read origin (%v): only the local branches are known\n", rerr)
	}
	// Step 3: a loaded plan does not stop it.
	if pl := f.Plan; pl != nil {
		fmt.Fprintf(out, "active plan %s@%s: %d done, %d in hand, %d remaining\n", pl.Name, shortSHA(pl.Commit), pl.Done, pl.InHand, pl.Total-pl.Done-pl.InHand)
	}
	// Step 4: one onboarding, one draft.
	s := f.State
	wrapped := s != nil && s.Phase == onboard.PhaseWrapped
	onboarding := (s != nil && !wrapped) || (s == nil && onRemote)
	phase := "unknown (branch onboard/" + p + " on origin, not fetched)"
	if s != nil {
		phase = s.Phase
	}
	draft := ""
	if f.Draft != nil {
		draft = fmt.Sprintf("draft %s (ask %s)", f.Draft.Plan, f.Draft.Ask)
	}
	switch {
	case resume && s == nil && !onRemote:
		return fail(1, "no onboarding to resume (no branch onboard/%s): agentbus init starts one", p)
	case resume && wrapped:
		return fail(1, "the onboarding is wrapped: agentbus init starts its next cycle")
	case replace && !onboarding && f.Draft == nil:
		return fail(1, "nothing to replace: no onboarding under way and no draft; agentbus init starts one")
	case !resume && !replace && (onboarding || f.Draft != nil):
		var held []string
		if onboarding {
			held = append(held, "an onboarding, phase "+phase)
		}
		if draft != "" {
			held = append(held, draft)
		}
		return fail(1, "project %s already has %s: agentbus init --resume continues it, agentbus init --replace drops the draft and restarts the interview, agentbus init status shows it",
			p, strings.Join(held, " and "))
	}
	if replace && f.Draft != nil && d.Terminal() {
		fmt.Fprintf(out, "replace %s? [y/N] ", draft)
		line, _ := in.ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			return fail(1, "not replaced")
		}
	}
	// Step 5: the mode; a resumed or replaced onboarding keeps its own.
	mode := ""
	if (resume || replace) && s != nil && !existing {
		mode = s.Mode
	}
	if mode == "" {
		if mode, err = detectMode(ctx, top, base, existing); err != nil {
			return fail(2, "the mode: %v", err)
		}
	}
	fmt.Fprintf(out, "mode %s\n", mode)
	// Steps 6 and 7: the architect, and its one directive.
	if err := ensureArchitect(ctx, d, p, out); err != nil {
		return fail(1, "%v; nothing sent", err)
	}
	text := fmt.Sprintf("onboarding %s: mode %s, repo %s, base %s, branch onboard/%s", p, mode, top, base, p)
	if wrapped && !resume && !replace {
		text += fmt.Sprintf(", cycle %d", s.Cycle+1) // the next cycle, in the same file (§4.1 step 4)
	}
	if pl := f.Plan; pl != nil {
		text += fmt.Sprintf(", active plan %s@%s", pl.Name, shortSHA(pl.Commit))
	}
	text += "; follow the agent-bus-onboard skill"
	switch {
	case resume:
		text += ", resume from state.json"
	case replace:
		text += ", replace the draft"
	}
	id, err := b.HumanCmd(ctx, personActor(d.Getenv), onboardArchitect, text)
	if err != nil {
		return fail(1, "the directive to the architect: %v", err)
	}
	fmt.Fprintf(out, "sent the architect %s: %s\n", id, text)
	// Step 8.
	fmt.Fprintln(out, "the architect will ask you up to 3 rounds of questions in busmon (For you)")
	if d.ACL != nil {
		for _, l := range d.ACL(ctx) {
			fmt.Fprintln(out, l)
		}
	}
	return 0
}

// runInitWrapUp is agentbus init wrap-up (§4.4): the wrap-up directive sent
// again, after a passing grade: the onboarding at v0, graded or wrapped, and
// the newest verdict on grade:<project>-<loaded plan> an approve (step f
// holds it to every item).
func runInitWrapUp(ctx context.Context, b *bus.Bus, d initDeps, args []string, out, errw io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(errw, initUsage)
		return 2
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(errw, "init wrap-up: "+format+"\n", a...)
		return code
	}
	if why := initGuard(ctx, d, "an onboarding's wrap-up"); why != "" {
		return fail(2, "%s", why)
	}
	p := b.Project()
	if err := initSetUp(ctx, b, d); err != nil {
		return fail(1, "%v", err)
	}
	b.SetApprovalArchive(archivedReplies(p, projectArchive(b, d.Getenv)))
	f, err := readInitFacts(ctx, b, mission.Git{Repo: d.Repo})
	if err != nil {
		return fail(2, "%v", err)
	}
	// The grade's subject is derived from the live plan, never read from
	// state.json, which the architect writes (reviewer-codex on d2).
	if f.State == nil {
		return fail(1, "no onboarding (no branch onboard/%s): agentbus init starts one", p)
	}
	switch f.State.Phase {
	case onboard.PhaseV0, onboard.PhaseGraded, onboard.PhaseWrapped: // v0: the grade passed while the architect was down (§4.4)
	default:
		return fail(1, "the onboarding is at phase %s: the wrap-up follows a passing grade of the loaded plan", f.State.Phase)
	}
	if f.Plan == nil {
		return fail(1, "no plan loaded: the wrap-up follows a passing grade of the loaded plan")
	}
	subject := onboard.GradeSubject(p, f.Plan.Name) // §4.3
	vs, err := b.Verdicts(ctx, subject)
	if err != nil {
		return fail(2, "verdicts: %v", err)
	}
	vs = bus.Conclusive(vs) // an inconclusive grades nothing (verdict-inconclusive §3)
	if len(vs) == 0 {
		return fail(1, "no verdict on %s: the wrap-up follows a passing grade", subject)
	}
	grade := vs[len(vs)-1]
	// onboard.Grade, every item (§11.1): an approve alone is not a pass.
	g, err := initGradeOf(ctx, b, mission.Git{Repo: d.Repo}, f.Plan.Name, grade)
	switch {
	case errors.Is(err, errGradeNoHead):
		return fail(1, "the grade's verdict %s on %s: %v; the wrap-up follows a passing grade", grade.ID, subject, err)
	case err != nil:
		return fail(2, "%v", err)
	case !g.Pass:
		return fail(1, "the grade %s on %s does not pass (%s): the wrap-up follows a passing grade", grade.ID, subject, notPassing(g))
	}
	if err := ensureArchitect(ctx, d, p, out); err != nil {
		return fail(1, "%v; nothing sent", err)
	}
	text := fmt.Sprintf("onboarding %s: wrap-up, grade %s; follow the agent-bus-onboard skill", p, grade.ID)
	id, err := b.HumanCmd(ctx, personActor(d.Getenv), onboardArchitect, text)
	if err != nil {
		return fail(1, "the directive to the architect: %v", err)
	}
	fmt.Fprintf(out, "sent the architect %s: %s\n", id, text)
	return 0
}
