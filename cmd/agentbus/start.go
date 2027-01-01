package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/projlist"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/setup"
	"github.com/netbja/agent-bus-monitor/trust"
)

// startDeps is what agentbus start touches, injected: a test runs no up,
// reads no bus and writes only its own temporary files.
type startDeps struct {
	Env      func(string) string
	URLGiven bool // --url was given: refused, as by up
	Manifest func() (*rolecfg.Manifest, error)
	Up       func(args []string) int // up's own code path
	// Life makes this machine the project's, or refuses, before start's own
	// writes (project-admin §2.1); nil in a test that is not about it.
	Life     func(project string) error
	Live     func(project string) (map[string]relaunch.Life, error)
	Repo     func() (string, error) // the checkout bootstrap writes templates from
	TTY      func() io.ReadWriter   // the person's terminal; nil when there is none
	Look     func(exe string) (string, error)
	Out, Err io.Writer

	Trusted func(client, dir string) bool // nil: no trust line
	// ManifestPath is the roles.toml path a new template's tabs name, as
	// bootstrap writes it (start --save).
	ManifestPath func() (string, error)
	// Ancestor is the registered agent among this process's ancestors
	// (agentcaller.Ancestor): a non-interactive start refuses one; nil
	// checks AGENT_BUS_AGENT alone.
	Ancestor func(context.Context) (string, error)
	// Console gives the person's terminal to busmon on the project once the
	// team runs (herdr exit §4.6: busmon and attach are the console); its
	// exit status is start's.
	Console func(project string, tty io.ReadWriter) int
}

// realStartDeps runs up's own code path, reads the manifest as the role
// scripts do, and reads liveness from the project's bus.
func realStartDeps(stdout, stderr io.Writer) startDeps {
	return startDeps{
		Env: os.Getenv,
		Manifest: func() (*rolecfg.Manifest, error) {
			path, err := manifestPath(os.Environ())
			if err != nil {
				return nil, err
			}
			return rolecfg.Load(path)
		},
		Life: func(project string) error { return lifeUp(project, startBroker(stdout, stderr), startNative(stdout), stdout) },
		Up:   func(args []string) int { return runUp(args, realUpDeps(stdout, stderr), stdout, stderr) },
		Repo: func() (string, error) { return repoDir(os.Getenv) },
		TTY: func() io.ReadWriter {
			if t := setup.OpenTTY(); t != nil {
				return t
			}
			return nil
		},
		Look:         realUpDeps(stdout, stderr).LookPath,
		ManifestPath: func() (string, error) { return manifestPath(os.Environ()) },
		Ancestor:     agentcaller.Ancestor,
		Console:      runConsole,
		Trusted:      trust.Reader(os.Getenv),
		Live: func(project string) (map[string]relaunch.Life, error) {
			client, err := bus.Connect("")
			if err != nil {
				return nil, err
			}
			defer client.Close()
			b, err := bus.Open(client, project)
			if err != nil {
				return nil, err
			}
			snaps, err := b.Agents(context.Background())
			if err != nil {
				return nil, err
			}
			out := map[string]relaunch.Life{}
			for name, s := range snaps {
				out[name] = relaunch.SnapLife(s, true, dispatch.ProcStart)
			}
			return out, nil
		},
		Out: stdout, Err: stderr,
	}
}

// runConsole runs busmon on project in the person's terminal, for the
// whole of its run.
func runConsole(project string, tty io.ReadWriter) int {
	f, ok := tty.(*os.File)
	if !ok {
		return 1
	}
	bin, err := exec.LookPath("busmon")
	if err != nil {
		fmt.Fprintf(f, "agentbus start: busmon is not on PATH: run it yourself: busmon --project %s\n", project)
		return 1
	}
	cmd := exec.Command(bin, "--project", project)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = f, f, f
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		return 1
	}
	return 0
}

