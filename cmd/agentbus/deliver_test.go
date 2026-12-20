package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/netbja/agent-bus-monitor/review"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
	"github.com/netbja/agent-bus-monitor/setup"
)

const (
	dlvH   = "1111111111111111111111111111111111111111"
	dlvOld = "2222222222222222222222222222222222222222"
)

// deliverRunner answers only the commands a test expects (keys "name
// arg...", a --body-file path written <file>); any other fails the test.
type deliverRunner struct {
	t     *testing.T
	paths map[string]string
	cmds  map[string]dlvOut
	outs  map[string][]dlvOut // successive answers, overriding cmds
	ran   []string
	cmd   []setup.Cmd
	body  string      // the body file's content when gh read it
	mode  os.FileMode // and its mode
	file  string
}

type dlvOut struct {
	out string
	err error
}

func (f *deliverRunner) LookPath(name string) (string, error) {
	if p, ok := f.paths[name]; ok {
		return p, nil
	}
	return "", errors.New("not found")
}

func (f *deliverRunner) Run(_ context.Context, c setup.Cmd) ([]byte, error) {
	args := slices.Clone(c.Args)
	for i := range args {
		if i > 0 && args[i-1] == "--body-file" {
			f.file = args[i]
			if b, err := os.ReadFile(args[i]); err == nil {
				f.body = string(b)
			}
			if st, err := os.Stat(args[i]); err == nil {
				f.mode = st.Mode().Perm()
			}
			args[i] = "<file>"
		}
	}
	key := strings.Join(append([]string{c.Name}, args...), " ")
	f.ran = append(f.ran, key)
	f.cmd = append(f.cmd, c)
	r, ok := f.cmds[key]
	if q := f.outs[key]; len(q) > 0 {
		r, ok, f.outs[key] = q[0], true, q[1:]
	}
	if !ok {
		f.t.Fatalf("unexpected command: %s", key)
	}
	return []byte(r.out), r.err
}

