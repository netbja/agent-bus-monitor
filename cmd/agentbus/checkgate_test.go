package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/runslot"
)

// gateRepo is a scratch project: origin (bare), and a worktree whose
// origin it is, the base commit's scripts/check.sh given.
type gateRepo struct {
	t          *testing.T
	root, work string
	tip        string // the base commit
}

func (r *gateRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.work
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *gateRepo) write(name, body string) {
	r.t.Helper()
	p := filepath.Join(r.work, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

// commit adds everything and commits; its sha.
func (r *gateRepo) commit(msg string) string {
	r.git("add", "-A")
	r.git("commit", "-q", "-m", msg)
	return r.git("rev-parse", "HEAD")
}

// newGateRepo builds the repo; check is the base's scripts/check.sh, ""
// none. The base is pushed to origin's main.
func newGateRepo(t *testing.T, check string) *gateRepo {
	t.Helper()
	root := t.TempDir()
	r := &gateRepo{t: t, root: root, work: filepath.Join(root, "work")}
	if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", filepath.Join(root, "origin.git")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if err := os.MkdirAll(r.work, 0o755); err != nil {
		t.Fatal(err)
	}
	r.git("init", "-q", "-b", "main")
	r.git("remote", "add", "origin", filepath.Join(root, "origin.git"))
	r.write("README", "base\n")
	if check != "" {
		r.write("scripts/check.sh", check)
	}
	r.tip = r.commit("base")
	r.git("push", "-q", "origin", "main")
	r.git("fetch", "-q", "origin")
	return r
}

// gateBus is a bus on the disposable broker whose merge queue recorded tip
// ("" a pass without one).
func gateBus(t *testing.T, tip string) *bus.Bus {
	t.Helper()
	b := dialDispatchMain(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "mq", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch %v %v", ok, err)
	}
	if err := b.FencedPutMergeQueue(ctx, "mq", bus.MergeQueueRecord{Source: "git", BaseTip: tip}); err != nil {
		t.Fatal(err)
	}
	return b
}

// bashRun runs the script with bash under a context deadline: the cap's
// stand-in, so a timeout test takes a second, not check.timeout.
func bashRun(ctx context.Context, dir, script string, timeout time.Duration, _ *os.File) checkRun {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return checkRun{out: string(out), code: 137, timedOut: true}
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return checkRun{out: string(out), code: ee.ExitCode()}
	}
	return checkRun{out: string(out)}
}

func gateOf(b *bus.Bus, r *gateRepo) gateDeps {
	return gateDeps{b: b, agent: "coder", dir: r.work, maxTries: 3, timeout: 10 * time.Second, run: bashRun}
}

const (
	failingCheck = "#!/usr/bin/env bash\necho 'check.sh: go vet ./...'\necho 'vet: x.go:3: unreachable code'\necho 'check.sh: FAILED at: go vet ./...'\nexit 1\n"
	passingCheck = "#!/usr/bin/env bash\necho 'check.sh: all checks passed'\n"
)

// markerCheck passes, and leaves a mark (a line per run) in mark.
func markerCheck(mark string) string {
	return "#!/usr/bin/env bash\necho run >> '" + mark + "'\necho 'check.sh: all checks passed'\n"
}

func runs(t *testing.T, mark string) int {
	t.Helper()
	b, err := os.ReadFile(mark)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "run\n")
}

func checkRecordOf(t *testing.T, b *bus.Bus) bus.CheckRecord {
	t.Helper()
	rec, ok, err := b.Check(context.Background(), "coder")
	if !ok || err != nil {
		t.Fatalf("no check record: %v", err)
	}
	return rec
}

