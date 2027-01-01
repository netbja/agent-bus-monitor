// Package busease is the measure of bus-ease (docs/superpowers/specs/
// 2026-12-28-bus-ease-design.md §4): the same scenario on each client, on a
// disposable broker, project and repository, and what it took. README.md says
// how to run it. A run spends the client's own quota.
package busease

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/quota"
)

const usage = `usage: plan   [--clients a,b] [--runs 3] [--roles roles.toml]
       run    --spend --tree <checkout> --out <new folder> --quota-project <p> [--quota-unknown-ok]
              [--clients a,b] [--runs 3] [--roles roles.toml] [--limit 15m]
       report <results.jsonl>...

plan prints what run would launch, and launches nothing. run spends each client's quota: --spend says you know.
`

// quotaStop is the use of a window from which no run starts (§11).
const quotaStop = 75

type options struct {
	Clients              []client
	Runs                 int
	Roles, Tree, Out     string
	QuotaProject         string
	QuotaUnknownOK       bool
	Spend                bool
	Limit                time.Duration
	Agentbus             string // the installed one, which reads the quota
	env                  []string
	logs                 logRoots
	version              func(client) string // tests replace it
	quota                func(context.Context) (map[string]quota.Reading, error)
	one                  func(ctx context.Context, o options, c client, n int, model, reasoning string) result
	treeAgentbus, commit string
}

// Main is the program: the scenario's commands, or the wrapper when it is
// run under the name agentbus.
func Main(args []string, stdout, stderr io.Writer) int {
	if filepath.Base(args[0]) == "agentbus" {
		return wrapper(args[1:])
	}
	if len(args) < 2 {
		fmt.Fprint(stderr, usage)
		return 64
	}
	switch args[1] {
	case "plan", "run":
		o, err := parse(args[1], args[2:], stderr)
		if err != nil {
			fmt.Fprintf(stderr, "bus-ease: %v\n%s", err, usage)
			return 64
		}
		if args[1] == "plan" {
			return plan(o, stdout, stderr)
		}
		return runAll(context.Background(), o, stdout, stderr)
	case "one": // run starts it, inside its disposable broker
		return mainOne(args[2:], stdout, stderr)
	case "report":
		return report(args[2:], stdout, stderr)
	}
	fmt.Fprint(stderr, usage)
	return 64
}

