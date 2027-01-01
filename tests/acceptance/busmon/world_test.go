package busmon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/plan"
)

// leaseToken is the dispatch lease the world holds, so busmon sees the
// services up (bus/dispatchkeys.go:137) and the fenced writers accept it.
const leaseToken = "acceptance"

// person is the name busmon runs as (--as): with the default "pilot" busmon
// ignores the reports addressed to a person (cmd/busmon/unread.go:189-199).
const person = "charlie"

// World is a throwaway project on the disposable broker, a temporary HOME
// and a PATH holding a recording sound player.
type World struct {
	t       testing.TB
	Project string
	Bus     *bus.Bus
	R       *redis.Client
	Home    string
	binDir  string
	soundLg string
	config  map[string]string
	// Extra are environment entries added to busmon's (NO_COLOR=1, …).
	Extra []string

	promptMu sync.Mutex
	prompts  map[string]bus.Observation // PromptSeen's, written whole each time
}

var agentbusOnce sync.Once

// NewWorld opens the world, or skips without a test broker; when the test's
// PR is required a missing broker fails instead.
func NewWorld(t *testing.T, isRequired bool) *World {
	t.Helper()
	url := os.Getenv("AGENTBUS_TEST_REDIS_URL")
	if url == "" {
		if isRequired {
			t.Fatal("AGENTBUS_TEST_REDIS_URL must name an isolated disposable broker: this PR's acceptance tests are required")
		}
		t.Skip("acceptance test: set AGENTBUS_TEST_REDIS_URL to an isolated disposable broker")
	}
	t.Setenv("REDIS_URL", url)
	t.Setenv(config.EnvName("broker.acl"), "off")
	r, err := bustest.Connect("")
	if err != nil {
		t.Fatalf("explicit test Redis unavailable: %v", err)
	}
	project := "acc" + strconv.FormatInt(time.Now().UnixNano(), 36)
	b, err := bus.Open(bus.OnRedis(r), project)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	w := &World{t: t, Project: project, Bus: b, R: r, Home: home, binDir: filepath.Join(home, "bin"),
		soundLg: filepath.Join(home, "sound.log"), config: map[string]string{}}
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(r), project); _ = r.Close() })
	for _, d := range []string{w.binDir, w.path("config/agentbus"), w.path("cache/agentbus/busmon"), w.path("state")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The tour would cover the first screen (cmd/busmon/tour.go:26, :38).
	w.write("cache/agentbus/busmon/_tour.json", `{"seen":99}`)
	// A recording player, first on PATH (internal/sound/player.go:30-46).
	w.write("bin/paplay", "#!/bin/sh\necho \"$(date +%s%3N) $*\" >> "+w.soundLg+"\n")
	if err := os.Chmod(filepath.Join(w.binDir, "paplay"), 0o755); err != nil {
		t.Fatal(err)
	}
	// uxB3 opens the chat beside the page from 151 columns: the tests start with
	// it closed, and those of the chat open it (build plan §7).
	w.write("cache/agentbus/busmon/"+project+".json", `{"project":"`+project+`","chat_open":false}`)
	w.agentbusBinary()
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, leaseToken, time.Hour); err != nil || !ok {
		t.Fatalf("dispatch lease: %v %v", ok, err)
	}
	// master present, so no "master is down" row (cmd/busmon/now_model.go:671-678).
	w.Status("master", "idle", "")
	return w
}

func (w *World) path(rel string) string { return filepath.Join(w.Home, rel) }