func (f *deliverRunner) did(prefix string) bool {
	for _, k := range f.ran {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

type deliverWorld struct {
	r        *deliverRunner
	deps     deliverDeps
	verdicts []bus.Verdict
	plan     *plan.File
	settings map[string]string
	linkedPR map[string]int
	linkRef  map[string]string
	linkErr  error
	reports  []string
	subject  string
	marked   int      // MarkDue calls (merge-popup-setting)
	traces   []string // Trace messages: a delivery with one approval
}

var errExit1 = errors.New("exit status 1")

// newDeliverWorld: branch coder/x at dlvH, two commits ahead of origin's main,
// origin on GitHub, approved on dlvH by both reviewers, gh present and logged in.
func newDeliverWorld(t *testing.T, origin string) *deliverWorld {
	w := &deliverWorld{
		settings: map[string]string{"delivery.forge": "auto", "delivery.base": "main"},
		linkedPR: map[string]int{}, linkRef: map[string]string{},
		verdicts: []bus.Verdict{{ID: "1-0", Subject: "coder/x", Author: "coder", Reviewer: "reviewer-codex",
			Decision: "approve", Message: "no finding", Ref: "dml0", Head: dlvH, TS: 1793599000000},
			{ID: "2-0", Subject: "coder/x", Author: "coder", Reviewer: "foureyes",
				Decision: "approve", Message: "looks right\nmore", Ref: "dml1", Head: dlvH, TS: 1793600000000}},
	}
	w.r = &deliverRunner{t: t, paths: map[string]string{"gh": "/bin/gh", "glab": "/bin/glab"}, outs: map[string][]dlvOut{},
		cmds: map[string]dlvOut{
			"git rev-parse --verify --quiet refs/heads/coder/x^{commit}":            {out: dlvH + "\n"},
			"git remote get-url origin":                                             {out: origin + "\n"},
			"git remote get-url --push origin":                                      {out: origin + "\n"},
			"git fetch origin +refs/heads/main:refs/remotes/origin/main":            {},
			"git rev-list --count refs/remotes/origin/main.." + dlvH:                {out: "2\n"},
			"git log --reverse --format=%H%x09%s refs/remotes/origin/main.." + dlvH: {out: "aaaaaaaa1\tfirst change\n" + dlvH + "\tsecond change\n"},
			"git rev-list --count refs/heads/main.." + dlvH:                         {out: "2\n"},
			"git log --reverse --format=%H%x09%s refs/heads/main.." + dlvH:          {out: "aaaaaaaa1\tfirst change\n" + dlvH + "\tsecond change\n"},
			"git push origin " + dlvH + ":refs/heads/coder/x":                       {},
			"git merge-base refs/remotes/origin/main " + dlvH:                       {out: dlvMB + "\n"},
			"git merge-base refs/heads/main " + dlvH:                                {out: dlvMB + "\n"},
			"git diff --no-renames --numstat -z " + dlvMB + " " + dlvH:              {out: "10\t2\tcmd/busmon/x.go\x00"},
			// claude-bp §2.3: the base has no guardrail list, so the floor alone
			"git ls-tree refs/remotes/origin/main -- .agentbus/guardrails": {},
			"git ls-tree refs/heads/main -- .agentbus/guardrails":          {},
			"gh auth status": {},
			"gh pr create --base main --head coder/x --title first change --body-file <file>": {out: "https://github.com/o/r/pull/12\n"},
			"glab auth status": {},
		}}
	w.r.outs["gh pr view coder/x --json number,url,state"] = []dlvOut{{err: errExit1},
		{out: `{"number":12,"url":"https://github.com/o/r/pull/12","state":"OPEN"}`}}
	w.deps = deliverDeps{
		Run: w.r, Dir: t.TempDir(), TempDir: t.TempDir(),
		Setting: func(n string) string { return w.settings[n] },
		Verdicts: func(_ context.Context, s string) ([]bus.Verdict, error) {
			w.subject = s
			return w.verdicts, nil
		},
		Plan: func(context.Context) (plan.File, bool, error) {
			if w.plan == nil {
				return plan.File{}, false, nil
			}
			return *w.plan, true, nil
		},
		LinkPR:  func(_ context.Context, task string, n int) error { w.linkedPR[task] = n; return w.linkErr },
		LinkRef: func(_ context.Context, task, ref string) error { w.linkRef[task] = ref; return w.linkErr },
		MarkDue: func(context.Context) error { w.marked++; return nil },
		Trace:   func(_ context.Context, msg string) error { w.traces = append(w.traces, msg); return nil },
		// the tests of before run under review.depth = off, two approvals
		// everywhere (claude-bp §3.3); depthWorld sets paths
		Policy: func() (smallPolicy, error) { p := defaultPolicy; p.Depth = review.DepthOff; return p, nil },
	}
	return w
}

func (w *deliverWorld) run(self string, args ...string) (int, string, string) {
	var out, errw bytes.Buffer
	code := runDeliver(context.Background(), w.deps, self, args, &out, &errw)
	return code, out.String(), errw.String()
}

func TestDeliverGitHubOpensAPullRequestOnTheApprovedHead(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	code, out, errw := w.run("master", "coder/x", "--task", "t1")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	want := []string{
		"git rev-parse --verify --quiet refs/heads/coder/x^{commit}",
		"git remote get-url origin",
		"git remote get-url --push origin",
		"git fetch origin +refs/heads/main:refs/remotes/origin/main",
		"git rev-list --count refs/remotes/origin/main.." + dlvH,
		"git log --reverse --format=%H%x09%s refs/remotes/origin/main.." + dlvH,
		"git push origin " + dlvH + ":refs/heads/coder/x",
		"gh auth status",
		"gh pr view coder/x --json number,url,state",
		"gh pr create --base main --head coder/x --title first change --body-file <file>",
		"gh pr view coder/x --json number,url,state",
	}
	if !slices.Equal(w.r.ran, want) {
		t.Fatalf("commands:\n%s\nwant:\n%s", strings.Join(w.r.ran, "\n"), strings.Join(want, "\n"))
	}
	if w.linkedPR["t1"] != 12 {
		t.Errorf("plan link = %v, want t1 -> 12", w.linkedPR)
	}
	if !strings.Contains(out, "delivered coder/x: https://github.com/o/r/pull/12") {
		t.Errorf("stdout = %q", out)
	}
	if w.r.mode != 0o600 {
		t.Errorf("body file mode %v, want 0600", w.r.mode)
	}
	if _, err := os.Stat(w.r.file); !os.IsNotExist(err) {
		t.Errorf("body file %s left behind", w.r.file)
	}
	for _, s := range []string{"first change\n", "## Commits", "- `aaaaaaa` first change", "- `1111111` second change",
		"## 4-eyes", "approved by foureyes", "on `" + dlvH + "` (`dml1`): looks right", "agentbus deliver"} {
		if !strings.Contains(w.r.body, s) {
			t.Errorf("body lacks %q:\n%s", s, w.r.body)
		}
	}
	if strings.Contains(w.r.body, "more") {
		t.Errorf("body carries more than a verdict's first line:\n%s", w.r.body)
	}
}

// verdict-inconclusive §1 as a regression: both reviewers approved the head,
// then reviewer-codex's re-run was refused by its sandbox and recorded
// inconclusive. deliver still finds the two current approvers.
func TestDeliverAfterAnInconclusiveReRun(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	ap := func(rev, decision string) bus.Verdict {
		return bus.Verdict{Subject: "coder/x", Author: "coder", Reviewer: rev, Decision: decision, Head: dlvH, Message: rev + " " + decision}
	}
	w.verdicts = []bus.Verdict{ap("foureyes", "approve"), ap("reviewer-codex", "approve"), ap("reviewer-codex", bus.Inconclusive)}
	code, _, errw := w.run("master", "coder/x")
	if code != 0 || !w.r.did("git push") {
		t.Fatalf("exit %d: %s", code, errw)
	}
	for _, s := range []string{"approved by foureyes", "reviewer-codex"} {
		if !strings.Contains(w.r.body, s) {
			t.Errorf("body lacks %q:\n%s", s, w.r.body)
		}
	}
	// An inconclusive is no approve either: one approver and the other's
	// inconclusive are refused.
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	w.verdicts = []bus.Verdict{ap("foureyes", "approve"), ap("reviewer-codex", bus.Inconclusive)}
	if code, _, _ := w.run("master", "coder/x"); code == 0 || w.r.did("git push") {
		t.Fatalf("one approver and an inconclusive delivered: %d", code)
	}
}

// Every refusal of the 4-eyes proof happens before anything is pushed.
func TestDeliverRefusesWithoutAnApprovalOnTheHead(t *testing.T) {
	ap := func(rev, head string) bus.Verdict {
		return bus.Verdict{Subject: "coder/x", Author: "coder", Reviewer: rev, Decision: "approve", Head: head}
	}
	rej := bus.Verdict{Subject: "coder/x", Author: "coder", Reviewer: "foureyes", Decision: "reject"}
	cases := map[string][]bus.Verdict{
		"none": nil,
		// A commit added after the approval, whatever its committer date
		// says: its SHA is not the approved one.
		"approved on an older head": {ap("foureyes", dlvOld)},
		"approved without --head":   {ap("foureyes", "")},
		"a self-approval only":      {ap("coder", dlvH)},
		"rejected after":            {ap("foureyes", dlvH), rej},
		"newest approve on another": {ap("foureyes", dlvH), ap("reviewer-codex", dlvOld)},
	}
	for name, vs := range cases {
		t.Run(name, func(t *testing.T) {
			w := newDeliverWorld(t, "git@github.com:o/r.git")
			w.verdicts = vs
			code, _, errw := w.run("master", "coder/x")
			if code != 3 {
				t.Fatalf("exit %d, want 3: %s", code, errw)
			}
			if w.r.did("git push") || w.r.did("gh ") {
				t.Errorf("ran %v", w.r.ran)
			}
			if !strings.Contains(errw, "coder/x") || !strings.Contains(errw, dlvH) {
				t.Errorf("refusal names neither subject nor head: %q", errw)
			}
		})
	}
}

func TestDeliverRefusesABranchNotAheadOfOriginsBase(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.r.cmds["git rev-list --count refs/remotes/origin/main.."+dlvH] = dlvOut{out: "0\n"}
	if code, _, errw := w.run("master", "coder/x"); code != 1 || !strings.Contains(errw, "not ahead") {
		t.Fatalf("exit %d: %q", code, errw)
	}
	if w.r.did("git push") {
		t.Error("pushed")
	}
}

func TestDeliverRefusesAnAbsentBranch(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.r.cmds["git rev-parse --verify --quiet refs/heads/coder/x^{commit}"] = dlvOut{err: errExit1}
	if code, _, _ := w.run("master", "coder/x"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if len(w.r.ran) != 1 {
		t.Errorf("ran %v", w.r.ran)
	}
}

func TestDeliverStopsWhenTheBaseCannotBeFetched(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.r.cmds["git fetch origin +refs/heads/main:refs/remotes/origin/main"] = dlvOut{err: errExit1}
	if code, _, errw := w.run("master", "coder/x"); code != 1 || !strings.Contains(errw, "cannot read origin/main") {
		t.Fatalf("exit %d: %q", code, errw)
	}
}

func TestDeliverReusesAnOpenPullRequest(t *testing.T) {
	w := newDeliverWorld(t, "https://github.com/o/r")
	w.r.outs["gh pr view coder/x --json number,url,state"] = []dlvOut{{out: `{"number":7,"url":"https://github.com/o/r/pull/7","state":"OPEN"}`}}
	code, out, errw := w.run("master", "coder/x", "--task", "t1")
	if code != 0 || w.r.did("gh pr create") || w.linkedPR["t1"] != 7 || !strings.Contains(out, "pull/7") {
		t.Fatalf("exit %d, ran %v, links %v, out %q, err %q", code, w.r.ran, w.linkedPR, out, errw)
	}
}

func TestDeliverLinkModeWhenGhIsAbsentOrLoggedOut(t *testing.T) {
	for name, set := range map[string]func(w *deliverWorld){
		"absent":     func(w *deliverWorld) { delete(w.r.paths, "gh") },
		"logged out": func(w *deliverWorld) { w.r.cmds["gh auth status"] = dlvOut{err: errExit1} },
		"create fails": func(w *deliverWorld) {
			w.r.cmds["gh pr create --base main --head coder/x --title first change --body-file <file>"] = dlvOut{err: errExit1}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newDeliverWorld(t, "git@github.com:o/r.git")
			set(w)
			code, out, errw := w.run("master", "coder/x", "--task", "t1")
			if code != 0 {
				t.Fatalf("exit %d: %s", code, errw)
			}
			if !w.r.did("git push origin " + dlvH) {
				t.Errorf("not pushed: %v", w.r.ran)
			}
			if !strings.Contains(out, "https://github.com/o/r/compare/main...coder/x?expand=1") {
				t.Errorf("no page: %q", out)
			}
			if w.linkRef["t1"] != "coder/x@"+dlvH {
				t.Errorf("link %v", w.linkRef)
			}
			if name != "create fails" && !strings.Contains(errw, "gh auth login") {
				t.Errorf("no login hint: %q", errw)
			}
		})
	}
}

func TestDeliverGitLabOpensAMergeRequest(t *testing.T) {
	w := newDeliverWorld(t, "git@gitlab.example.org:grp/sub/r.git")
	w.r.outs["glab mr view coder/x --output json"] = []dlvOut{{err: errExit1},
		{out: `{"iid":4,"web_url":"https://gitlab.example.org/grp/sub/r/-/merge_requests/4","state":"opened"}`}}
	w.r.cmds["glab mr create --source-branch coder/x --target-branch main --title first change --description "+
		"BODY --yes"] = dlvOut{}
	// The description is an argv: match it whatever its text.
	r := w.r
	w.deps.Run = descRunner{r}
	code, out, errw := w.run("master", "coder/x", "--task", "t1")
	if code != 0 {
		t.Fatalf("exit %d: %s (ran %v)", code, errw, r.ran)
	}
	if w.linkedPR["t1"] != 4 || !strings.Contains(out, "merge_requests/4") {
		t.Errorf("links %v, out %q", w.linkedPR, out)
	}
	if r.did("gh ") {
		t.Errorf("ran gh: %v", r.ran)
	}
}

// descRunner replaces glab's --description value with BODY before matching.
type descRunner struct{ *deliverRunner }

func (d descRunner) Run(ctx context.Context, c setup.Cmd) ([]byte, error) {
	args := slices.Clone(c.Args)
	for i := range args {
		if i > 0 && args[i-1] == "--description" {
			if !strings.Contains(args[i], "## 4-eyes") {
				d.t.Errorf("description %q", args[i])
			}
			args[i] = "BODY"
		}
	}
	c.Args = args
	return d.deliverRunner.Run(ctx, c)
}

func TestDeliverBitbucketRunsNoCLI(t *testing.T) {
	w := newDeliverWorld(t, "git@bitbucket.org:o/r.git")
	w.r.paths["bb"] = "/bin/bb"
	code, out, errw := w.run("master", "coder/x", "--task", "t1")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	for _, k := range w.r.ran {
		if !strings.HasPrefix(k, "git ") {
			t.Errorf("ran %s", k)
		}
	}
	if !strings.Contains(out, "https://bitbucket.org/o/r/pull-requests/new?source=coder%2Fx&dest=main") {
		t.Errorf("page: %q", out)
	}
	if w.linkRef["t1"] != "coder/x@"+dlvH {
		t.Errorf("link %v", w.linkRef)
	}
}

func TestDeliverLocalPushesAndFetchesNothing(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.settings["delivery.forge"] = "local"
	code, out, errw := w.run("master", "coder/x", "--task", "t1")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if w.r.did("git push") || w.r.did("git fetch") || w.r.did("gh ") {
		t.Errorf("ran %v", w.r.ran)
	}
	if !w.r.did("git rev-list --count refs/heads/main..") {
		t.Errorf("not checked against the local base: %v", w.r.ran)
	}
	if !strings.Contains(out, "git switch main && git merge --no-ff "+dlvH) {
		t.Errorf("out %q", out)
	}
	if w.linkRef["t1"] != "coder/x@"+dlvH {
		t.Errorf("link %v", w.linkRef)
	}
}

func TestDeliverRefusesASetForgeWithoutOrigin(t *testing.T) {
	w := newDeliverWorld(t, "")
	w.settings["delivery.forge"] = "gitlab"
	w.r.cmds["git remote get-url origin"] = dlvOut{err: errExit1}
	if code, _, errw := w.run("master", "coder/x"); code != 1 || !strings.Contains(errw, "delivery.forge is gitlab but there is no origin remote") {
		t.Fatalf("exit %d: %q", code, errw)
	}
}

func TestDeliverAutoWithoutOriginIsLocal(t *testing.T) {
	w := newDeliverWorld(t, "")
	w.r.cmds["git remote get-url origin"] = dlvOut{err: errExit1}
	if code, out, errw := w.run("master", "coder/x"); code != 0 || !strings.Contains(out, "git merge --no-ff") {
		t.Fatalf("exit %d: %q %q", code, out, errw)
	}
}

func TestDeliverRecordsNothingWhenThePushIsRefused(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.r.cmds["git push origin "+dlvH+":refs/heads/coder/x"] = dlvOut{out: "! [rejected] non-fast-forward", err: errExit1}
	code, _, errw := w.run("master", "coder/x", "--task", "t1")
	if code != 1 || !strings.Contains(errw, "non-fast-forward") {
		t.Fatalf("exit %d: %q", code, errw)
	}
	if len(w.linkedPR)+len(w.linkRef) != 0 || w.r.did("gh ") {
		t.Errorf("recorded or opened after a refused push: %v %v %v", w.linkedPR, w.linkRef, w.r.ran)
	}
}

func TestDeliverStandsWhenThePlanLinkFails(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.linkErr = errors.New("plan: no task t1")
	code, out, errw := w.run("master", "coder/x", "--task", "t1")
	if code != 2 || !strings.Contains(out, "delivered coder/x") || !strings.Contains(errw, "not recorded") {
		t.Fatalf("exit %d: %q %q", code, out, errw)
	}
}

func TestDeliverReadsSubjectAndTitleFromThePlanTask(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.plan = &plan.File{Tasks: []plan.Task{{ID: "t1", Title: "Forge delivery", Review: "forge-delivery"}}}
	w.verdicts[0].Subject = "forge-delivery"
	w.r.cmds["gh pr create --base main --head coder/x --title Forge delivery --body-file <file>"] = dlvOut{}
	if code, _, errw := w.run("master", "coder/x", "--task", "t1"); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if w.subject != "forge-delivery" || !strings.HasPrefix(w.r.body, "Forge delivery\n") {
		t.Errorf("subject %q, body %q", w.subject, w.r.body)
	}
}

func TestDeliverDryRunPushesNothing(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	code, out, errw := w.run("master", "coder/x", "--task", "t1", "--dry-run")
	if code != 0 || w.r.did("git push") || w.r.did("gh ") || len(w.linkedPR)+len(w.linkRef) != 0 {
		t.Fatalf("exit %d, ran %v: %s", code, w.r.ran, errw)
	}
	if !strings.Contains(out, "would push "+dlvH) {
		t.Errorf("out %q", out)
	}
}

const dlvMB = "bbbbbbbb0000000000000000000000000000000b"

// single-approval step 1: --dry-run prints the change's size class from the
// merge-base diff (local mode against the local base); a diff that cannot
// be read says so and changes nothing else. A real delivery reads no diff.
func TestDeliverDryRunPrintsTheSizeClass(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	code, out, errw := w.run("master", "coder/x", "--dry-run")
	if code != 0 || !strings.Contains(out, "size: small: 12 lines, 1 files (single-approval §3.2)\n") {
		t.Fatalf("exit %d: %q %s", code, out, errw)
	}
	w = newDeliverWorld(t, "")
	w.settings["delivery.forge"] = "local"
	w.r.cmds["git diff --no-renames --numstat -z "+dlvMB+" "+dlvH] = dlvOut{out: "1\t0\tbus/stream.go\x00"}
	if code, out, errw := w.run("master", "coder/x", "--dry-run"); code != 0 || !strings.Contains(out, "size: not small (bus/stream.go is never small): 1 lines, 1 files") {
		t.Fatalf("local: exit %d: %q %s", code, out, errw)
	}
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	w.r.cmds["git diff --no-renames --numstat -z "+dlvMB+" "+dlvH] = dlvOut{err: errExit1}
	if code, out, _ := w.run("master", "coder/x", "--dry-run"); code != 0 || !strings.Contains(out, "size: unknown (the diff against the merge-base could not be read)") {
		t.Fatalf("diff fails: exit %d: %q", code, out)
	}
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	if code, _, errw := w.run("master", "coder/x"); code != 0 || w.r.did("git diff") || w.r.did("git merge-base") {
		t.Fatalf("a delivery read the diff: exit %d, %v %s", code, w.r.ran, errw)
	}
}

func TestDeliverByTheDocsAgentReportsToMaster(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.deps.Report = func(_ context.Context, msg string) error { w.reports = append(w.reports, msg); return nil }
	if code, _, errw := w.run("docs", "coder/x"); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if len(w.reports) != 1 || !strings.Contains(w.reports[0], "https://github.com/o/r/pull/12") {
		t.Errorf("reports %v", w.reports)
	}
}

// Deliver never reads, passes or prints a token: the CLI reads its own.
func TestDeliverNeverCarriesAToken(t *testing.T) {
	t.Setenv("GH_TOKEN", "tok-SECRET")
	t.Setenv("GITLAB_TOKEN", "tok-SECRET")
	w := newDeliverWorld(t, "https://user:tok-SECRET@github.com/o/r.git")
	code, out, errw := w.run("master", "coder/x")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	for _, c := range w.r.cmd {
		if strings.Contains(strings.Join(append(c.Args, c.Env...), " "), "tok-SECRET") {
			t.Errorf("%s carries the token", c.Name)
		}
	}
	if strings.Contains(out+errw+w.r.body, "tok-SECRET") {
		t.Error("token printed")
	}
}

// A verdict line that looks like a credential reaches the forge redacted.
func TestDeliverRedactsACredentialShapedLine(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.verdicts[0].Message = "ok, key ghp_" + strings.Repeat("a", 36)
	if code, _, errw := w.run("master", "coder/x"); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if strings.Contains(w.r.body, "ghp_") || !strings.Contains(w.r.body, "[redacted]") {
		t.Errorf("body %q", w.r.body)
	}
}

// A multibyte body stays under Linux's one-argument limit on glab's argv.
func TestDeliverCapsTheGitLabDescriptionInBytes(t *testing.T) {
	long := strings.Repeat("é", 40000)
	b := capBytes("x"+long+long, glabDescMax)
	if len(b) > glabDescMax || !utf8.ValidString(b) {
		t.Fatalf("len %d, valid %v", len(b), utf8.ValidString(b))
	}
}

// A set forge with an origin that names no owner or repository has no page to print.
func TestDeliverSaysWhenThePageIsUnknown(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:r")
	w.settings["delivery.forge"] = "github"
	delete(w.r.paths, "gh")
	code, out, errw := w.run("master", "coder/x")
	if code != 0 || strings.Contains(out, "github.com//") || !strings.Contains(out, "page unknown") {
		t.Fatalf("exit %d: %q %q", code, out, errw)
	}
}

// A push URL elsewhere than origin's fetch URL would push to one place and
// open the request on another (reviewer-codex): refused before the fetch.
func TestDeliverRefusesAPushURLOnAnotherRepository(t *testing.T) {
	for name, push := range map[string]string{
		"another forge":      "git@gitlab.com:o/r.git",
		"another repository": "git@github.com:o/other.git",
	} {
		t.Run(name, func(t *testing.T) {
			w := newDeliverWorld(t, "git@github.com:o/r.git")
			w.r.cmds["git remote get-url --push origin"] = dlvOut{out: push + "\n"}
			code, _, errw := w.run("master", "coder/x")
			if code != 1 || !strings.Contains(errw, "pushurl") {
				t.Fatalf("exit %d: %q", code, errw)
			}
			if w.r.did("git fetch") || w.r.did("git push") {
				t.Errorf("ran %v", w.r.ran)
			}
		})
	}
}

// The same repository written another way (https vs scp) is the same target.
func TestDeliverAcceptsAPushURLOnTheSameRepository(t *testing.T) {
	w := newDeliverWorld(t, "https://github.com/o/r.git")
	w.r.cmds["git remote get-url --push origin"] = dlvOut{out: "git@github.com:o/r.git\n"}
	if code, _, errw := w.run("master", "coder/x"); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
}

// A role that may not deliver is refused by deliver itself, before any
// command, whatever the spelling that reached it (reviewer-codex).
func TestDeliverRefusesARoleThatMayNotDeliver(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.deps.MayDeliver = func(self string) error {
		if self == "coder" {
			return errors.New("coder may not deliver")
		}
		return nil
	}
	code, _, errw := w.run("coder", "coder/x")
	if code != 1 || !strings.Contains(errw, "coder may not deliver") || len(w.r.ran) != 0 {
		t.Fatalf("exit %d, ran %v: %q", code, w.r.ran, errw)
	}
	if code, _, errw := w.run("master", "coder/x"); code != 0 {
		t.Fatalf("master refused: %d %s", code, errw)
	}
}

// The real check reads the manifest: missing = no role holds the deny; one
// that does not load refuses (fail closed).
func TestDeliverRoleCheckReadsTheManifest(t *testing.T) {
	dir := t.TempDir()
	// An explicit manifest that cannot be read refuses, for anyone (reviewer-codex).
	missing := filepath.Join(dir, "none.toml")
	for _, env := range [][]string{{"ROLES_TOML=" + missing}, {"ROLES_TOML=" + missing, "AGENTBUS_TERM_ID=p1"},
		{"AGENTBUS_REPO=" + dir}} {
		if err := deliverRoleCheck(env)("coder"); err == nil || !strings.Contains(err.Error(), "cannot read") {
			t.Errorf("%v: %v", env, err)
		}
	}
	// A manifest that exists but cannot be read refuses too.
	unreadable := filepath.Join(dir, "unreadable.toml")
	if err := os.WriteFile(unreadable, []byte("[roles.master]\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(unreadable); err == nil {
		t.Log("running as a user who reads mode 0000: the unreadable case is not checked")
	} else if err := deliverRoleCheck([]string{"ROLES_TOML=" + unreadable})("coder"); err == nil || !strings.Contains(err.Error(), "cannot read") {
		t.Errorf("unreadable manifest: %v", err)
	}
	// None configured nor found: an agent in a herdr pane is refused; a
	// person outside the panes may.
	bin := t.TempDir() // a binary with no roles.toml beside it
	none := func(env []string) func(string) error {
		return deliverRoleCheckFrom(env, filepath.Join(bin, "roles.toml"))
	}
	if err := none([]string{"AGENTBUS_TERM_ID=p1"})("coder"); err == nil {
		t.Error("an agent delivered with no manifest")
	}
	if err := none(nil)("charlie"); err != nil {
		t.Errorf("a person outside the panes: %v", err)
	}
	bad := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(bad, []byte("[roles.x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := deliverRoleCheck([]string{"ROLES_TOML=" + bad})("coder"); err == nil {
		t.Error("a broken manifest let coder deliver")
	}
	manifest, err := filepath.Abs("../../roles.toml")
	if err != nil {
		t.Fatal(err)
	}
	shipped := deliverRoleCheck([]string{"ROLES_TOML=" + manifest})
	if err := shipped("coder"); err == nil || !strings.Contains(err.Error(), "delivers = true") {
		t.Errorf("coder: %v", err)
	}
	if err := shipped("docs"); err != nil {
		t.Errorf("docs: %v", err)
	}
}

// --body-file is the request's description (master writes one, as with gh
// pr create): each line screened, the 4-eyes record kept after it; read
// before anything leaves, so a missing file pushes nothing.
func TestDeliverTakesABodyFile(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	body := filepath.Join(t.TempDir(), "body.md")
	text := "## Why\nthe person asked for it\n\nkey ghp_" + strings.Repeat("a", 36) + "\n## Validated\nfull suite\x1b[31m\n"
	if err := os.WriteFile(body, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errw := w.run("master", "coder/x", "--body-file", body); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	for _, s := range []string{"first change\n", "## Why\nthe person asked for it\n\n", "## Validated\nfull suite", "[redacted]",
		"## 4-eyes", "approved by foureyes", "agentbus deliver"} {
		if !strings.Contains(w.r.body, s) {
			t.Errorf("body lacks %q:\n%s", s, w.r.body)
		}
	}
	for _, s := range []string{"ghp_", "\x1b", "## Commits"} {
		if strings.Contains(w.r.body, s) {
			t.Errorf("body holds %q:\n%s", s, w.r.body)
		}
	}

	w = newDeliverWorld(t, "git@github.com:o/r.git")
	if code, _, errw := w.run("master", "coder/x", "--body-file", filepath.Join(t.TempDir(), "none.md")); code != 1 || w.r.did("git push") || !strings.Contains(errw, "body") {
		t.Fatalf("missing body file: exit %d, ran %v: %s", code, w.r.ran, errw)
	}
}

// A long description is cut, never the 4-eyes record after it, within both
// caps: GitHub's runes and glab's argv bytes (foureyes).
func TestDeliverBodyKeepsTheRecordWhole(t *testing.T) {
	vs := []bus.Verdict{{Reviewer: "foureyes", Author: "coder", Decision: "approve", Message: "ok", Ref: "r1", TS: 1}}
	for name, desc := range map[string]string{"ascii": strings.Repeat("a", 200000), "multibyte": strings.Repeat("é", 90000)} {
		b := deliverBody("title", nil, vs, dlvH, desc)
		if !strings.Contains(b, "## 4-eyes\n- approved by foureyes") || !strings.HasSuffix(b, "(`agentbus deliver`)\n") {
			t.Errorf("%s: record cut:\n...%s", name, b[max(0, len(b)-300):])
		}
		if n := utf8.RuneCountInString(b); n > deliverBodyMax || len(b) > glabDescMax {
			t.Errorf("%s: %d runes, %d bytes", name, n, len(b))
		}
		if !strings.Contains(b, "description cut") {
			t.Errorf("%s: the cut is not said", name)
		}
	}
}

// The body file is read through a bound: a file that grows past it after the
// size check is refused, never read whole (foureyes).
func TestReadDescIsBounded(t *testing.T) {
	if _, err := readDesc(strings.NewReader(strings.Repeat("a", deliverDescMax+1))); err == nil {
		t.Error("read past the bound")
	}
	if s, err := readDesc(strings.NewReader("ok\n")); err != nil || s != "ok\n" {
		t.Errorf("%q %v", s, err)
	}
}

// A record too long for the request keeps its newest approvals and the
// footer, the oldest summed up in one line (reviewer-codex): never the newest
// proof dropped.
func TestDeliverBodyBoundsAnOversizedRecord(t *testing.T) {
	var vs []bus.Verdict
	for i := range 400 {
		vs = append(vs, bus.Verdict{Reviewer: fmt.Sprintf("rev%03d", i), Author: "coder", Decision: "approve",
			Message: strings.Repeat("é", 300), Ref: "r", TS: int64(i)})
	}
	vs[len(vs)-1].Reviewer = "newest"
	b := deliverBody("title", nil, vs, dlvH, "desc")
	if !strings.Contains(b, "approved by newest") || !strings.HasSuffix(b, "(`agentbus deliver`)\n") {
		t.Errorf("newest approval or footer lost:\n...%s", b[max(0, len(b)-500):])
	}
	if !strings.Contains(b, "earlier approval") || strings.Contains(b, "approved by rev000") {
		t.Errorf("the oldest are not summed up")
	}
	if n := utf8.RuneCountInString(b); n > deliverBodyMax || len(b) > glabDescMax {
		t.Errorf("%d runes, %d bytes", n, len(b))
	}
}

// none (master-idle §3.1): an origin on a host no adapter knows is pushed to,
// no forge CLI runs, and no page is printed: the person merges the branch.
func TestDeliverNonePushesWithoutAPage(t *testing.T) {
	w := newDeliverWorld(t, "git@git.example.org:team/r.git")
	w.r.cmds["git push origin "+dlvH+":refs/heads/coder/x"] = dlvOut{}
	code, out, errw := w.run("master", "coder/x", "--task", "t1")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if !w.r.did("git push origin "+dlvH) || w.r.did("gh ") || w.r.did("glab ") {
		t.Errorf("ran %v", w.r.ran)
	}
	if !strings.Contains(errw, "none mode") || !strings.Contains(out, "pushed coder/x@"+dlvH+" (no forge): the person merges it into main") || strings.Contains(out, "http") {
		t.Errorf("out %q err %q", out, errw)
	}
	if w.linkRef["t1"] != "coder/x@"+dlvH {
		t.Errorf("link %v", w.linkRef)
	}
}

// merge-popup-setting (the person's answer 3): deliver refuses a head that
// both reviewers did not approve, so nothing reaches the person's merge
// without the 4-eyes For you shows; --single-approval <reason> is the
// emergency way out, written in the request and traced on the bus.
func TestDeliverNeedsBothReviewers(t *testing.T) {
	one := func(w *deliverWorld) { w.verdicts = w.verdicts[1:] } // foureyes only
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	one(w)
	code, _, errw := w.run("master", "coder/x")
	if code != 3 || w.r.did("git push") || w.r.did("gh ") || !strings.Contains(errw, "both reviewers") || !strings.Contains(errw, "--single-approval") {
		t.Fatalf("one approval: exit %d, ran %v: %q", code, w.r.ran, errw)
	}
	// The same reviewer twice is still one.
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	w.verdicts[0].Reviewer = "foureyes"
	if code, _, errw := w.run("master", "coder/x"); code != 3 || w.r.did("git push") {
		t.Fatalf("one reviewer twice: exit %d: %q", code, errw)
	}
	if w.marked != 0 {
		t.Errorf("a refused delivery marked the queue due")
	}
	// The emergency way out: delivered, the reason in the body and traced.
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	one(w)
	code, _, errw = w.run("master", "coder/x", "--single-approval", "production down, foureyes read it")
	if code != 0 {
		t.Fatalf("--single-approval: exit %d: %q", code, errw)
	}
	if !strings.Contains(w.r.body, "delivered with one approval: production down, foureyes read it") {
		t.Errorf("body lacks the reason:\n%s", w.r.body)
	}
	if len(w.traces) != 1 || !strings.Contains(w.traces[0], "one approval") || !strings.Contains(w.traces[0], "production down") {
		t.Errorf("traces %q", w.traces)
	}
	// Both approved: the flag is moot, nothing traced, no line in the body.
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	if code, _, errw := w.run("master", "coder/x", "--single-approval", "just in case"); code != 0 || len(w.traces) != 0 || strings.Contains(w.r.body, "one approval") {
		t.Fatalf("both approved with the flag: exit %d, traces %q: %q", code, w.traces, errw)
	}
	// reviewer-codex: each reviewer's LATEST decision counts. foureyes
	// approved, then rejected; reviewer-codex approved after: the roll-up is
	// APPROVED, but only one reviewer approves now.
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	w.verdicts = []bus.Verdict{
		{Subject: "coder/x", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: dlvH},
		{Subject: "coder/x", Author: "coder", Reviewer: "foureyes", Decision: "reject", Head: dlvH},
		{Subject: "coder/x", Author: "coder", Reviewer: "reviewer-codex", Decision: "approve", Head: dlvH},
	}
	if code, _, errw := w.run("master", "coder/x"); code != 3 || w.r.did("git push") {
		t.Fatalf("a superseded approval counted: exit %d: %q", code, errw)
	}
	// An approval of an older head, then of the delivered one: each
	// reviewer's latest names the head, both count.
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	w.verdicts = append([]bus.Verdict{{Subject: "coder/x", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: dlvOld}}, w.verdicts...)
	if code, _, errw := w.run("master", "coder/x"); code != 0 {
		t.Fatalf("an older head's approval before: exit %d: %q", code, errw)
	}
	// An approval of the head, then the same reviewer on a newer head: its
	// latest no longer names this head.
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	w.verdicts = append(w.verdicts, bus.Verdict{Subject: "coder/x", Author: "coder", Reviewer: "reviewer-codex", Decision: "approve", Head: dlvOld})
	if code, _, _ := w.run("master", "coder/x"); code != 3 {
		t.Fatalf("a reviewer whose latest names another head counted: exit %d", code)
	}
	// reviewer-codex on ed6f0a59: a reviewer's later decision supersedes its
	// approve even when that verdict names the reviewer as its author.
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	w.verdicts = []bus.Verdict{
		{Subject: "coder/x", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: dlvH},
		{Subject: "coder/x", Author: "foureyes", Reviewer: "foureyes", Decision: "reject", Head: dlvH},
		{Subject: "coder/x", Author: "coder", Reviewer: "reviewer-codex", Decision: "approve", Head: dlvH},
	}
	if code, _, _ := w.run("master", "coder/x"); code != 3 {
		t.Fatalf("an approve outlived its reviewer's self-authored reject: exit %d", code)
	}
	// A self-approval beside one reviewer's is still one approval.
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	w.verdicts = []bus.Verdict{
		{Subject: "coder/x", Author: "coder", Reviewer: "coder", Decision: "approve", Head: dlvH},
		{Subject: "coder/x", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: dlvH},
	}
	if code, _, _ := w.run("master", "coder/x"); code != 3 {
		t.Fatalf("a self-approval counted: exit %d", code)
	}
	// The second reviewer's only approval names another head.
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	w.verdicts = []bus.Verdict{
		{Subject: "coder/x", Author: "coder", Reviewer: "reviewer-codex", Decision: "approve", Head: dlvOld},
		{Subject: "coder/x", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: dlvH},
	}
	if code, _, _ := w.run("master", "coder/x"); code != 3 {
		t.Fatalf("an approval of another head counted: exit %d", code)
	}
	// An empty reason is no reason.
	w = newDeliverWorld(t, "git@github.com:o/r.git")
	one(w)
	if code, _, _ := w.run("master", "coder/x", "--single-approval", " "); code == 0 {
		t.Fatal("a blank reason delivered")
	}
}

// merge-popup-setting (the person's choice A): a delivery marks the merge
// queue due, so the PR is a row in For you within seconds; a dry run or a
// refusal marks nothing.
func TestDeliverMarksTheMergeQueueDue(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	if code, _, errw := w.run("master", "coder/x", "--dry-run"); code != 0 || w.marked != 0 {
		t.Fatalf("dry run: exit %d, marked %d: %q", code, w.marked, errw)
	}
	if code, _, errw := w.run("master", "coder/x"); code != 0 || w.marked != 1 {
		t.Fatalf("delivery: exit %d, marked %d: %q", code, w.marked, errw)
	}
	if len(w.traces) != 0 {
		t.Errorf("a delivery with both approvals traced %q", w.traces)
	}
}

// foureyes on ed6f0a59: the real deps wire both hooks. A delivery marks the
// merge queue due on the broker, and an emergency's trace is a report on the
// bus, where the person reads it.
func TestRealDeliverDepsMarkAndTrace(t *testing.T) {
	b, _ := dialMain(t)
	ctx := context.Background()
	d := realDeliverDeps(b, "master", t.TempDir())
	if d.MarkDue == nil || d.Trace == nil {
		t.Fatalf("hooks: MarkDue %v, Trace %v", d.MarkDue != nil, d.Trace != nil)
	}
	if err := d.MarkDue(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := b.MergeQueueDue(ctx); err != nil || v <= 0 {
		t.Fatalf("no mark on the broker: %d %v", v, err)
	}
	if err := d.Trace(ctx, "coder/x@abc delivered with one approval: production down"); err != nil {
		t.Fatal(err)
	}
	evs, err := b.Reports(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range evs {
		found = found || e.Agent == "master" && strings.Contains(e.Message, "delivered with one approval: production down")
	}
	if !found {
		t.Fatalf("the trace is not on the bus: %+v", evs)
	}
}

// G8 leaves deliver's proof where it was: a plan task with no board or
// review field still reads the branch's verdicts, not the task id's.
func TestDeliverTaskWithoutSubjectReadsTheBranch(t *testing.T) {
	w := newDeliverWorld(t, "git@github.com:o/r.git")
	w.plan = &plan.File{Tasks: []plan.Task{{ID: "t1", Title: "first change"}}}
	w.verdicts[0].Subject = "coder/x"
	if code, _, errw := w.run("master", "coder/x", "--task", "t1"); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if w.subject != "coder/x" {
		t.Errorf("subject %q, want the branch coder/x", w.subject)
	}
}
