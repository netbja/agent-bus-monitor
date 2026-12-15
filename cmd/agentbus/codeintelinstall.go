package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/codeintel"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// agentbus code-intel install (code-intel §10, step 3): the person's, per
// host, at a terminal. It shows each pinned binary (version, source,
// checksum) and the directory, then installs only on a typed yes; a
// mismatch installs nothing. From an agent (step 3b) it is an ask in busmon
// that names the same, and the agent's next run installs on the person's
// yes, proven by busmon's key under the broker ACL (bus.InstallAnswer).
// code-intel pins shows each binary's state; --changed is the line agentbus
// update prints when the pins moved.

type codeIntelInstallDeps struct {
	Getenv   func(string) string
	Ancestor func(context.Context) (string, error)
	IsTTY    func() bool
	In       io.Reader
	Pins     func() (codeintel.Pins, error)
	Platform string // GOOS/GOARCH
	Environ  []string
	Go       func(ctx context.Context, argv, env []string) ([]byte, error)
	// Host names this machine in the ask and its question id; Asker opens
	// the agent's project on the broker (step 3b).
	Host  func() (string, error)
	Asker func(ctx context.Context, project string) (installAsker, func(), error)
}

// installAsker is what an agent's install reads and writes on the broker.
type installAsker interface {
	InstallProvable(ctx context.Context) error
	InstallAnswer(ctx context.Context, agent, qid string) (string, string, error)
	Ask(ctx context.Context, def bus.AskDef, replaces string) (string, string, error)
}

func realCodeIntelInstallDeps() codeIntelInstallDeps {
	return codeIntelInstallDeps{Getenv: os.Getenv, Ancestor: agentcaller.Ancestor, IsTTY: stdinIsTerminal, In: os.Stdin,
		Pins: codeintel.LoadPins, Platform: runtime.GOOS + "/" + runtime.GOARCH, Environ: os.Environ(),
		Go: func(ctx context.Context, argv, env []string) ([]byte, error) {
			c := exec.CommandContext(ctx, argv[0], argv[1:]...)
			c.Env = env
			return c.CombinedOutput()
		},
		Host: os.Hostname,
		Asker: func(ctx context.Context, project string) (installAsker, func(), error) {
			r, err := bus.ConnectContext(ctx, "")
			if err != nil {
				return nil, nil, err
			}
			b, err := bus.Open(r, project)
			if err != nil {
				r.Close()
				return nil, nil, err
			}
			return b, func() { r.Close() }, nil
		}}
}

func (d codeIntelInstallDeps) install() (*codeintel.Install, error) {
	p, err := d.Pins()
	if err != nil {
		return nil, err
	}
	return &codeintel.Install{Pins: p, Dir: p.BinDir(d.Getenv), Platform: d.Platform, Environ: d.Environ, Go: d.Go}, nil
}

const codeIntelInstallUsage = "usage: agentbus code-intel install"

func runCodeIntelInstall(ctx context.Context, d codeIntelInstallDeps, args []string, out, errw io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(errw, codeIntelInstallUsage)
		return 2
	}
	if why := agentcaller.Refuse(ctx, d.Getenv, d.Ancestor, "installing code-intel's binaries", "agentbus code-intel install"); why != "" {
		return agentCodeIntelInstall(ctx, d, out, errw)
	}
	if d.IsTTY == nil || !d.IsTTY() {
		fmt.Fprintln(errw, "code-intel install: it asks for a typed yes: run agentbus code-intel install in your terminal")
		return 1
	}
	in, err := d.install()
	if err != nil {
		fmt.Fprintln(errw, "code-intel install: "+err.Error())
		return 1
	}
	if in.Dir == "" {
		fmt.Fprintln(errw, "code-intel install: no HOME: there is nowhere to install them")
		return 1
	}
	todo := 0
	fmt.Fprintf(out, "code-intel binaries (pins %s, %s), into %s:\n", in.Pins.Version, in.Platform, in.Dir)
	for i, s := range in.Check() {
		b := in.Pins.Binaries[i]
		fmt.Fprintf(out, "  %s %s  go install %s@%s (toolchain %s)  sha256 %s  [%s]\n", b.Name, b.Tag, b.Module, b.Tag, in.Pins.Toolchain, cmpDash(b.SHA256[in.Platform]), s.State)
		if s.State != codeintel.PinOK {
			todo++
		}
	}
	if todo == 0 {
		fmt.Fprintln(out, "all installed with their pinned checksums: nothing to do")
		return 0
	}
	fmt.Fprintf(out, "Type yes to build and install %d binaries (each kept only if its checksum is the pin): ", todo)
	answer, _ := bufio.NewReader(d.In).ReadString('\n')
	if answer != "yes\n" && answer != "yes" {
		fmt.Fprintln(out, "\nnothing installed")
		return 1
	}
	if err := in.Run(ctx); err != nil {
		fmt.Fprintln(errw, "code-intel install: "+err.Error())
		return 1
	}
	fmt.Fprintln(out, "installed into "+in.Dir+"; the relay runs them from there by full path")
	return 0
}