func (w *World) write(rel, body string) {
	w.t.Helper()
	p := w.path(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// agentbusBinary builds agentbus beside busmon: busmon runs the one next to
// its own executable first (cmd/busmon/pick.go:96-109), never the installed one.
func (w *World) agentbusBinary() {
	w.t.Helper()
	bin := binary(w.t)
	var err error
	agentbusOnce.Do(func() {
		c := exec.Command("go", "build", "-o", filepath.Join(filepath.Dir(bin), "agentbus"), "./cmd/agentbus")
		c.Dir = repoRoot(w.t)
		if out, e := c.CombinedOutput(); e != nil {
			err = fmt.Errorf("go build ./cmd/agentbus: %v\n%s", e, out)
		}
	})
	if err != nil {
		w.t.Fatal(err)
	}
}

// Set records a setting for config.toml (dotted name, TOML value), written
// at Launch.
func (w *World) Set(name, tomlValue string) { w.config[name] = tomlValue }

func (w *World) writeConfig() {
	sections := map[string][]string{}
	for k, v := range w.config {
		i := strings.LastIndex(k, ".")
		sections[k[:i]] = append(sections[k[:i]], k[i+1:]+" = "+v)
	}
	names := make([]string, 0, len(sections))
	for n := range sections {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		sort.Strings(sections[n])
		fmt.Fprintf(&b, "[%s]\n%s\n\n", n, strings.Join(sections[n], "\n"))
	}
	w.write("config/agentbus/config.toml", b.String())
}

// Env is busmon's environment: the test broker, the temporary HOME and XDG
// folders, truecolor (motion needs it, cmd/busmon/theme.go:164-166), no
// update check, and no agent identity.
func (w *World) Env() []string {
	w.writeConfig()
	env := []string{
		"HOME=" + w.Home,
		"XDG_CONFIG_HOME=" + w.path("config"),
		"XDG_CACHE_HOME=" + w.path("cache"),
		"XDG_STATE_HOME=" + w.path("state"),
		"PATH=" + w.binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"LANG=C.UTF-8",
		"REDIS_URL=" + os.Getenv("REDIS_URL"),
		config.EnvName("broker.acl") + "=off",
		"AGENT_BUS_NO_UPDATE_CHECK=1",
	}
	return append(env, w.Extra...)
}

// Launch starts busmon as the person on this world at cols×rows.
func (w *World) Launch(cols, rows int, args ...string) *Screen {
	w.t.Helper()
	return Launch(w.t, w, cols, rows, append([]string{"--as", person}, args...)...)
}

// SoundCalls are the recording player's calls so far, one line each.
func (w *World) SoundCalls() []string {
	b, err := os.ReadFile(w.soundLg)
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// Status declares an agent's state.
func (w *World) Status(agent, state, msg string) {
	w.t.Helper()
	if _, err := w.Bus.Status(context.Background(), agent, state, msg, bus.AgentIdent{}); err != nil {
		w.t.Fatalf("status %s: %v", agent, err)
	}
}

// PromptSeen is an agent that declares state and msg while the dispatcher sees
// its terminal stopped at its client's question. A reading is good for
// bus.ObservedTTL (2 minutes), so the world renews it until the test ends, as
// the dispatcher does. Not with another writer of {p}:observed (seenBusy): each
// writes the whole of it.
func (w *World) PromptSeen(agent, state, msg string) {
	w.t.Helper()
	// It counts for the agent's own process only (attention.Observe): both
	// name the test's.
	pid := os.Getpid()
	if _, err := w.Bus.Status(context.Background(), agent, state, msg, bus.AgentIdent{PID: pid, PIDStart: 1}); err != nil {
		w.t.Fatalf("status %s: %v", agent, err)
	}
	w.promptMu.Lock()
	first := w.prompts == nil
	if first {
		w.prompts = map[string]bus.Observation{}
	}
	w.prompts[agent] = bus.Observation{State: "blocked", Since: time.Now().UnixMilli() - 10_000, PID: pid}
	w.promptMu.Unlock()
	if err := w.putPrompts(); err != nil {
		w.t.Fatalf("the prompt of %s: %v", agent, err)
	}
	if !first {
		return
	}
	stop, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				if err := w.putPrompts(); err != nil {
					w.t.Errorf("renew the prompts seen: %v", err)
				}
			}
		}
	}()
	w.t.Cleanup(func() { close(stop); <-ended })
}

// putPrompts writes the prompts seen, read now.
func (w *World) putPrompts() error {
	w.promptMu.Lock()
	defer w.promptMu.Unlock()
	for n, o := range w.prompts {
		o.At = time.Now().UnixMilli()
		w.prompts[n] = o
	}
	return w.Bus.FencedPutObserved(context.Background(), leaseToken, w.prompts)
}

// Card is an untracked board entry, written raw so its time can be set (a
// fixture, not a production writer: bus/boardwriter_test.go reads non-test
// files only).
func (w *World) Card(task, owner, state string, age time.Duration) {
	w.t.Helper()
	v, _ := json.Marshal(map[string]any{"owner": owner, "state": state, "branch": owner + "/" + task,
		"updated": time.Now().Add(-age).Unix()})
	if err := w.R.HSet(context.Background(), bus.BoardKey(w.Project), task, string(v)).Err(); err != nil {
		w.t.Fatal(err)
	}
}