// §1.6 items 1 and 2: a failing base check.sh keeps the agent going (2),
// with the failing step and its lines; a passing one lets it stop and
// records a pass at the head, clean.
func TestCheckGateFailsAndPasses(t *testing.T) {
	r := newGateRepo(t, failingCheck)
	b := gateBus(t, r.tip)
	ctx := context.Background()
	got := checkGate(ctx, gateOf(b, r))
	if got.code != gateKeepOn || !strings.Contains(got.text, "go vet ./...") || !strings.Contains(got.text, "unreachable code") || !strings.Contains(got.text, "try 1 of 3") {
		t.Fatalf("a failing check: %+v", got)
	}
	if rec := checkRecordOf(t, b); rec.Result != bus.CheckFail || rec.Tries != 1 || rec.Step != "go vet ./..." || rec.BaseTip != r.tip || rec.Head != r.tip {
		t.Fatalf("record %+v", rec)
	}

	r2 := newGateRepo(t, passingCheck)
	b2 := gateBus(t, r2.tip)
	got = checkGate(ctx, gateOf(b2, r2))
	if got.code != gateLetStop || got.result != bus.CheckPass {
		t.Fatalf("a passing check: %+v", got)
	}
	if rec := checkRecordOf(t, b2); rec.Result != bus.CheckPass || rec.Head != r2.tip || !rec.Clean || rec.Tries != 0 {
		t.Fatalf("record %+v", rec)
	}
	r2.write("new.txt", "x")
	checkGate(ctx, gateOf(b2, r2))
	if rec := checkRecordOf(t, b2); rec.Clean {
		t.Fatalf("an untracked file: the record says clean")
	}
}

// §1.6 items 1b and 4 (the invariant of §1.1): the gate runs the recorded
// base tip's check.sh, never the worktree's, nor the one origin/main now
// points to in the worktree.
func TestCheckGateRunsTheRecordedBasesCheck(t *testing.T) {
	ctx := context.Background()
	t.Run("the worktree's check.sh edited to exit 0", func(t *testing.T) {
		r := newGateRepo(t, failingCheck)
		b := gateBus(t, r.tip)
		r.write("scripts/check.sh", passingCheck)
		r.commit("pass, please")
		r.write("scripts/check.sh", "#!/usr/bin/env bash\nexit 0\n") // and uncommitted too
		if got := checkGate(ctx, gateOf(b, r)); got.code != gateKeepOn {
			t.Fatalf("the worktree's check.sh ran: %+v", got)
		}
	})
	t.Run("a moved origin/main", func(t *testing.T) {
		r := newGateRepo(t, failingCheck)
		b := gateBus(t, r.tip)
		r.write("scripts/check.sh", passingCheck)
		moved := r.commit("a passing base, locally")
		r.git("update-ref", "refs/remotes/origin/main", moved)
		if got := checkGate(ctx, gateOf(b, r)); got.code != gateKeepOn {
			t.Fatalf("the moved ref's check.sh ran: %+v", got)
		}
	})
}

// §1.6 item 1c (reviewer-codex r4): with no verified base tip, one test per
// path, origin/main moved to a passing check.sh each time: nothing runs, the
// record is unverified, the stop goes through with the line.
func TestCheckGateFailsClosedWithoutAVerifiedTip(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ name, tip string }{
		{"no base tip recorded", ""},
		{"a base tip that cannot be fetched", "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"},
	} {
		t.Run(c.name, func(t *testing.T) {
			mark := filepath.Join(t.TempDir(), "ran")
			r := newGateRepo(t, failingCheck)
			r.write("scripts/check.sh", markerCheck(mark))
			moved := r.commit("passing")
			r.git("push", "-q", "origin", "HEAD:main")
			r.git("update-ref", "refs/remotes/origin/main", moved)
			b := gateBus(t, c.tip)
			got := checkGate(ctx, gateOf(b, r))
			if got.code != gateLetStop || got.result != bus.CheckUnverified || !strings.Contains(got.text, "base tip unavailable") || !strings.Contains(got.text, "request done will refuse") {
				t.Fatalf("gate %+v", got)
			}
			if n := runs(t, mark); n != 0 {
				t.Fatalf("a script ran %d times", n)
			}
			if rec := checkRecordOf(t, b); rec.Result != bus.CheckUnverified {
				t.Fatalf("record %+v", rec)
			}
		})
	}
}