const startUsage = "usage: agentbus start [<path>] [--yes] [--dry-run] [--name <project>] [--as <name>] [--roles <role[:profile],...>]\n" +
	"       agentbus start <project> --folder <dir> --auto on|off [--as <name>] [--roles <role[:profile],...>] --save"

// runStart is agentbus start (agentbus-start spec): deduce, show, let the
// person change, write the one or two things up cannot deduce, then run up's
// own code path, so every rule of up holds unchanged.
func runStart(args []string, d startDeps) int {
	if d.URLGiven {
		fmt.Fprintln(d.Err, "agentbus start"+upTakesNoURL)
		return 2
	}
	args, yes := extractBool(args, "--yes")
	args, dryRun := extractBool(args, "--dry-run")
	args, name := extractFlag(args, "--name")
	args, as := extractFlag(args, "--as")
	args, roles := extractFlag(args, "--roles")
	args, save := extractBool(args, "--save")
	args, folder := extractFlag(args, "--folder")
	args, autoFlag := extractFlag(args, "--auto")
	if len(args) > 1 || (len(args) == 1 && strings.HasPrefix(args[0], "-")) || (save && len(args) != 1) {
		fmt.Fprintln(d.Err, startUsage)
		return 2
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(d.Err, "agentbus start: "+format+"\n", a...)
		return 1
	}
	path := "."
	if len(args) == 1 {
		path = args[0]
	}
	// --save (onboarding-hardening §3.1): the template written, nothing
	// started. The project is its argument, the folder --folder, and the
	// person's auto answer --auto; busmon then runs agentbus up itself.
	auto := false
	switch {
	case save && name != "":
		return fail("--save names the project as its argument, not with --name")
	case save && folder == "":
		return fail("--save needs --folder <dir>, the project's folder")
	case save && autoFlag != "on" && autoFlag != "off":
		return fail("--save needs --auto on or off: whether each role launches in the mode roles.toml gives it in this folder")
	case !save && (folder != "" || autoFlag != ""):
		return fail("--folder and --auto go with --save")
	case save:
		if st, err := os.Stat(folder); err != nil || !st.IsDir() {
			return fail("--folder: %s is not an existing directory", folder)
		}
		name, path, auto = args[0], folder, autoFlag == "on"
	}
	// No agent may start a project without the person's own terminal
	// (security N1): an agent has none to answer the interactive screen.
	if yes || save {
		if why := agentcaller.Refuse(context.Background(), d.Env, d.Ancestor, "a non-interactive agentbus start (--yes, --save)", "agentbus start"); why != "" {
			return fail("%s", why)
		}
	}
	m, err := d.Manifest()
	if err != nil {
		return fail("role manifest: %v", err)
	}
	p, err := deduceStart(path, d.Env, m)
	if err != nil {
		return fail("%v", err)
	}

	// The flags pre-answer the assistant, checked by the same rules.
	chosenTeam := false
	if name != "" {
		if err := p.setProject(name, "--name", d.Env, m); err != nil {
			return fail("--name: %v", err)
		}
	}
	if as != "" {
		if !bus.ValidName(as) {
			return fail("--as: %q is not a name: a lowercase letter, then lowercase letters, digits, - or _, up to 32", as)
		}
		p.Name, p.NameWhy, p.NameAsk = as, "--as", ""
	}
	if roles != "" {
		team, err := m.ParseTeam(roles)
		if err != nil {
			return fail("--roles: %v", err)
		}
		p.Team, p.TeamWhy, chosenTeam = team, "--roles", true
	}
	for _, n := range p.Notes {
		fmt.Fprintln(d.Out, n)
	}
	// The person's terminal is opened once: the assistant's handle is the
	// one busmon gets, and whoever ends with it closes it (foureyes).
	var tty io.ReadWriter
	handed := false
	defer func() {
		if c, ok := tty.(io.Closer); ok && !handed {
			c.Close()
		}
	}()
	if !yes && !save {
		if d.TTY != nil {
			tty = d.TTY()
		}
		if tty == nil {
			p.print(d.Out, m)
			fmt.Fprintln(d.Out, "\nNo terminal to ask on: run agentbus start again with --yes to take these values, or with --name, --as and --roles to change them.")
			return 2
		}
		a := &asker{in: bufio.NewReader(tty), out: tty, m: m, env: d.Env, look: d.Look}
		if a.look == nil {
			a.look = func(exe string) (string, error) { return exe, nil }
		}
		if p.Existing {
			a.live, _ = d.Live(p.Project) // unknown leaves the running line out
			// An open project, unchanged by a flag: the short screen
			// (start-busmon-pane).
			a.short = name == "" && as == "" && roles == ""
		}
		if err := a.run(&p); err != nil {
			fmt.Fprintln(d.Out, "nothing written")
			return 0
		}
		chosenTeam = chosenTeam || a.chosenTeam
	}
	switch {
	case p.ProjectAsk != "":
		return fail("%s: give the project's name with --name", p.ProjectAsk)
	case p.NameAsk != "":
		return fail("%s: give yours with --as", p.NameAsk)
	case p.TeamAsk != "" && roles == "":
		return fail("%s: give the team with --roles", p.TeamAsk)
	case !hasMaster(p.Team): // after the assistant, which can add it (reviewer-codex)
		return fail("master cannot be removed: it is the escalation target and the pilot")
	}

	// A team change on an existing project: its template must be the one
	// bootstrap wrote (a rewrite would erase a hand edit), and no live agent
	// may lose its tab or change its client (up's relaunch never closes one).
	// The template as written decides: a stale profile or a removed role's
	// tab is a change to write, even when the chosen team reads the same
	// once normalised (reviewer-codex).
	var onDisk []rolecfg.TeamRole
	if p.Existing {
		if onDisk, err = rawTeam(p.Template); err != nil {
			return fail("%v", err)
		}
	}
	change := p.Existing && teamKey(p.Team) != teamKey(onDisk)
	if change {
		if err := checkTeamChange(d, m, p); err != nil {
			return fail("%v", err)
		}
	}
	complete := teamKey(p.Team) == teamKey(completeTeam(m))
	if save {
		if err := checkClientsHere(d, m, p.Team); err != nil {
			return fail("%v", err)
		}
	}
	if dryRun {
		p.print(d.Out, m)
		fmt.Fprintln(d.Out, "\n--dry-run: nothing written, nothing started.")
		return 0
	}
	if save {
		if err := saveTemplate(d, m, p, auto); err != nil {
			return fail("%v", err)
		}
		fmt.Fprintf(d.Out, "saved %s: nothing started; start it with agentbus up %s\n", p.Template, p.Project)
		return 0
	}

	if d.Life != nil {
		if err := d.Life(p.Project); err != nil {
			return fail("%v", err)
		}
	}
	// start's own writes: the name when none is recorded, the default team
	// when the person chose one.
	cfg := config.Path(d.Env)
	if !p.NameRecorded && p.Name != "" && cfg != "" {
		if err := config.Set(cfg, "identity.as", p.Name); err != nil {
			return fail("recording your name in %s: %v", cfg, err)
		}
		fmt.Fprintf(d.Out, "recorded your name (%s) in %s\n", p.Name, cfg)
	}
	if chosenTeam && cfg != "" {
		if complete {
			err = config.Unset(cfg, "start.team")
		} else {
			err = config.Set(cfg, "start.team", teamSpec(p.Team))
		}
		if err != nil {
			return fail("writing start.team in %s: %v", cfg, err)
		}
	}

	upArgs := []string{p.Project, p.Folder, "--as", p.Name}
	switch {
	case change:
		upArgs = append(upArgs, "new", "--roles", teamSpec(p.Team))
	case !p.Existing && !complete:
		upArgs = append(upArgs, "--roles", teamSpec(p.Team))
	}
	if code := d.Up(upArgs); code != 0 {
		return code
	}
	if !p.Existing { // a new template: the base offered, never asked (delivery-base-ui §5)
		if line := startBaseLine(context.Background(), d.Env, p.Project, p.Folder); line != "" {
			fmt.Fprintln(d.Out, line)
		}
	}
	if d.Console == nil {
		return 0
	}
	if tty == nil && d.TTY != nil {
		tty = d.TTY()
	}
	if tty == nil { // no terminal: up said how to open busmon
		return 0
	}
	fmt.Fprintf(d.Out, "the team runs on the holder; busmon opens now (attach to an agent with agentbus attach <agent>)\n")
	handed = true
	defer func() {
		if c, ok := tty.(io.Closer); ok {
			c.Close()
		}
	}()
	return d.Console(p.Project, tty)
}