func cmpDash(s string) string {
	if s == "" {
		return "(no pin for this platform)"
	}
	return s
}

// runCodeIntelPins is code-intel pins [--changed]: anyone's, read-only.
func runCodeIntelPins(d codeIntelInstallDeps, args []string, out, errw io.Writer) int {
	changed := len(args) == 1 && args[0] == "--changed"
	if len(args) > 1 || len(args) == 1 && !changed {
		fmt.Fprintln(errw, "usage: agentbus code-intel pins [--changed]")
		return 2
	}
	in, err := d.install()
	if err != nil {
		fmt.Fprintln(errw, "code-intel pins: "+err.Error())
		return 1
	}
	if changed {
		if codeintel.Changed(in.Pins, d.Getenv, d.Platform) {
			fmt.Fprintln(out, "code-intel pins changed: run agentbus code-intel install")
		}
		return 0
	}
	for _, l := range pinLines(in) {
		fmt.Fprintln(out, l)
	}
	return 0
}

// pinLines are each pinned binary's state, as code-intel pins and roles
// doctor show it.
func pinLines(in *codeintel.Install) []string {
	var lines []string
	for _, s := range in.Check() {
		mark := "✓"
		if s.State != codeintel.PinOK {
			mark = "✗"
		}
		l := fmt.Sprintf("%s %s %s %s", mark, s.Name, s.Tag, s.State)
		switch {
		case s.State == codeintel.PinOK:
			l += " " + s.Path
		case s.State == codeintel.PinMissing:
			l += ": run agentbus code-intel install"
		default:
			l += ": " + s.Why + "; run agentbus code-intel install"
		}
		lines = append(lines, l)
	}
	return lines
}

// codeIntelSummary is what roles doctor's code-intel section found, for its
// conclusion: off for the project, roles without it by the person's choice
// (optional), and errors (a role that does not resolve, a binary missing or
// wrong while code-intel is on).
type codeIntelSummary struct {
	Off      bool
	Optional int
	Errors   int
}

// doctorCodeIntelLines are roles doctor's code-intel section (§8): per role
// of the manifest, whether its launch in project declares the relay, or
// why not (only only's, when set: roles doctor --agent); then each pinned
// binary's state on platform. roles-doctor-readable: a role left out of
// code_intel.roles is optional (–), never an error (✗); one listed there
// whose client the relay does not serve is an error; with code_intel.enabled off for project the section is
// one line, and the binaries are what it will need once on.
func doctorCodeIntelLines(m *rolecfg.Manifest, getenv func(string) string, project, platform, only string) ([]string, codeIntelSummary) {
	var sum codeIntelSummary
	listed := rolecfg.CodeIntelRoles(getenv, project)
	sum.Off = len(listed) == 0
	head := "code-intel (" + project + "):"
	if sum.Off {
		head = "code-intel (" + project + "): off, optional (code_intel.enabled is off for " + project + ")"
	}
	lines := []string{head}
	var roles []string
	for _, role := range m.RoleNames() {
		if only == "" || role == only {
			roles = append(roles, role)
		}
	}
	w := 0
	for _, r := range roles {
		w = max(w, utf8.RuneCountInString(r))
	}
	row := func(role, text string) string {
		return "  " + role + strings.Repeat(" ", w-utf8.RuneCountInString(role)+2) + text
	}
	for _, role := range roles {
		p, err := m.Resolve(role)
		if err != nil {
			lines = append(lines, row(role, fmt.Sprintf("✗ %v", err)))
			sum.Errors++
			continue
		}
		if sum.Off {
			continue // the head says it for every role
		}
		if on, why := rolecfg.CodeIntelActive(getenv, p.Client, project, role); on {
			lines = append(lines, row(role, "✓ active ("+p.Client+")"))
		} else if slices.Contains(listed, role) {
			// The person put it in code_intel.roles, its client is not
			// served: a misconfiguration, never optional (r2).
			lines = append(lines, row(role, "✗ "+why))
			sum.Errors++
		} else {
			if strings.HasSuffix(why, ")") { // "client x not supported (Claude Code and Codex only)"
				why = strings.TrimSuffix(why, ")") + "; optional)"
			} else {
				why += " (optional)"
			}
			lines = append(lines, row(role, "– "+why))
			sum.Optional++
		}
	}
	pins, err := codeintel.LoadPins()
	if err != nil {
		sum.Errors++
		return append(lines, "  ✗ pins: "+err.Error()), sum
	}
	in := &codeintel.Install{Pins: pins, Dir: pins.BinDir(getenv), Platform: platform}
	if !sum.Off {
		for _, l := range pinLines(in) {
			if strings.HasPrefix(l, "✗") {
				sum.Errors++
			}
			lines = append(lines, "  "+l)
		}
		return lines, sum
	}
	for _, st := range in.Check() { // off: what it will need, never an error now
		l := fmt.Sprintf("– %s %s %s", st.Name, st.Tag, st.State)
		switch {
		case st.State == codeintel.PinOK:
			l = fmt.Sprintf("✓ %s %s %s %s", st.Name, st.Tag, st.State, st.Path)
		case st.State == codeintel.PinMissing:
			l += " (needed once code-intel is on: agentbus code-intel install)"
		default:
			l += ": " + st.Why + " (needed once code-intel is on: agentbus code-intel install)"
		}
		lines = append(lines, "  "+l)
	}
	return lines, sum
}

