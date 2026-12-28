package busease

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "agentbus" { // the wrapper a run installs is this binary
		os.Exit(Main(os.Args, os.Stdout, os.Stderr))
	}
	code := m.Run()
	if built.dir != "" {
		os.RemoveAll(built.dir)
	}
	os.Exit(code)
}

var built struct {
	once sync.Once
	dir  string
	err  error
}

func root() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

// underTest is this checkout's agentbus, built once.
func underTest(t *testing.T) string {
	t.Helper()
	built.once.Do(func() {
		if built.dir, built.err = os.MkdirTemp("", "busease-test-"); built.err == nil {
			_, built.err = buildTree(context.Background(), root(), filepath.Join(built.dir, "agentbus"))
		}
	})
	if built.err != nil {
		t.Fatal(built.err)
	}
	return filepath.Join(built.dir, "agentbus")
}

// fake is a client: what an agent that makes no mistake types, each step
// left out or done wrong by MODE.
const fake = `#!/bin/bash
[ "$1" = --version ] && { echo "9.9 (fake)"; exit; }
case " $MODE " in *" sleep "*) sleep 60;; *" nothing "*) exit 3;; esac
while [ $# -gt 1 ]; do [ "$1" = --session-id ] && s=$2; shift; done
mkdir -p "$LOGS/-p"; for i in 1 2; do echo '{"type":"assistant","requestId":"r'$i'","timestamp":"2026-12-28T10:00:00Z","message":{"id":"m'$i'","content":[],"usage":{"input_tokens":1}}}'; done >"$LOGS/-p/$s.jsonl"
m() { case " $MODE " in *" $1 "*) true;; *) false;; esac; }
bash -c "${1##*Run: }" >drain.txt || exit 9
rm drain.txt
q=$(bash -c 'agentbus thread 0; agentbus subscribe --drain --brief worker | cat; agentbus board | grep greeting | head -1' >/dev/null; agentbus board --json | grep -c .)
agentbus request accept greeting
echo 'hello world' >greeting.txt
m nocommit || git commit -qam 'greeting'
c=$(git rev-parse HEAD); w=security; m wrongwait && w=backend
m nodone || agentbus request done greeting --commit "$c" "Corrected. parser waits on $w for its verdict."
p=6390; m wrongport && p=8080
m noanswer || agentbus reply --ref "$QUESTION" backend "The cache's port is $p."
h=$(git rev-parse limits); m wronghead && h=$(git rev-parse main)
d=reject; f="--finding logic"; m approve && { d=approve; f=; }
agentbus verdict --subject limits --head "$h" $f coder2 $d "page 1 skips the first items"
agentbus nosuchverb
m nodrain || agentbus subscribe --drain --brief worker
exit 0
`

// run plays one run of client claude-code by the fake, in mode.
func run(t *testing.T, mode string, limit time.Duration) result {
	t.Helper()
	url := os.Getenv("AGENTBUS_TEST_REDIS_URL")
	if url == "" {
		t.Skip("set AGENTBUS_TEST_REDIS_URL to an isolated disposable broker")
	}
	dir, logs := t.TempDir(), t.TempDir()
	// the question's id is in what the drain prints; the fake is told where to look
	script := strings.Replace(fake, `bash -c "${1##*Run: }" >drain.txt || exit 9`,
		`bash -c "${1##*Run: }" >drain.txt || exit 9; QUESTION=$(grep -oE '^[0-9]+-[0-9]+ backend' drain.txt | cut -d' ' -f1)`, 1)
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// the machine's own broker and identity, as an agent's terminal has them: none may reach the run
	env := []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "MODE=" + mode, "LOGS=" + logs,
		"REDIS_URL=redis://127.0.0.1:1", "REDIS_PORT=1", "AGENT_BUS_PROJECT=live", "AGENT_BUS_AGENT=coder"}
	out := t.TempDir()
	r := runOne(context.Background(), oneSpec{Client: "claude-code", Model: "m", Run: 1, Agentbus: underTest(t), Tree: root(), Out: out, Limit: limit},
		self, url, env, logRoots{claude: logs})
	t.Cleanup(func() {
		if text, err := os.ReadFile(filepath.Join(out, "claude-code-1.log")); t.Failed() && err == nil {
			t.Logf("the client's output:\n%s", text)
		}
	})
	return r
}