// setProject takes a name the person gave: valid, and never another folder's
// project; nothing changes on a refusal (foureyes). An existing project of
// this folder brings its template's team (reviewer-codex).
func (p *startPlan) setProject(name, why string, env func(string) string, m *rolecfg.Manifest) error {
	if !bus.ValidName(name) {
		return fmt.Errorf("%q is not a project name: a lowercase letter, then lowercase letters, digits, - or _, up to 32", name)
	}
	rows, _ := projlist.Templates(rolecfg.ProjectsDir(env))
	existing := false
	for _, r := range rows {
		if r.Name != name {
			continue
		}
		if dir, ok := canonDir(expandHome(r.WorkingDir, env("HOME"))); !ok || dir != p.Folder {
			return fmt.Errorf("%s is the project of %s: choose another name", name, r.WorkingDir)
		}
		existing = true
	}
	template := filepath.Join(rolecfg.ProjectsDir(env), name+".toml")
	if existing {
		team, stale, err := templateTeam(template, m)
		if err != nil {
			return err
		}
		p.Team, p.TeamWhy, p.TeamAsk = team, "its template", ""
		if len(stale) > 0 {
			p.TeamAsk = strings.Join(stale, ", ") + ": no longer allowed by roles.toml"
		}
	}
	p.Project, p.ProjectWhy, p.ProjectAsk, p.Existing, p.Template = name, why, "", existing, template
	return nil
}