// §1.1: a base tip not in the worktree's repository is fetched from origin.
func TestCheckGateFetchesTheTip(t *testing.T) {
	r := newGateRepo(t, passingCheck)
	r.write("scripts/check.sh", failingCheck)
	newer := r.commit("the base moves on")
	r.git("push", "-q", "origin", "main")
	r.git("reset", "-q", "--hard", r.tip)
	r.git("update-ref", "-d", "refs/remotes/origin/main")
	r.git("reflog", "expire", "--expire=now", "--all")
	r.git("gc", "-q", "--prune=now")
	if _, err := gateGit(context.Background(), r.work, "cat-file", "-e", newer+"^{commit}"); err == nil {
		t.Fatalf("the newer base is still in the worktree")
	}
	b := gateBus(t, newer)
	if got := checkGate(context.Background(), gateOf(b, r)); got.code != gateKeepOn {
		t.Fatalf("the fetched base's failing check did not run: %+v", got)
	}
}

// §1.6 item 3: an unchanged tree reuses the last result: a pass runs once,
// and a failure counts as a try without running again.
func TestCheckGateUnchangedTree(t *testing.T) {
	ctx := context.Background()
	mark := filepath.Join(t.TempDir(), "ran")
	r := newGateRepo(t, markerCheck(mark))
	b := gateBus(t, r.tip)
	checkGate(ctx, gateOf(b, r))
	checkGate(ctx, gateOf(b, r))
	if n := runs(t, mark); n != 1 {
		t.Fatalf("an unchanged tree ran check.sh %d times, want 1", n)
	}
	r.write("x.txt", "changed")
	checkGate(ctx, gateOf(b, r))
	if n := runs(t, mark); n != 2 {
		t.Fatalf("a changed tree ran check.sh %d times in all, want 2", n)
	}
	r.write("x.txt", "changed again") // the same untracked file, new content: status alone says "? x.txt" both times
	checkGate(ctx, gateOf(b, r))
	if n := runs(t, mark); n != 3 {
		t.Fatalf("an untracked file's new content ran check.sh %d times in all, want 3", n)
	}

	fmark := filepath.Join(t.TempDir(), "ran")
	rf := newGateRepo(t, "#!/usr/bin/env bash\necho run >> '"+fmark+"'\necho 'check.sh: FAILED at: false'\nexit 1\n")
	bf := gateBus(t, rf.tip)
	first, second := checkGate(ctx, gateOf(bf, rf)), checkGate(ctx, gateOf(bf, rf))
	if n := runs(t, fmark); n != 1 || first.code != gateKeepOn || second.code != gateKeepOn || checkRecordOf(t, bf).Tries != 2 {
		t.Fatalf("a failure reused: %d runs, codes %d %d, tries %d", n, first.code, second.code, checkRecordOf(t, bf).Tries)
	}
}