// Request sends a tracked request from master to target, as agentbus does.
func (w *World) Request(task, target, body string) {
	w.t.Helper()
	if _, err := w.Bus.Request(context.Background(), task, "master", target, "", body, 48*time.Hour); err != nil {
		w.t.Fatalf("request %s: %v", task, err)
	}
}

// Backdate moves a tracked request's created time (and accepted time when
// set) age into the past.
func (w *World) Backdate(task string, age time.Duration) {
	w.t.Helper()
	ctx := context.Background()
	key := bus.BoardKey(w.Project)
	raw, err := w.R.HGet(ctx, key, task).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	var e map[string]any
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		w.t.Fatal(err)
	}
	at := time.Now().Add(-age)
	e["updated"] = at.Unix()
	if req, ok := e["request"].(map[string]any); ok {
		for _, f := range []string{"created_at", "accepted_at", "output_written_at"} {
			if _, set := req[f]; set {
				req[f] = at.UnixMilli()
			}
		}
	}
	v, _ := json.Marshal(e)
	if err := w.R.HSet(ctx, key, task, string(v)).Err(); err != nil {
		w.t.Fatal(err)
	}
}

// Ask opens an ask from an agent.
func (w *World) Ask(def bus.AskDef) string {
	w.t.Helper()
	id, _, err := w.Bus.Ask(context.Background(), def, "")
	if err != nil {
		w.t.Fatalf("ask: %v", err)
	}
	return id
}

// Plan loads a plan file (plan/plan.go's JSON form).
func (w *World) Plan(planJSON string, tasks ...string) {
	w.t.Helper()
	// LoadPlan stores the bytes unchecked and busmon then says "no plan
	// loaded": a fixture over a plan's limits must fail here, by name.
	if _, err := plan.Parse([]byte(planJSON)); err != nil {
		w.t.Fatalf("plan fixture: %v", err)
	}
	if err := w.Bus.LoadPlan(context.Background(), "plan.json", "0000000", []byte(planJSON), tasks); err != nil {
		w.t.Fatalf("plan: %v", err)
	}
}

// MergeQueue writes the merge queue record under the world's lease.
func (w *World) MergeQueue(items ...bus.MergeItem) {
	w.t.Helper()
	rec := bus.MergeQueueRecord{Source: "github", Base: "dev", Items: items}
	if err := w.Bus.FencedPutMergeQueue(context.Background(), leaseToken, rec); err != nil {
		w.t.Fatalf("merge queue: %v", err)
	}
}

// CIHist records CI results per head under the world's lease.
func (w *World) CIHist(es ...bus.CIHistEntry) {
	w.t.Helper()
	if _, err := w.Bus.FencedCIHistPut(context.Background(), leaseToken, es); err != nil {
		w.t.Fatalf("cihist: %v", err)
	}
}