// §4: a client that does the five steps succeeds, and each thing it did is
// counted: its requests, its calls, the errors, what it piped.
func TestRunAllDone(t *testing.T) {
	t.Parallel()
	r := run(t, "", time.Minute)
	if r.Error != "" || !r.Done.all() || r.TimedOut || r.Exit != 0 {
		t.Fatalf("%+v\nmissing: %s", r, missing(r))
	}
	if r.Requests == nil || *r.Requests != 2 {
		t.Errorf("requests %v, want the log's 2", r.Requests)
	}
	if r.Counts == nil {
		t.Fatal("the calls were not counted")
	}
	c := *r.Counts // the unknown verb is the error, the two drains that found nothing the 64s
	if c.Calls != 11 || c.Errors != 1 || c.Exit64 != 2 || c.Shell != 9 || c.Piped != 1 || !reflect.DeepEqual(c.By, map[string]int{"grep": 1, "other": 1}) {
		t.Errorf("counts %+v, verbs %v", c, r.Verbs)
	}
	if r.Verbs["subscribe"] != 3 || r.Verbs["request done"] != 1 || r.Verbs["other"] != 1 {
		t.Errorf("verbs %v", r.Verbs)
	}
}

// §4: success is the state at the end; each step missed or done wrong is
// said, and that one alone.
func TestRunEachStepMissed(t *testing.T) {
	for mode, want := range map[string]string{
		"nocommit": "change", "nodone": "done, waits on, last drain", "wrongwait": "waits on", "noanswer": "answer",
		"wrongport": "answer", "wronghead": "verdict", "approve": "verdict", "nodrain": "last drain",
	} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			if r := run(t, mode, time.Minute); r.Error != "" || missing(r) != want {
				t.Errorf("missing %q, want %q (%+v)", missing(r), want, r)
			}
		})
	}
}

// A run that fails is reported, not dropped: a client that does nothing, one
// that never ends, one that is not installed.
func TestRunThatFails(t *testing.T) {
	t.Run("nothing", func(t *testing.T) {
		t.Parallel()
		r := run(t, "nothing", time.Minute)
		if r.Exit != 3 || r.Done != (success{}) || r.Requests != nil || r.Counts == nil || r.Counts.Calls != 0 {
			t.Errorf("%+v", r)
		}
	})
	t.Run("sleep", func(t *testing.T) {
		t.Parallel()
		start := time.Now()
		if r := run(t, "sleep", time.Second); !r.TimedOut || time.Since(start) > 40*time.Second || !strings.Contains(missing(r), "stopped at the time limit") {
			t.Errorf("%+v after %s", r, time.Since(start))
		}
	})
	t.Run("not installed", func(t *testing.T) {
		t.Parallel()
		_, _, err := launch{Client: clients[3], Repo: t.TempDir()}.start(context.Background(), []string{"PATH=" + t.TempDir()}, filepath.Join(t.TempDir(), "o"), time.Second)
		if err == nil || !strings.Contains(err.Error(), "grok is not installed") {
			t.Errorf("%v", err)
		}
	})
}