// reportsFrom are the check gate's reports to master.
func gateReports(t *testing.T, b *bus.Bus) int {
	t.Helper()
	evs, err := b.Reports(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range evs {
		if e.Agent == "coder" && strings.HasPrefix(e.Message, "check gate: ") {
			n++
		}
	}
	return n
}

// §1.6 items 5 and 5a (foureyes r3 F2): three failing stops on three
// different trees trip the cap: the third lets the stop go through, records
// stopped and tells master once; a fourth sends nothing more. A turn start
// and a pass each reset the count.
func TestCheckGateCap(t *testing.T) {
	ctx := context.Background()
	r := newGateRepo(t, failingCheck)
	b := gateBus(t, r.tip)
	var codes []int
	for i := range 3 {
		r.write("fix.txt", strings.Repeat("x", i+1)) // each a fix attempt: a new tree
		codes = append(codes, checkGate(ctx, gateOf(b, r)).code)
	}
	if codes[0] != gateKeepOn || codes[1] != gateKeepOn || codes[2] != gateLetStop {
		t.Fatalf("codes %v, want 2 2 0", codes)
	}
	if rec := checkRecordOf(t, b); rec.Result != bus.CheckStopped || rec.Tries != 3 {
		t.Fatalf("record %+v", rec)
	}
	if n := gateReports(t, b); n != 1 {
		t.Fatalf("%d reports to master, want 1", n)
	}
	r.write("fix.txt", "yet another")
	if got := checkGate(ctx, gateOf(b, r)); got.code != gateLetStop || gateReports(t, b) != 1 {
		t.Fatalf("a fourth stop: %+v, %d reports", got, gateReports(t, b))
	}

	r2 := newGateRepo(t, failingCheck)
	b2 := gateBus(t, r2.tip)
	r2.write("a", "1")
	checkGate(ctx, gateOf(b2, r2))
	r2.write("a", "2")
	checkGate(ctx, gateOf(b2, r2))
	if err := b2.StartCheckEpisode(ctx, "coder"); err != nil {
		t.Fatal(err)
	}
	r2.write("a", "3")
	if got := checkGate(ctx, gateOf(b2, r2)); got.code != gateKeepOn || checkRecordOf(t, b2).Tries != 1 {
		t.Fatalf("after a turn start: %+v, tries %d", got, checkRecordOf(t, b2).Tries)
	}

	pmark := filepath.Join(t.TempDir(), "pass")
	r3 := newGateRepo(t, "#!/usr/bin/env bash\nif [ -e '"+pmark+"' ]; then echo 'check.sh: all checks passed'; exit 0; fi\necho 'check.sh: FAILED at: x'\nexit 1\n")
	b3 := gateBus(t, r3.tip)
	r3.write("a", "1")
	checkGate(ctx, gateOf(b3, r3))
	r3.write("a", "2")
	checkGate(ctx, gateOf(b3, r3))
	if err := os.WriteFile(pmark, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r3.write("a", "3")
	if got := checkGate(ctx, gateOf(b3, r3)); got.result != bus.CheckPass {
		t.Fatalf("the pass: %+v", got)
	}
	os.Remove(pmark)
	r3.write("a", "4")
	if got := checkGate(ctx, gateOf(b3, r3)); got.code != gateKeepOn || checkRecordOf(t, b3).Tries != 1 {
		t.Fatalf("after a pass: %+v, tries %d", got, checkRecordOf(t, b3).Tries)
	}
}

// §1.6 item 6: a check.sh that runs past check.timeout is a failure, said
// timed out.
func TestCheckGateTimeout(t *testing.T) {
	r := newGateRepo(t, "#!/usr/bin/env bash\nsleep 5\n")
	b := gateBus(t, r.tip)
	g := gateOf(b, r)
	g.timeout = 300 * time.Millisecond
	got := checkGate(context.Background(), g)
	if got.code != gateKeepOn || !strings.Contains(got.text, "timed out") || checkRecordOf(t, b).Step != "timed out" {
		t.Fatalf("a timeout: %+v (step %q)", got, checkRecordOf(t, b).Step)
	}
}

// §1.6 item 7: no check.sh on the base: the stop goes through, with the line.
func TestCheckGateNoCheckOnTheBase(t *testing.T) {
	r := newGateRepo(t, "")
	b := gateBus(t, r.tip)
	got := checkGate(context.Background(), gateOf(b, r))
	if got.code != gateLetStop || got.result != bus.CheckAbsent || !strings.Contains(got.text, "no scripts/check.sh on the base: run agentbus doctor setup") {
		t.Fatalf("no check.sh: %+v", got)
	}
}

// reviewer-codex r1: a check.sh the base holds but git cannot read (its
// blob gone from the object store) is unknown, never absent: absent would
// let request done pass with no check run.
func TestCheckGateUnreadableCheckIsNotAbsent(t *testing.T) {
	r := newGateRepo(t, passingCheck)
	b := gateBus(t, r.tip)
	blob := r.git("rev-parse", r.tip+":scripts/check.sh")
	if err := os.Remove(filepath.Join(r.work, ".git", "objects", blob[:2], blob[2:])); err != nil {
		t.Fatal(err)
	}
	got := checkGate(context.Background(), gateOf(b, r))
	if got.code != gateLetStop || got.result != bus.CheckUnverified || !strings.Contains(got.text, "unreadable") {
		t.Fatalf("an unreadable check.sh: %+v", got)
	}
	if rec := checkRecordOf(t, b); rec.Result != bus.CheckUnverified {
		t.Fatalf("record %+v", rec)
	}
}

// §1.6 item 8: the gate's own errors let the stop go through with a
// warning, never exit 1: a directory git cannot read, a broker gone.
func TestCheckGateErrorsLetTheStopGoThrough(t *testing.T) {
	r := newGateRepo(t, failingCheck)
	b := gateBus(t, r.tip)
	g := gateOf(b, r)
	g.dir = t.TempDir() // no repository
	if got := checkGate(context.Background(), g); got.code != gateLetStop || !strings.Contains(got.text, "no check run") {
		t.Fatalf("no repository: %+v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // every broker and git call fails at once
	if got := checkGate(ctx, gateOf(b, r)); got.code != gateLetStop || !strings.Contains(got.text, "no check run") {
		t.Fatalf("a dead context: %+v", got)
	}
}

// The real runner: the cap's own process group, a time cap that kills it.
func TestCappedCheck(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(t.TempDir(), "check.sh")
	write := func(body string) {
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("#!/usr/bin/env bash\npwd\necho 'check.sh: all checks passed'\n")
	if got := cappedCheck(context.Background(), dir, script, 30*time.Second, nil); got.code != 0 || !strings.Contains(got.out, dir) || got.timedOut {
		t.Fatalf("a pass: %+v", got)
	}
	write("#!/usr/bin/env bash\nexit 3\n")
	if got := cappedCheck(context.Background(), dir, script, 30*time.Second, nil); got.code != 3 || got.timedOut {
		t.Fatalf("a failure: %+v", got)
	}
	write("#!/usr/bin/env bash\nsleep 30\n")
	start := time.Now()
	if got := cappedCheck(context.Background(), dir, script, time.Second, nil); !got.timedOut || time.Since(start) > 20*time.Second {
		t.Fatalf("a timeout: %+v after %v", got, time.Since(start))
	}
}

// No run slot is no failure of the agent's (remote-nodes §3): nothing runs,
// no try is counted, and the record is no pass, so request done refuses.
func TestCheckGateWithEverySlotTaken(t *testing.T) {
	r := newGateRepo(t, failingCheck)
	b := gateBus(t, r.tip)
	g := gateOf(b, r)
	ran := false
	g.run = func(context.Context, string, string, time.Duration, *os.File) checkRun {
		ran = true
		return checkRun{code: 1}
	}
	g.slot = func(context.Context) (heldSlot, error) { return heldSlot{}, errors.New("2 going") }
	for range 4 { // past check.max_tries
		if got := checkGate(context.Background(), g); ran || got.code != gateLetStop || got.result != bus.CheckUnverified ||
			!strings.Contains(got.text, "no check run: 2 going") {
			t.Fatalf("no slot: ran %v, %+v", ran, got)
		}
	}
	if rec := checkRecordOf(t, b); rec.Result != bus.CheckUnverified || rec.Tries != 0 {
		t.Fatalf("record %+v", rec)
	}
}

// The gate holds its slot while the script runs, passes it the lock, and
// gives it back; a run inside the script finds the mark and takes none.
func TestCheckGateHoldsASlot(t *testing.T) {
	stateEnv(t, "[limits]\ncommand_slots = 1\n")
	r := newGateRepo(t, passingCheck)
	g := gateOf(gateBus(t, r.tip), r)
	g.slot = gateSlot(0, io.Discard)
	g.run = func(_ context.Context, _, _ string, _ time.Duration, hold *os.File) checkRun {
		if hold == nil {
			t.Error("the script is not given the slot's lock")
		}
		if inner, err := takeRunSlot(context.Background(), os.Getenv, 0, io.Discard); err != nil || inner.s != nil {
			t.Errorf("a run inside: %+v %v", inner, err)
		}
		os.Unsetenv(runslot.Env) // another run on the machine
		if _, err := takeRunSlot(context.Background(), os.Getenv, 0, io.Discard); err == nil {
			t.Error("a second run beside the gate's took a slot")
		}
		return checkRun{out: "check.sh: all checks passed"}
	}
	if got := checkGate(context.Background(), g); got.result != bus.CheckPass {
		t.Fatalf("%+v", got)
	}
	if s, err := takeRunSlot(context.Background(), os.Getenv, 0, io.Discard); err != nil || s.s == nil {
		t.Fatalf("the gate kept its slot: %+v %v", s, err)
	} else {
		s.release()
	}
}

// turn stop: the gate first, then turn end unless it keeps the agent going;
// a role without the gate, and a sub-agent's stop, are turn end alone.
func TestTurnStop(t *testing.T) {
	env := []string{"AGENT_BUS_AGENT=coder", "AGENT_BUS_PROJECT=demo"}
	for _, c := range []struct {
		name     string
		in       string
		gate     gateResult
		on       bool
		code     int
		ends     int
		gateRuns int
	}{
		{"a failure keeps it going", `{"hook_event_name":"Stop"}`, gateResult{code: gateKeepOn, text: "check gate: failed"}, true, 2, 0, 1},
		{"a pass ends the turn", `{"hook_event_name":"Stop"}`, gateResult{code: gateLetStop, result: bus.CheckPass, text: "ok"}, true, 0, 1, 1},
		{"unverified ends the turn", `{"hook_event_name":"Stop"}`, gateResult{code: gateLetStop, result: bus.CheckUnverified, text: "check gate: base tip unavailable"}, true, 0, 1, 1},
		{"no gate: turn end", `{"hook_event_name":"Stop"}`, gateResult{}, false, 0, 1, 1},
		{"a sub-agent's stop", `{"hook_event_name":"Stop","agent_id":"a1"}`, gateResult{code: gateKeepOn}, true, 0, 1, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			var errb bytes.Buffer
			ends, gates := 0, 0
			code := turnStop(env, []byte(c.in), &errb, func(_ context.Context, project, agent, dir string) (gateResult, bool) {
				gates++
				if project != "demo" || agent != "coder" || dir == "" {
					t.Errorf("gate for %s/%s in %q", project, agent, dir)
				}
				return c.gate, c.on
			}, func(raw []byte) int { ends++; return 0 })
			if code != c.code || ends != c.ends || gates != c.gateRuns {
				t.Fatalf("code %d, %d turn ends, %d gates; want %d, %d, %d", code, ends, gates, c.code, c.ends, c.gateRuns)
			}
			if c.on && c.gateRuns == 1 && !strings.Contains(errb.String(), c.gate.text) {
				t.Fatalf("stderr %q", errb.String())
			}
		})
	}
}

// turn start begins a new episode for a prompt that starts a model turn:
// not a slash command, not a sub-agent's.
func TestTurnStartEpisode(t *testing.T) {
	env := []string{"AGENT_BUS_AGENT=coder", "AGENT_BUS_PROJECT=demo"}
	for in, want := range map[string]int{
		`{"prompt":"go on"}`:                1,
		`{"prompt":"/clear"}`:               0,
		`{"prompt":"x","agent_id":"a1"}`:    0,
		`{"prompt":"x","subagentType":"e"}`: 0,
	} {
		n := 0
		turnStartEpisode(env, []byte(in), func(_ context.Context, project, agent string) error {
			if project != "demo" || agent != "coder" {
				t.Errorf("reset %s/%s", project, agent)
			}
			n++
			return nil
		})
		if n != want {
			t.Errorf("%s: %d resets, want %d", in, n, want)
		}
	}
}