// ReportToPerson is a report from agent addressed to the person.
func (w *World) ReportToPerson(agent, msg string) string {
	w.t.Helper()
	id, err := w.Bus.ReportTo(context.Background(), agent, "report", msg, []string{person})
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

// Cmds are the cmd stream's entries after id ("0" for all).
func (w *World) Cmds(after string) []redis.XMessage {
	w.t.Helper()
	ms, err := w.R.XRange(context.Background(), w.Project+":cmd", "("+after, "+").Result()
	if after == "0" || after == "" {
		ms, err = w.R.XRange(context.Background(), w.Project+":cmd", "-", "+").Result()
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return ms
}

// LastCmdID is the cmd stream's newest id ("0" when empty).
func (w *World) LastCmdID() string {
	w.t.Helper()
	ms, err := w.R.XRevRangeN(context.Background(), w.Project+":cmd", "+", "-", 1).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	if len(ms) == 0 {
		return "0"
	}
	return ms[0].ID
}

// SentBy are the cmd entries after id that the person wrote (busmon's sends).
func (w *World) SentBy(after string) []redis.XMessage {
	var out []redis.XMessage
	for _, m := range w.Cmds(after) {
		if m.Values["from"] == person {
			out = append(out, m)
		}
	}
	return out
}

// AskAnswers are the answer fields recorded on an ask.
func (w *World) AskAnswers(id string) map[string]string {
	w.t.Helper()
	all, err := w.R.HGetAll(context.Background(), bus.AsksKey(w.Project)).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	out := map[string]string{}
	for k, v := range all {
		if strings.HasPrefix(k, id+"|a|") {
			out[k] = v
		}
	}
	return out
}

// Accepted is a tracked request from master that owner accepted. Its text is the
// task's id: from uxB2 a card's title is its request's first line, so a test
// finds the card by the same name before and after.
func (w *World) Accepted(task, owner string) {
	w.t.Helper()
	w.Request(task, owner, task)
	if err := w.Bus.AcceptRequest(context.Background(), task, owner); err != nil {
		w.t.Fatalf("accept %s: %v", task, err)
	}
}

// InReview is an accepted request its owner put in review on its branch.
func (w *World) InReview(task, owner string) {
	w.t.Helper()
	w.Accepted(task, owner)
	if err := w.Bus.ReviewRequest(context.Background(), task, owner, owner+"/"+task, "review "+task); err != nil {
		w.t.Fatalf("review %s: %v", task, err)
	}
}

// BlockedReq is a tracked request its owner blocked, with reason.
func (w *World) BlockedReq(task, owner, reason string) {
	w.t.Helper()
	w.Request(task, owner, task)
	if err := w.Bus.BlockRequest(context.Background(), task, owner, reason); err != nil {
		w.t.Fatalf("block %s: %v", task, err)
	}
}

// askDef is a one-question ask from an agent with two options, the first
// recommended; its title and task are name, so the card it makes shows it.
func askDef(from, name, question string) bus.AskDef {
	return bus.AskDef{From: from, Title: name, Questions: []bus.AskQuestion{{
		ID: "q1", Header: name, Question: question,
		Options: []bus.AskOption{{Label: "yes", Description: "do it", Recommended: true}, {Label: "no", Description: "leave it"}},
	}}}
}

// Agentbus runs the agentbus built from this checkout as agent, on the
// world's project and broker, and returns its combined output.
func (w *World) Agentbus(agent string, args ...string) string {
	w.t.Helper()
	bin := filepath.Join(filepath.Dir(binary(w.t)), "agentbus")
	c := exec.Command(bin, append([]string{"--project", w.Project}, args...)...)
	c.Env = append(w.Env(), "AGENT_BUS_AGENT="+agent, "AGENT_BUS_PROJECT="+w.Project)
	c.Dir = repoRoot(w.t) // a verdict's --head must be a commit of this checkout
	out, err := c.CombinedOutput()
	if err != nil {
		w.t.Fatalf("agentbus %v as %s: %v\n%s", args, agent, err, out)
	}
	return string(out)
}

// PatchRequest sets fields of a tracked request's record (a fixture holding
// exactly the facts a test names: branch, commit, closed_on_merge, accepted_at…).
func (w *World) PatchRequest(task string, fields map[string]any) {
	w.t.Helper()
	ctx := context.Background()
	key := bus.BoardKey(w.Project)
	raw, err := w.R.HGet(ctx, key, task).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	var e map[string]any
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		w.t.Fatal(err)
	}
	req, ok := e["request"].(map[string]any)
	if !ok {
		w.t.Fatalf("%s is not a tracked request", task)
	}
	for k, v := range fields {
		if v == nil {
			delete(req, k)
			continue
		}
		req[k] = v
	}
	if st, ok := fields["$state"]; ok {
		delete(req, "$state")
		e["state"] = st
	}
	v, _ := json.Marshal(e)
	if err := w.R.HSet(ctx, key, task, string(v)).Err(); err != nil {
		w.t.Fatal(err)
	}
}

// AgentbusErr is Agentbus that returns the output and error instead of failing.
func (w *World) AgentbusErr(agent string, args ...string) (string, error) {
	bin := filepath.Join(filepath.Dir(binary(w.t)), "agentbus")
	c := exec.Command(bin, append([]string{"--project", w.Project}, args...)...)
	c.Env = append(w.Env(), "AGENT_BUS_AGENT="+agent, "AGENT_BUS_PROJECT="+w.Project)
	c.Dir = repoRoot(w.t)
	out, err := c.CombinedOutput()
	return string(out), err
}
