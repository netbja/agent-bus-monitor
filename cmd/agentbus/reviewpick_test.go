package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/models"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// pickFake is review pick's reads on the shipped roles.toml: the author and
// running reviewers as snapshots, the quota marks, the fallback records.
func pickFake(t *testing.T, snaps map[string]bus.AgentSnapshot, marks map[string]string, fbs map[string]bus.FallbackRecord) reviewPickDeps {
	t.Helper()
	m, err := rolecfg.Load("../../roles.toml")
	if err != nil {
		t.Fatal(err)
	}
	return reviewPickDeps{
		Manifest:  func() (*rolecfg.Manifest, error) { return m, nil },
		Agents:    func(context.Context) (map[string]bus.AgentSnapshot, error) { return snaps, nil },
		Marks:     func(context.Context) (map[string]string, error) { return marks, nil },
		Fallbacks: func(context.Context) (map[string]bus.FallbackRecord, error) { return fbs, nil },
		Table:     func() (*models.Table, error) { return &models.Table{}, nil },
		Project:   "demo",
	}
}

func runPick(t *testing.T, d reviewPickDeps, args ...string) (int, string, string) {
	t.Helper()
	var out, errw bytes.Buffer
	code := runReviewPick(context.Background(), d, args, &out, &errw)
	return code, out.String(), errw.String()
}

// review-diversity step 1's tests, on the shipped roles.toml: a Claude author
// gets reviewer-codex, never ui-grok, ui-kimi or ui-agy; a Codex author gets
// foureyes; reviewer-codex quota-held gives foureyes with the same-model
// line; after a swap of foureyes to codex-review, a Claude author can get
// foureyes. The first line is the role alone, for master to challenge.
func TestReviewPick(t *testing.T) {
	claude := bus.AgentSnapshot{Provider: "anthropic"}
	codex := bus.AgentSnapshot{Provider: "openai"}
	for _, c := range []struct {
		name  string
		snaps map[string]bus.AgentSnapshot
		marks map[string]string
		fbs   map[string]bus.FallbackRecord
		first string
		line  []string
	}{
		{name: "a Claude author gets reviewer-codex (stopped, startable, its profile's provider)",
			snaps: map[string]bus.AgentSnapshot{"coder": claude, "foureyes": claude},
			first: "reviewer-codex", line: []string{"openai, another family than coder's anthropic", "startable by auto-pop"}},
		{name: "a Codex author gets foureyes",
			snaps: map[string]bus.AgentSnapshot{"coder": codex, "foureyes": claude, "reviewer-codex": codex},
			first: "foureyes", line: []string{"anthropic, another family than coder's openai", "running"}},
		{name: "reviewer-codex quota-held: foureyes, same model",
			snaps: map[string]bus.AgentSnapshot{"coder": claude, "foureyes": claude},
			marks: map[string]string{"hold:openai": "1797000000000"},
			first: "foureyes", line: []string{"same-model review: no reviewer of another family is available", "reviewer-codex: quota-held"}},
		{name: "foureyes swapped to codex-review: a Claude author gets foureyes",
			snaps: map[string]bus.AgentSnapshot{"coder": claude, "foureyes": codex},
			first: "foureyes", line: []string{"foureyes: openai, another family"}},
		{name: "a stopped reviewer on a fallback profile: that profile's family",
			snaps: map[string]bus.AgentSnapshot{"coder": claude, "foureyes": claude},
			fbs:   map[string]bus.FallbackRecord{"reviewer-codex": {OwnProfile: "codex-review", Profile: "claude-opus", Provider: "anthropic"}},
			first: "foureyes", line: []string{"same-model review", "reviewer-codex: same family (anthropic)"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, out, errs := runPick(t, pickFake(t, c.snaps, c.marks, c.fbs), "pick", "review-diversity-1-pick", "--author", "coder")
			if code != 0 {
				t.Fatalf("exit %d, stderr %q", code, errs)
			}
			lines := strings.Split(strings.TrimSpace(out), "\n")
			if lines[0] != c.first || len(lines) != 2 {
				t.Fatalf("out %q, want %s then one line", out, c.first)
			}
			for _, w := range c.line {
				if !strings.Contains(lines[1], w) {
					t.Errorf("line %q lacks %q", lines[1], w)
				}
			}
			for _, ui := range []string{"ui-grok", "ui-kimi", "ui-agy", "security"} {
				if strings.Contains(out, ui) {
					t.Errorf("out %q names %s, no code reviewer", out, ui)
				}
			}
		})
	}
}