// hasMaster: a team must hold master, the escalation target and the pilot.
func hasMaster(team []rolecfg.TeamRole) bool {
	return slices.ContainsFunc(team, func(r rolecfg.TeamRole) bool { return r.Role == "master" })
}

// checkTeamChange refuses a team change on a template edited by hand, and
// one that drops or moves a live agent.
func checkTeamChange(d startDeps, m *rolecfg.Manifest, p startPlan) error {
	data, err := os.ReadFile(p.Template)
	if err != nil {
		return err
	}
	repo, err := d.Repo()
	if err != nil {
		return err
	}
	var tpl upTemplate
	if _, err := toml.Decode(string(data), &tpl); err != nil {
		return fmt.Errorf("reading %s: %v", p.Template, err)
	}
	if string(data) != regenerate(m, p, tpl, repo) {
		return fmt.Errorf("%s was edited by hand: change its tabs there, or move it aside to let start write it", p.Template)
	}
	live, err := d.Live(p.Project)
	if err != nil {
		return fmt.Errorf("cannot tell which agents of %s are live (%v): nothing changed", p.Project, err)
	}
	onDisk, err := rawTeam(p.Template) // every agent tab, a removed role's too
	if err != nil {
		return err
	}
	for _, old := range onDisk {
		i := slices.IndexFunc(p.Team, func(r rolecfg.TeamRole) bool { return r.Role == old.Role })
		state, known := live[old.Role]
		if !known || state == relaunch.LifeDead || (i >= 0 && p.Team[i].Profile == old.Profile) {
			continue
		}
		why := "is live"
		if state != relaunch.LifeAlive { // relaunch.SnapLife proves nothing off Linux (foureyes)
			why = "may still run (its process cannot be checked)"
		}
		return fmt.Errorf("%s %s: run agentbus retire %s first (up never closes a running agent's tab)", old.Role, why, old.Role)
	}
	return nil
}