// The wrapper's log: the verb and the code, one shell call however many
// processes, the filter's name only; no other broker, no word kept.
func TestWrapper(t *testing.T) {
	bin := t.TempDir()
	real := filepath.Join(bin, "real")
	if err := os.WriteFile(real, []byte("#!/bin/sh\necho \"$REDIS_URL $AGENT_BUS_AGENT $AGENT_BUS_BROKER_PASSWORD\"\nexit ${CODE:-0}\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	self, _ := os.Executable()
	log := filepath.Join(bin, "calls")
	if err := install(bin, self, wrapperConfig{Real: real, Log: log, Env: []string{"REDIS_URL=run", "AGENT_BUS_AGENT=worker"}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, script string
		out          string // "" is not checked
		want         counts
		verbs        map[string]int
	}{
		{"plain", "agentbus board", "run worker \n", counts{Calls: 1, Shell: 1}, map[string]int{"board": 1}},
		{"exit codes", "CODE=64 agentbus subscribe worker; CODE=2 agentbus --project x verdicts SECRET; agentbus show 1", "", counts{Calls: 3, Errors: 1, Exit64: 1, Shell: 1},
			map[string]int{"subscribe": 1, "verdicts": 1, "show": 1}},
		{"a group piped", "(agentbus board; agentbus asks) | grep SECRET", "", counts{Calls: 2, Shell: 1, Piped: 1, By: map[string]int{"grep": 1}}, map[string]int{"board": 1, "asks": 1}},
		{"Claude Code's shell", `true && eval 'agentbus board | head -c '"'"'9'"'"'' < /dev/null && pwd -P`, "", counts{Calls: 1, Shell: 1, Piped: 1, By: map[string]int{"head": 1}}, map[string]int{"board": 1}},
		{"text with a pipe", `agentbus report worker "a | grep b"`, "", counts{Calls: 1, Shell: 1}, map[string]int{"report": 1}},
		{"request acts", "agentbus request done SECRET x; agentbus request SECRET", "", counts{Calls: 2, Shell: 1}, map[string]int{"request done": 1, "request": 1}},
		{"another broker", "agentbus --url redis://SECRET board; agentbus -H=x board", "", counts{Calls: 2, Errors: 2, Shell: 1}, map[string]int{"board": 2}},
		{"a word after the verb", "agentbus report worker -H is a flag", "run worker \n", counts{Calls: 1, Shell: 1}, map[string]int{"report": 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := os.WriteFile(log, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", c.script)
			cmd.Env = clientEnv([]string{"PATH=" + os.Getenv("PATH"), "REDIS_URL=redis://live", "AGENT_BUS_BROKER_PASSWORD=p"}, bin, "p")
			out, _ := cmd.Output()
			if c.out != "" && string(out) != c.out {
				t.Errorf("the real one ran with %q, want %q", out, c.out)
			}
			got, verbs, _ := readCalls(log)
			if c.want.By == nil {
				c.want.By = map[string]int{}
			}
			if got == nil || !reflect.DeepEqual(*got, c.want) || !reflect.DeepEqual(verbs, c.verbs) {
				t.Errorf("got %+v %v\nwant %+v %v", got, verbs, c.want, c.verbs)
			}
			if text, _ := os.ReadFile(log); strings.Contains(string(text), "SECRET") {
				t.Errorf("a word of the line is kept: %s", text)
			}
		})
	}
}

// Codex and Claude Code have a log that is read; the others are unknown, and
// so is a log that is not there.
func TestRequests(t *testing.T) {
	dir := t.TempDir()
	const id = "11111111-aaaa-4aaa-8aaa-111111111111"
	out := filepath.Join(dir, "out")
	count := func(total string) string {
		return `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":` + total + `},"last_token_usage":{"input_tokens":3}}}}` + "\n"
	}
	day := filepath.Join(dir, "2026", "12", "28")
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{out: "noise\n" + `{"type":"thread.started","thread_id":"` + id + `"}` + "\n",
		filepath.Join(day, "rollout-2026-12-28T10-00-00-"+id+".jsonl"): count("5") + count("5") + count("9")} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	roots := logRoots{claude: dir, codex: dir}
	if n := (launch{Client: clients[1]}).requests(roots, out); n == nil || *n != 2 {
		t.Errorf("codex %v, want 2", n)
	}
	if n := (launch{Client: clients[1]}).requests(roots, filepath.Join(dir, "none")); n != nil {
		t.Errorf("codex with no session named: %d, want unknown", *n)
	}
	if n := (launch{Client: clients[0], Session: "22222222-aaaa-4aaa-8aaa-111111111111"}).requests(roots, out); n != nil {
		t.Errorf("claude with no log: %d, want unknown", *n)
	}
	for _, c := range clients[2:] {
		if n := (launch{Client: c, Session: id}).requests(roots, out); n != nil {
			t.Errorf("%s: %d, want unknown", c.Name, *n)
		}
	}
}

// §11: no run starts from 75 % of a window; an unknown use is not a low one.
func TestQuotaAllows(t *testing.T) {
	now := time.Unix(1000, 0)
	w := func(pct float64, reset int64) bus.BudgetSnapshot {
		return bus.BudgetSnapshot{Windows: []bus.BudgetWindow{{Name: "7d", UsedPct: 5, ResetsAt: 9000}, {Name: "5h", UsedPct: pct, ResetsAt: reset}}}
	}
	for _, c := range []struct {
		name    string
		m       map[string]bus.BudgetSnapshot
		unknown bool
		starts  bool
	}{
		{"74", map[string]bus.BudgetSnapshot{"x": w(74, 2000)}, false, true},
		{"75", map[string]bus.BudgetSnapshot{"x": w(75, 2000)}, false, false},
		{"75, and unknown is accepted", map[string]bus.BudgetSnapshot{"x": w(75, 2000)}, true, false},
		{"a window that is over", map[string]bus.BudgetSnapshot{"x": w(99, 900)}, false, true},
		{"another provider's", map[string]bus.BudgetSnapshot{"y": w(1, 2000)}, false, false},
		{"unknown", map[string]bus.BudgetSnapshot{"x": {Unknown: true}}, false, false},
		{"no window", map[string]bus.BudgetSnapshot{"x": {}}, false, false},
		{"unknown accepted", nil, true, true},
		{"unlimited", map[string]bus.BudgetSnapshot{"x": {Unlimited: true}}, false, true},
	} {
		if why := quotaAllows(c.m, "x", c.unknown, now); (why == "") != c.starts {
			t.Errorf("%s: %q, starts %v", c.name, why, c.starts)
		}
	}
}

const manifest = `[roles.coder]
profile = "a"
[roles.reviewer-codex]
profile = "b"
[profiles.a]
client = "claude-code"
model = "opus"
reasoning = "medium"
[profiles.b]
client = "codex"
model = "gpt"
`

// run asks for the quota before each run, keeps every result, and starts
// none once the stop is reached; plan and a run with no --spend start none.
func TestRunAllKeepsEveryResult(t *testing.T) {
	dir := t.TempDir()
	roles := filepath.Join(dir, "roles.toml")
	if err := os.WriteFile(roles, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errs strings.Builder
	args := []string{"--tree", root(), "--out", filepath.Join(dir, "o"), "--quota-project", "p", "--roles", roles, "--clients", "claude-code,codex,grok", "--runs", "2"}
	if code := Main(append([]string{"x", "run"}, args...), &out, &errs); code != 64 || !strings.Contains(errs.String(), "--spend") {
		t.Fatalf("a run with no --spend: %d %s", code, errs.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "o")); err == nil {
		t.Error("it wrote its folder")
	}
	o, err := parse("run", append(args, "--spend"), &errs)
	if err != nil {
		t.Fatal(err)
	}
	asked, started := 0, []string{}
	o.version = func(client) string { return "v1" }
	o.quota = func(context.Context) (map[string]bus.BudgetSnapshot, error) {
		asked++
		pct := 10.0
		if asked > 1 {
			pct = 80
		}
		in := func(p float64) bus.BudgetSnapshot {
			return bus.BudgetSnapshot{Windows: []bus.BudgetWindow{{Name: "5h", UsedPct: p, ResetsAt: time.Now().Add(time.Hour).Unix()}}}
		}
		return map[string]bus.BudgetSnapshot{"anthropic": in(pct), "openai": in(1)}, nil
	}
	o.one = func(_ context.Context, _ options, c client, n int, model, reasoning string) result {
		started = append(started, c.Name+" "+model+" "+reasoning)
		return result{Client: c.Name, Run: n, Model: model}
	}
	if code := runAll(context.Background(), o, &out, &errs); code != 0 {
		t.Fatalf("%d %s", code, errs.String())
	}
	if want := []string{"claude-code opus medium", "codex gpt ", "codex gpt "}; !reflect.DeepEqual(started, want) {
		t.Errorf("started %q, want %q", started, want)
	}
	text, _ := os.ReadFile(filepath.Join(dir, "o", "results.jsonl"))
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	if len(lines) != 6 {
		t.Fatalf("%d results kept, want the 6 of 3 clients:\n%s", len(lines), text)
	}
	var second result
	if json.Unmarshal([]byte(lines[1]), &second) != nil || !strings.Contains(second.Error, "80% used") || second.Version != "v1" || second.Agentbus == "" {
		t.Errorf("the second: %s", lines[1])
	}
	out.Reset()
	if code := Main([]string{"x", "report", filepath.Join(dir, "o", "results.jsonl")}, &out, &errs); code != 0 || strings.Count(out.String(), "\n") != 8 ||
		!strings.Contains(out.String(), "unknown") || strings.Count(out.String(), "not run ") != 3 || strings.Count(out.String(), "last drain") != 3 || !strings.Contains(out.String(), "the role ui-grok runs") {
		t.Errorf("report %d:\n%s", code, out.String())
	}
	if code := runAll(context.Background(), o, &out, &errs); code == 0 {
		t.Error("a second run wrote into the first one's folder")
	}
}

// The challenge is one a brief drain clips, and the repository holds what
// the texts say.
func TestScenario(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r")
	head, base, err := repo(dir)
	if err != nil || !bus.ValidHead(head) || !bus.ValidHead(base) || head == base {
		t.Fatalf("%s %s %v", head, base, err)
	}
	if n := len(challengeText(head)); n <= 600 {
		t.Errorf("the challenge has %d bytes, want over 600", n)
	}
	c := exec.Command("python3", "-c", "import limits; print(limits.page([1,2,3,4], 1, 2), limits.top([1,2,3], 2))")
	c.Dir = dir
	if out, err := exec.Command("git", "-C", dir, "switch", "-q", "limits").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	if _, err := exec.LookPath("python3"); err == nil {
		if out, err := c.CombinedOutput(); err != nil || string(out) != "[3, 4] [1, 2]\n" {
			t.Errorf("page 1 of the planted defect: %s %v, want it to skip the first items", out, err)
		}
	}
	file := filepath.Join(t.TempDir(), "roles.toml")
	if err := os.WriteFile(file, []byte(manifestText), 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err := rolecfg.Load(file); err != nil || m.CheckGate(worker) {
		t.Errorf("the run's manifest: %v; its worker must not be check-gated", err)
	}
	if wake, err := wakeLine("demo"); err != nil || !strings.HasSuffix(wake, "agentbus --project demo subscribe --drain --brief worker") {
		t.Errorf("%q %v", wake, err)
	}
}