// installIdentity is the agent asking and its project: the registered agent
// among this process's ancestors ("<project>/<agent>", verified by its pid),
// else AGENT_BUS_AGENT and AGENT_BUS_PROJECT.
func installIdentity(ctx context.Context, d codeIntelInstallDeps) (agent, project string, err error) {
	if d.Ancestor != nil {
		a, err := d.Ancestor(ctx)
		if err != nil && !errors.Is(err, agentcaller.ErrNoAncestry) {
			return "", "", err
		}
		if p, n, ok := strings.Cut(a, "/"); ok && bus.ValidName(p) && bus.ValidName(n) {
			return n, p, nil
		}
		if a != "" && bus.ValidName(a) {
			agent = a
		}
	}
	if agent == "" {
		agent = d.Getenv("AGENT_BUS_AGENT")
	}
	project = d.Getenv("AGENT_BUS_PROJECT")
	if !bus.ValidName(agent) || !bus.ValidName(project) {
		return "", "", fmt.Errorf("cannot tell which agent and project ask (agent %q, project %q)", agent, project)
	}
	return agent, project, nil
}

// agentCodeIntelInstall is step 3b: an agent's run asks the person in
// busmon, then installs on the person's proven yes, at a later run. Nothing
// to install: nothing asked. With the broker ACL off, no yes can be proven:
// refused. A No stands until the pins change (the person installs from
// their own shell). Exit 0 only once installed, or with nothing to do.
func agentCodeIntelInstall(ctx context.Context, d codeIntelInstallDeps, out, errw io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(errw, "code-intel install: "+err.Error())
		return 1
	}
	in, err := d.install()
	if err != nil {
		return fail(err)
	}
	if in.Dir == "" {
		return fail(errors.New("no HOME: there is nowhere to install them"))
	}
	var lines []string
	todo := 0
	for i, s := range in.Check() {
		b := in.Pins.Binaries[i]
		lines = append(lines, fmt.Sprintf("%s %s: go install %s@%s (toolchain %s), sha256 %s [%s]", b.Name, b.Tag, b.Module, b.Tag, in.Pins.Toolchain, cmpDash(b.SHA256[in.Platform]), s.State))
		if s.State != codeintel.PinOK {
			todo++
		}
	}
	if todo == 0 {
		fmt.Fprintln(out, "code-intel binaries all installed with their pinned checksums: nothing to ask")
		return 0
	}
	agent, project, err := installIdentity(ctx, d)
	if err != nil {
		return fail(err)
	}
	host, err := d.Host()
	if err != nil || strings.TrimSpace(host) == "" {
		return fail(fmt.Errorf("cannot name this host: %v", err))
	}
	a, done, err := d.Asker(ctx, project)
	if err != nil {
		return fail(err)
	}
	defer done()
	if err := a.InstallProvable(ctx); err != nil {
		return fail(err)
	}
	qid := bus.InstallQID(project, host, in.Digest())
	id, state, err := a.InstallAnswer(ctx, agent, qid)
	if err != nil {
		return fail(err)
	}
	switch state {
	case bus.InstallApproved:
		fmt.Fprintf(out, "the person said yes in busmon (ask %s): installing %d binaries into %s\n", id, todo, in.Dir)
		if err := in.Run(ctx); err != nil {
			return fail(err)
		}
		fmt.Fprintln(out, "installed into "+in.Dir+"; the relay runs them from there by full path")
		return 0
	case bus.InstallRefused:
		fmt.Fprintf(out, "the person answered No to ask %s: nothing installed; it stands until the pins change (the person can run agentbus code-intel install in their own shell)\n", id)
		return 1
	case bus.InstallOpen:
		fmt.Fprintf(out, "ask %s waits for the person's answer in busmon: nothing installed yet; run agentbus code-intel install again after it\n", id)
		return 1
	}
	id, _, err = a.Ask(ctx, bus.InstallAskDef(agent, host, in.Platform, in.Dir, qid, lines), "")
	if err != nil {
		return fail(fmt.Errorf("the install ask: %w", err))
	}
	fmt.Fprintf(out, "asked the person in busmon (ask %s) to install %d binaries on %s: nothing installed yet; run agentbus code-intel install again after their answer\n", id, todo, host)
	return 1
}