// checkClientsHere refuses a team role whose client is confirmed missing
// on this machine, as the screen does (an unknown lookup passes, as up
// counts it).
func checkClientsHere(d startDeps, m *rolecfg.Manifest, team []rolecfg.TeamRole) error {
	if d.Look == nil {
		return nil
	}
	for _, r := range team {
		prof, err := m.ResolveWith(r.Role, r.Profile)
		if err != nil {
			return err
		}
		exe := rolecfg.ClientExecutable(prof)
		if _, err := d.Look(exe); err != nil && !isUnknownCLI(err) {
			return fmt.Errorf("%s's client %s is not installed here%s: choose another profile for it, or install it", r.Role, exe, installHint(exe))
		}
	}
	return nil
}

// saveTemplate writes the project's template for start --save: a new one
// as bootstrap writes it under up (no dispatch or missions tab: services
// run them), an existing one regenerated with the new team, and both with
// the [start] answer. An existing template must be the one bootstrap wrote,
// checked under the projects dir's lock that every template writer takes;
// its [delivery] base is kept.
func saveTemplate(d startDeps, m *rolecfg.Manifest, p startPlan, auto bool) error {
	repo, err := d.Repo()
	if err != nil {
		return err
	}
	start := rolecfg.StartTable{Auto: &auto}
	if !p.Existing {
		return newTemplate(d, m, p, start, false)
	}
	return rolecfg.WriteTemplate(p.Template, func(rolecfg.TemplateKept) (string, error) {
		data, err := os.ReadFile(p.Template)
		if err != nil {
			return "", err
		}
		var tpl upTemplate
		if _, err := toml.Decode(string(data), &tpl); err != nil {
			return "", fmt.Errorf("reading %s: %v", p.Template, err)
		}
		if string(data) != regenerate(m, p, tpl, repo) {
			return "", fmt.Errorf("%s was edited by hand: change it there, or move it aside to let start write it", p.Template)
		}
		return regenerateWith(m, p, tpl, repo, p.Team, start), nil
	})
}

// templateSources is what a new template names: the checkout and its roles.toml.
func (d startDeps) templateSources() (repo, manifest string, err error) {
	if repo, err = d.Repo(); err != nil {
		return "", "", err
	}
	if d.ManifestPath == nil {
		return "", "", errors.New("no roles.toml path to write the template's tabs with")
	}
	manifest, err = d.ManifestPath()
	return repo, manifest, err
}

// newTemplate writes the template of a project that has none (start --save,
// create). fresh: never over a file that came since the caller looked.
func newTemplate(d startDeps, m *rolecfg.Manifest, p startPlan, start rolecfg.StartTable, fresh bool) error {
	repo, manifest, err := d.templateSources()
	if err != nil {
		return err
	}
	render := func(k rolecfg.TemplateKept) (string, error) {
		return rolecfg.TemplateStart(m, manifest, p.Project, p.Folder, filepath.Join(repo, "scripts"), repo, p.Name, k.Base, false, false, p.Team, start), nil
	}
	if !fresh {
		return rolecfg.WriteTemplate(p.Template, render)
	}
	err = rolecfg.CreateTemplate(p.Template, func() (string, error) { return render(rolecfg.TemplateKept{}) })
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s was written meanwhile", p.Template)
	}
	return err
}

// regenerate is the template bootstrap would write for the template's own
// team and settings: equal bytes mean nobody edited it.
func regenerate(m *rolecfg.Manifest, p startPlan, tpl upTemplate, repo string) string {
	return regenerateWith(m, p, tpl, repo, tabsTeam(tpl), tpl.Start)
}