// A provider serving another maker's model: the model table's Family, so a
// Claude model through agy is the anthropic family.
func TestReviewPickFamilyFromTheModelTable(t *testing.T) {
	d := pickFake(t, map[string]bus.AgentSnapshot{"coder": {Provider: "anthropic"}, "foureyes": {Provider: "anthropic"},
		"reviewer-codex": {Provider: "google", Model: "claude-sonnet-9"}}, nil, nil)
	d.Table = func() (*models.Table, error) {
		return &models.Table{Providers: map[string]*models.Provider{"google": {Rows: []models.Row{{ID: "claude-sonnet-9", Family: "anthropic"}}}}}, nil
	}
	code, out, errs := runPick(t, d, "pick", "s", "--author", "coder")
	if code != 0 || !strings.HasPrefix(out, "foureyes\n") || !strings.Contains(out, "reviewer-codex: same family (anthropic)") {
		t.Errorf("exit %d out %q err %q", code, out, errs)
	}
}

// The author's family too: a Claude model through agy is the anthropic
// family, so its reviewer is reviewer-codex, not foureyes.
func TestReviewPickAuthorFamilyFromTheModelTable(t *testing.T) {
	d := pickFake(t, map[string]bus.AgentSnapshot{"coder": {Provider: "google", Model: "claude-sonnet-9"}, "foureyes": {Provider: "anthropic"}}, nil, nil)
	d.Table = func() (*models.Table, error) {
		return &models.Table{Providers: map[string]*models.Provider{"google": {Rows: []models.Row{{ID: "claude-sonnet-9", Family: "anthropic"}}}}}, nil
	}
	code, out, errs := runPick(t, d, "pick", "s", "--author", "coder")
	if code != 0 || !strings.HasPrefix(out, "reviewer-codex\n") || !strings.Contains(out, "another family than coder's anthropic") {
		t.Errorf("exit %d out %q err %q", code, out, errs)
	}
}

// Fail closed: a read that fails picks nobody (exit 1, the read named), an
// author with no provider on its snapshot picks nobody, none available is
// exit 1 with why each is not; a usage error is 2.
func TestReviewPickRefuses(t *testing.T) {
	claude := bus.AgentSnapshot{Provider: "anthropic"}
	boom := errors.New("boom")
	ok := func() reviewPickDeps {
		return pickFake(t, map[string]bus.AgentSnapshot{"coder": claude, "foureyes": claude}, nil, nil)
	}
	for _, c := range []struct {
		name string
		d    func() reviewPickDeps
		args []string
		code int
		want string
	}{
		{"agents unread", func() reviewPickDeps {
			d := ok()
			d.Agents = func(context.Context) (map[string]bus.AgentSnapshot, error) { return nil, boom }
			return d
		}, nil, 1, "reading the agents: boom"},
		{"marks unread", func() reviewPickDeps {
			d := ok()
			d.Marks = func(context.Context) (map[string]string, error) { return nil, boom }
			return d
		}, nil, 1, "reading the quota marks: boom"},
		{"fallbacks unread", func() reviewPickDeps {
			d := ok()
			d.Fallbacks = func(context.Context) (map[string]bus.FallbackRecord, error) { return nil, boom }
			return d
		}, nil, 1, "reading the fallback records: boom"},
		{"manifest unread", func() reviewPickDeps {
			d := ok()
			d.Manifest = func() (*rolecfg.Manifest, error) { return nil, boom }
			return d
		}, nil, 1, "reading roles.toml: boom"},
		{"author not registered", func() reviewPickDeps {
			return pickFake(t, map[string]bus.AgentSnapshot{"foureyes": claude}, nil, nil)
		}, nil, 1, "coder's family is unknown"},
		{"none available", func() reviewPickDeps {
			return pickFake(t, map[string]bus.AgentSnapshot{"coder": claude, "foureyes": claude},
				map[string]string{"hold:openai": "1", "hold:anthropic": "1"}, nil)
		}, nil, 1, "no code reviewer is available (foureyes: quota-held; reviewer-codex: quota-held)"},
		{"no --author", ok, []string{"pick", "s"}, 2, "usage: agentbus --project <p> review pick <subject> --author <agent>"},
		{"no subject", ok, []string{"pick", "--author", "coder"}, 2, "usage:"},
		{"another verb", ok, []string{"choose", "s", "--author", "coder"}, 2, "usage:"},
	} {
		t.Run(c.name, func(t *testing.T) {
			args := c.args
			if args == nil {
				args = []string{"pick", "s", "--author", "coder"}
			}
			code, out, errs := runPick(t, c.d(), args...)
			if code != c.code || !strings.Contains(errs, c.want) || out != "" {
				t.Errorf("exit %d out %q err %q, want %d and %q", code, out, errs, c.code, c.want)
			}
		})
	}
}