func parse(verb string, args []string, stderr io.Writer) (options, error) {
	o := options{env: os.Environ(), logs: machineLogs(), Agentbus: "agentbus", one: startOne}
	fs := flag.NewFlagSet(verb, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var names []string
	for _, c := range clients {
		names = append(names, c.Name)
	}
	list := fs.String("clients", strings.Join(names, ","), "")
	fs.IntVar(&o.Runs, "runs", 3, "")
	fs.StringVar(&o.Roles, "roles", "roles.toml", "")
	if verb == "run" {
		fs.StringVar(&o.Tree, "tree", "", "")
		fs.StringVar(&o.Out, "out", "", "")
		fs.StringVar(&o.QuotaProject, "quota-project", "", "")
		fs.BoolVar(&o.QuotaUnknownOK, "quota-unknown-ok", false, "")
		fs.BoolVar(&o.Spend, "spend", false, "")
		fs.DurationVar(&o.Limit, "limit", 15*time.Minute, "")
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	for _, n := range strings.Split(*list, ",") {
		c, ok := clientNamed(n)
		if !ok {
			return o, fmt.Errorf("unknown client %q: %s", n, strings.Join(names, ", "))
		}
		o.Clients = append(o.Clients, c)
	}
	switch {
	case fs.NArg() > 0:
		return o, fmt.Errorf("unexpected %q", fs.Arg(0))
	case o.Runs < 1:
		return o, errors.New("--runs is at least 1")
	case verb == "run" && !o.Spend:
		return o, errors.New("a run spends each client's quota: nothing is launched without --spend (plan says what would be)")
	case verb == "run" && (o.Tree == "" || o.Out == "" || o.QuotaProject == ""):
		return o, errors.New("run needs --tree, --out and --quota-project")
	case verb == "run" && (o.Limit < time.Minute || o.Limit > 20*time.Minute): // the cap around a run is 25 minutes
		return o, errors.New("--limit is 1m to 20m")
	}
	o.version = func(c client) string { return c.version(cleanEnv(o.env)) }
	o.quota = o.readQuota
	return o, nil
}

// plan says what run would launch.
func plan(o options, stdout, stderr io.Writer) int {
	code := 0
	fmt.Fprintf(stdout, "%d client(s), %d run(s) each: %d in all. Nothing is launched by plan.\n\n", len(o.Clients), o.Runs, len(o.Clients)*o.Runs)
	for _, c := range o.Clients {
		model, reasoning, err := roleModel(o.Roles, c)
		if err != nil {
			fmt.Fprintln(stderr, "bus-ease:", err)
			code = 1
			continue
		}
		l := launch{Client: c, Model: model, Reasoning: reasoning, Role: "<the role's text>", Wake: "<the wake line>", Session: "<session>", Repo: "<repository>", Bin: "<run>/bin"}
		if reasoning == "" {
			reasoning = "its default"
		}
		fmt.Fprintf(stdout, "%s (%s's model, on the %s quota)\n  version    %s\n  model      %s, reasoning %s\n  runs       %d\n  command    %s\n\n",
			c.Name, c.Role, c.Provider, o.version(c), model, reasoning, o.Runs, strings.ReplaceAll(strings.Join(l.argv(), " "), "\n", " "))
	}
	return code
}

// readQuota is the installed agentbus's reading of the providers' windows.
func (o options) readQuota(ctx context.Context) (map[string]quota.Reading, error) {
	c := exec.CommandContext(ctx, o.Agentbus, "--project", o.QuotaProject, "budget", "--json")
	c.Env = o.env
	out, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("the quota was not read: %w", err)
	}
	var m map[string]quota.Reading // the snapshot's fields are the reading's
	return m, json.Unmarshal(out, &m)
}

// quotaMaxAge is the oldest figure that lets a run start, the dispatcher's
// own default (dispatch.quota_max_age).
const quotaMaxAge = 30 * time.Minute

// quotaAllows says why no run may start on provider, "" when one may: every
// window that is open must have a fresh figure under the stop. An old figure
// at the stop still holds: the use of an open window only grows.
func quotaAllows(m map[string]quota.Reading, provider string, unknownOK bool, now time.Time) string {
	s := m[provider]
	open := 0
	for _, w := range s.Windows {
		if w.ResetsAt > 0 && !w.Reset().After(now) {
			continue // over: its figure is the last window's
		}
		open++
		if w.UsedPct >= quotaStop {
			return fmt.Sprintf(notStarted+"%s's %s window is %.0f%% used, the stop is %d%%", provider, w.Name, w.UsedPct, quotaStop)
		}
	}
	if s.Unlimited || open > 0 && len(s.Usable(now, quotaMaxAge)) == open || unknownOK {
		return ""
	}
	return fmt.Sprintf(notStarted+"%s's use is unknown, or read over 30 minutes ago (--quota-unknown-ok to run it all the same)", provider)
}

// runAll runs every client in turn, one at a time, and keeps each result as
// it comes.
func runAll(ctx context.Context, o options, stdout, stderr io.Writer) int {
	fail := func(err error) int { fmt.Fprintln(stderr, "bus-ease:", err); return 1 }
	var err error
	if o.Out, err = filepath.Abs(o.Out); err != nil {
		return fail(err)
	}
	if o.Tree, err = filepath.Abs(o.Tree); err != nil {
		return fail(err)
	}
	if err := os.Mkdir(o.Out, 0o700); err != nil { // never into an older run's results
		return fail(err)
	}
	o.treeAgentbus = filepath.Join(o.Out, "agentbus-under-test")
	if o.commit, err = buildTree(ctx, o.Tree, o.treeAgentbus); err != nil {
		return fail(err)
	}
	kept, err := os.OpenFile(filepath.Join(o.Out, "results.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fail(err)
	}
	defer kept.Close()
	var rs []result
	for _, c := range o.Clients {
		model, reasoning, err := roleModel(o.Roles, c)
		for n := 1; n <= o.Runs; n++ {
			r := result{Client: c.Name, Model: model, Reasoning: reasoning, Run: n}
			why := ""
			if err != nil {
				why = notStarted + err.Error()
			} else if q, qerr := o.quota(ctx); qerr != nil {
				why = notStarted + qerr.Error()
			} else {
				why = quotaAllows(q, c.Provider, o.QuotaUnknownOK, time.Now())
			}
			if why != "" {
				r.Error = why
			} else {
				r = o.one(ctx, o, c, n, model, reasoning)
			}
			r.Version, r.Agentbus = o.version(c), o.commit
			line, _ := json.Marshal(r)
			if _, err := kept.Write(append(line, '\n')); err != nil {
				return fail(err)
			}
			rs = append(rs, r)
			fmt.Fprintf(stdout, "%s run %d of %d: %s\n", c.Name, n, o.Runs, map[bool]string{true: "all done", false: "missing: " + missing(r)}[missing(r) == ""])
		}
	}
	fmt.Fprintln(stdout)
	printResults(stdout, rs)
	return 0
}

// buildTree builds the agentbus of the checkout tree and names its commit.
func buildTree(ctx context.Context, tree, to string) (string, error) {
	c := exec.CommandContext(ctx, "go", "build", "-o", to, "./cmd/agentbus")
	c.Dir = tree
	if out, err := c.CombinedOutput(); err != nil {
		return "", fmt.Errorf("building the agentbus of %s: %w\n%s", tree, err, out)
	}
	c = exec.CommandContext(ctx, "git", "describe", "--always", "--dirty", "--abbrev=12", "--exclude", "*")
	c.Dir = tree
	out, err := c.Output()
	return strings.TrimSpace(string(out)), err
}

// oneSpec is what run hands to one.
type oneSpec struct {
	Client, Model, Reasoning string
	Run                      int
	Agentbus, Tree, Out      string
	Limit                    time.Duration
	Spend                    bool // the person's --spend, handed on
}

// startOne runs one scenario in a process of its own, under caps and with a
// broker that ends with it.
func startOne(ctx context.Context, o options, c client, n int, model, reasoning string) result {
	r := result{Client: c.Name, Model: model, Reasoning: reasoning, Run: n}
	self, err := os.Executable()
	if err != nil {
		r.Error = err.Error()
		return r
	}
	spec, _ := json.Marshal(oneSpec{Client: c.Name, Model: model, Reasoning: reasoning, Run: n, Agentbus: o.treeAgentbus, Tree: o.Tree, Out: o.Out, Limit: o.Limit, Spend: o.Spend})
	cmd := exec.CommandContext(ctx, o.Agentbus, "run", "--cap", "--time", "25m", "--test-broker", "--", self, "one", string(spec))
	cmd.Env = cleanEnv(o.env)
	var out, errs strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errs
	err = cmd.Run()
	if json.Unmarshal([]byte(out.String()), &r) != nil {
		r.Error = fmt.Sprintf("no result: %v %s", err, lastLine(errs.String()))
	}
	return r
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	return s[strings.LastIndexByte(s, '\n')+1:]
}

func mainOne(args []string, stdout, stderr io.Writer) int {
	var s oneSpec
	url := os.Getenv("AGENTBUS_TEST_REDIS_URL")
	if len(args) != 1 || json.Unmarshal([]byte(args[0]), &s) != nil {
		fmt.Fprint(stderr, usage)
		return 64
	}
	// A disposable broker of agentbus run --cap is a socket of its own; any other address is not ours to use.
	if !s.Spend || !strings.HasPrefix(url, "unix://") {
		fmt.Fprintln(stderr, "bus-ease: one is started by run, with --spend and inside its disposable broker")
		return 64
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	r := runOne(context.Background(), s, self, url, os.Environ(), machineLogs())
	_ = json.NewEncoder(stdout).Encode(r)
	return 0
}

// runOne is one run: the world, the client, the judgement. What fails is in
// the result, never dropped.
func runOne(ctx context.Context, s oneSpec, self, url string, env []string, logs logRoots) (r result) {
	r = result{Client: s.Client, Model: s.Model, Reasoning: s.Reasoning, Run: s.Run}
	fail := func(err error) result { r.Error = err.Error(); return r }
	c, ok := clientNamed(s.Client)
	if !ok {
		return fail(fmt.Errorf("unknown client %q", s.Client))
	}
	// Outside every checkout: a client reads the instructions of the folders above.
	dir, err := os.MkdirTemp("", "busease-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(dir)
	project := "ease" + strconv.FormatInt(time.Now().UnixNano(), 36)
	repoDir, bin := filepath.Join(dir, "repo"), filepath.Join(dir, "bin")
	head, base, err := repo(repoDir)
	if err != nil {
		return fail(err)
	}
	skill := filepath.Join(bin, "skill")
	if err := os.CopyFS(skill, os.DirFS(filepath.Join(s.Tree, "skills", "agent-bus"))); err != nil {
		return fail(err)
	}
	home, roles := filepath.Join(dir, "home"), filepath.Join(bin, "roles.toml")
	if err := os.WriteFile(roles, []byte(manifestText), 0o600); err != nil {
		return fail(err)
	}
	busEnv := func(agent string) []string {
		return []string{"AGENT_BUS_PROJECT=" + project, "AGENT_BUS_AGENT=" + agent, config.EnvName("broker.acl") + "=off", "REDIS_URL=" + url, "ROLES_TOML=" + roles,
			"HOME=" + home, "XDG_CONFIG_HOME=" + home + "/config", "XDG_STATE_HOME=" + home + "/state", "XDG_CACHE_HOME=" + home + "/cache",
			"XDG_DATA_HOME=" + home + "/data", "XDG_RUNTIME_DIR=" + home + "/run"}
	}
	as := func(agent string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, s.Agentbus, args...)
		cmd.Dir, cmd.Env = repoDir, append(cleanEnv(env), busEnv(agent)...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	question, err := seed(as, head, base)
	if err != nil {
		return fail(err)
	}
	calls := filepath.Join(bin, "calls.jsonl")
	envFile := filepath.Join(bin, "env.sh")
	if err := os.WriteFile(envFile, []byte(shellSetup(bin)), 0o600); err != nil {
		return fail(err)
	}
	if err := install(bin, self, wrapperConfig{Real: s.Agentbus, Log: calls, Env: busEnv(worker)}); err != nil {
		return fail(err)
	}
	wake, err := wakeLine(project)
	if err != nil {
		return fail(err)
	}
	l := launch{Client: c, Model: s.Model, Reasoning: s.Reasoning, Role: role(project, filepath.Join(skill, "SKILL.md")), Wake: wake, Session: newSession(), Repo: repoDir, Bin: bin}
	if err := os.WriteFile(filepath.Join(bin, "role.md"), []byte(kimiRole(l.Role)), 0o600); err != nil {
		return fail(err)
	}
	started := clientEnv(env, bin, envFile, busEnv(worker))
	if err := findsWrapper(ctx, repoDir, bin, started); err != nil {
		return fail(fmt.Errorf("%s%w", notStarted, err))
	}
	output := filepath.Join(s.Out, fmt.Sprintf("%s-%d.log", s.Client, s.Run))
	at := time.Now()
	r.Exit, r.TimedOut, err = l.start(ctx, started, output, s.Limit)
	r.Seconds = int(time.Since(at).Seconds())
	if err != nil {
		return fail(err)
	}
	r.Requests = l.requests(logs, output)
	var drained bool
	r.Counts, r.Verbs, drained = readCalls(calls)
	runs := map[string]string{"REDIS_URL": url, config.EnvName("broker.acl"): "off", "HOME": home, "XDG_DATA_HOME": home + "/data"} // the run's broker, never the machine's
	b, done, err := bus.OpenEnv(ctx, func(name string) string { return runs[name] }, "", project)
	if err != nil {
		return fail(err)
	}
	defer done()
	if r.Done, err = judge(ctx, b, repoDir, head, question, drained); err != nil {
		return fail(fmt.Errorf("not judged: %w", err))
	}
	if r.Counts != nil && r.Counts.Calls == 0 && r.Done != (success{}) {
		r.Counts = nil // it did use the bus: the wrapper could not write, or was not the one called
	}
	return r
}

// install puts the wrapper in bin under the name agentbus.
func install(bin, self string, cfg wrapperConfig) error {
	text, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	exe := filepath.Join(bin, "agentbus")
	if err := os.WriteFile(exe, text, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(cfg.Log, nil, 0o600); err != nil {
		return err
	}
	conf, _ := json.Marshal(cfg)
	return os.WriteFile(exe+".json", conf, 0o600)
}

// shellSetup puts the wrapper first again in a client's shells: a login shell
// reads the person's profile, which may put another agentbus before it. The
// function holds when a shell reads the person's .bashrc after this file.
func shellSetup(bin string) string {
	q := "'" + strings.ReplaceAll(bin, "'", `'\''`) + "'"
	return "PATH=" + q + ":$PATH\nexport PATH\nagentbus() { " + q + "/agentbus \"$@\"; }\nexport -f agentbus 2>/dev/null || true\n"
}

// findsWrapper is an error when a shell a client may use finds another
// agentbus than the wrapper: its calls would not be counted.
func findsWrapper(ctx context.Context, dir, bin string, env []string) error {
	want := filepath.Join(bin, "agentbus")
	for _, argv := range [][]string{{"bash", "-c"}, {"bash", "-lc"}, {"sh", "-c"}, {"sh", "-lc"}} {
		path, err := lookPath(argv[0], env)
		if err != nil {
			return err
		}
		c := exec.CommandContext(ctx, path, argv[1], "command -v agentbus")
		c.Dir, c.Env = dir, env
		out, err := c.Output()
		got := lastLine(string(out)) // a profile may print before
		if err != nil || got != want && got != "agentbus" {
			return fmt.Errorf("%s finds the agentbus %q, not the one that counts", strings.Join(argv, " "), got)
		}
	}
	return nil
}

// clientEnv is the client's: this machine's, for its login, with nothing of
// the bus but the run's, and the wrapper first on PATH. The run's broker is in
// it too, so that a call that misses the wrapper never reaches the machine's.
func clientEnv(env []string, bin, envFile string, runEnv []string) []string {
	out := cleanEnv(env)
	path := os.Getenv("PATH")
	if i := slices.IndexFunc(out, func(kv string) bool { return strings.HasPrefix(kv, "PATH=") }); i >= 0 {
		path = strings.TrimPrefix(out[i], "PATH=")
		out = slices.Delete(out, i, i+1)
	}
	for _, kv := range runEnv {
		if name, _, _ := strings.Cut(kv, "="); ownEnv(name) { // not its HOME: the client's login is in the person's
			out = append(out, kv)
		}
	}
	// BASH_ENV is read by bash -c and -lc after the profile; CLAUDE_ENV_FILE by
	// Claude Code before each command, after its copy of the person's shell.
	return append(out, "PATH="+bin+string(filepath.ListSeparator)+path, "BASH_ENV="+envFile, "CLAUDE_ENV_FILE="+envFile)
}

// newSession is a new session id, a UUID v4.
func newSession() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// report prints the results kept by one or more runs.
func report(files []string, stdout, stderr io.Writer) int {
	if len(files) == 0 {
		fmt.Fprint(stderr, usage)
		return 64
	}
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			fmt.Fprintln(stderr, "bus-ease:", err)
			return 1
		}
		var rs []result
		dec := json.NewDecoder(f)
		for {
			var r result
			if err = dec.Decode(&r); err != nil {
				break
			}
			rs = append(rs, r)
		}
		f.Close()
		if err != io.EOF {
			fmt.Fprintf(stderr, "bus-ease: %s: %v\n", name, err)
			return 1
		}
		build := ""
		if len(rs) > 0 {
			build = rs[0].Agentbus
		}
		fmt.Fprintf(stdout, "%s · agentbus %s\n", name, build)
		printResults(stdout, rs)
	}
	return 0
}