// regenerateWith is regenerate with another team and [start] table.
func regenerateWith(m *rolecfg.Manifest, p startPlan, tpl upTemplate, repo string, team []rolecfg.TeamRole, start rolecfg.StartTable) string {
	var manifest, scripts, as string
	dispatch, missions := false, false
	for _, t := range tpl.Tabs {
		words, _ := rolecfg.ShellSplit(t.Command)
		switch t.Name {
		case "busmon":
			if i := slices.Index(words, "--as"); i >= 0 && i+1 < len(words) {
				as = words[i+1]
			}
		case "dispatch":
			dispatch = true
		case "missions":
			missions = true
		}
		if mf, role, _ := relaunch.TabLaunch(t.Command); role != "" && manifest == "" {
			manifest = mf
			for _, w := range words {
				if filepath.Base(w) == "agent-launch" {
					scripts = filepath.Dir(w)
				}
			}
		}
	}
	return rolecfg.TemplateStart(m, manifest, p.Project, tpl.WorkingDir, scripts, repo, as, tpl.Delivery.Base, dispatch, missions, team, start)
}

// rawTeam is a template's agent tabs as written: every role, known to
// roles.toml or not, on the --profile its tab names, allowed or not.
func rawTeam(path string) ([]rolecfg.TeamRole, error) {
	var tpl upTemplate
	if _, err := toml.DecodeFile(path, &tpl); err != nil {
		return nil, fmt.Errorf("reading %s: %v", path, err)
	}
	return tabsTeam(tpl), nil
}

func tabsTeam(tpl upTemplate) []rolecfg.TeamRole {
	var team []rolecfg.TeamRole
	for _, t := range tpl.Tabs {
		if _, role, profile := relaunch.TabLaunch(t.Command); role != "" {
			team = append(team, rolecfg.TeamRole{Role: role, Profile: profile})
		}
	}
	return team
}

// completeTeam is every boot role on its own profile.
func completeTeam(m *rolecfg.Manifest) []rolecfg.TeamRole {
	var team []rolecfg.TeamRole
	for _, role := range m.RolesByTier("boot") {
		team = append(team, rolecfg.TeamRole{Role: role})
	}
	return team
}

// teamSpec is a team in --roles syntax.
func teamSpec(team []rolecfg.TeamRole) string {
	var items []string
	for _, r := range team {
		if r.Profile != "" {
			items = append(items, r.Role+":"+r.Profile)
		} else {
			items = append(items, r.Role)
		}
	}
	return strings.Join(items, ",")
}

// teamKey compares two teams whatever their order.
func teamKey(team []rolecfg.TeamRole) string {
	items := strings.Split(teamSpec(team), ",")
	slices.Sort(items)
	return strings.Join(items, ",")
}

// print shows the deduced values, one per line, as the assistant does.
func (p startPlan) print(out io.Writer, m *rolecfg.Manifest) {
	fmt.Fprintf(out, "agentbus start — %s\n\n", p.Folder)
	project, name := p.Project, p.Name
	if p.ProjectAsk != "" {
		project = "? (" + p.ProjectAsk + ")"
	}
	if p.NameAsk != "" {
		name = "? (" + p.NameAsk + ")"
	}
	why := func(s string) string {
		if s == "" {
			return ""
		}
		return "  (" + s + ")"
	}
	fmt.Fprintf(out, "  Project   %s%s\n", project, why(p.ProjectWhy))
	fmt.Fprintf(out, "  Folder    %s\n", p.Folder)
	fmt.Fprintf(out, "  You       %s%s\n", name, why(p.NameWhy))
	fmt.Fprintf(out, "  Team      %s%s\n", strings.ReplaceAll(teamSpec(p.Team), ",", " "), why(p.TeamWhy))
	if p.TeamAsk != "" {
		fmt.Fprintf(out, "            ? %s\n", p.TeamAsk)
	}
}
