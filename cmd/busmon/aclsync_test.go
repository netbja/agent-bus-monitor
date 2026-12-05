package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// busmon's broker ACL drift (acl-sync §5, §6; PR 2b): the watcher's checks
// and syncs, through a faked agentbus child.

// aclFake is the agentbus beside busmon: one answer per verb, each call
// recorded.
type aclFake struct {
	mu    sync.Mutex
	calls [][]string
	// answer by the call's verb: "check", "adds", "all"; a slice gives
	// successive answers, the last repeated.
	answers map[string][]aclAnswer
}

type aclAnswer struct {
	out  string
	code int
	err  error
}

func (f *aclFake) run(_ context.Context, args ...string) ([]byte, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, args)
	verb := "check"
	if len(args) > 2 && args[1] == "sync" {
		verb = strings.TrimPrefix(args[2], "--")
	}
	as := f.answers[verb]
	if len(as) == 0 {
		return nil, 1, errors.New("unexpected call " + strings.Join(args, " "))
	}
	a := as[0]
	if len(as) > 1 {
		f.answers[verb] = as[1:]
	}
	return []byte(a.out), a.code, a.err
}

func (f *aclFake) verbs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		out = append(out, strings.Join(c, " "))
	}
	return out
}

func aclWatchOf(f *aclFake, refused string) *aclWatch {
	return newACLWatch(f.run, func(context.Context) string { return refused })
}

const (
	aclJSONInSync = `{"state":"in-sync","summary":"ACL in sync","lines":[],"digest":"1111111111111111"}`
	aclJSONDrift  = `{"state":"drift","summary":"ACL out of sync: +0 to add, -1 to remove, ~1 rules to update","digest":"abcdef0123456789",
	  "lines":[{"kind":"-","user":"rev:old:reviewer-codex"},{"kind":"~","user":"agent","detail":"+~*:outbox:*:result"}]}`
	aclJSONAuto = `{"state":"drift","summary":"ACL out of sync: +1 to add, -0 to remove, ~0 rules to update","digest":"2222222222222222",
	  "lines":[{"kind":"+","user":"rev:demo:reviewer-codex","auto":true}]}`
	aclJSONBlocked = `{"state":"drift","summary":"ACL blocked: default user on","digest":"3333333333333333",
	  "lines":[{"kind":"+","user":"rev:demo:reviewer-codex","auto":true}],"blocked":["default user on"]}`
	aclJSONGuarded = `{"state":"drift","summary":"ACL out of sync: +0 to add, -1 to remove, ~0 rules to update","digest":"4444444444444444",
	  "lines":[{"kind":"-","user":"rev:demo:reviewer-codex","blocked":"no template for project demo here: ~/.config/agentbus/projects/demo.toml"}]}`
)

func TestACLRoundReadsTheCheck(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1000, 0)
	for name, c := range map[string]struct {
		out      string
		state    string
		person   int
		blocked  bool
		wantText []string
	}{
		"in sync": {out: aclJSONInSync, state: aclInSync},
		"off":     {out: `{"state":"off","summary":"broker ACL off: nothing to sync","lines":[],"digest":""}`, state: aclOff},
		"remote":  {out: `{"state":"remote","summary":"checked on the broker's host only","lines":[],"digest":""}`, state: aclRemote},
		"drift": {out: aclJSONDrift, state: aclDrift, person: 2,
			wantText: []string{"- rev:old:reviewer-codex", "~ agent (+~*:outbox:*:result)"}},
		"guarded removal": {out: aclJSONGuarded, state: aclDrift,
			wantText: []string{"- rev:demo:reviewer-codex [blocked: no template for project demo here: ~/.config/agentbus/projects/demo.toml]"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := &aclFake{answers: map[string][]aclAnswer{"check": {{out: c.out}}}}
			v := aclWatchOf(f, "").Round(ctx, now)
			if !v.Known || v.Err != "" || v.Rep.State != c.state || !v.At.Equal(now) || len(v.personLines()) != c.person {
				t.Fatalf("%+v", v)
			}
			if got := aclText(v.Rep); c.wantText != nil && !slices.Equal(got, c.wantText) {
				t.Errorf("text %q", got)
			}
			if calls := f.verbs(); !slices.Equal(calls, []string{"acl check --json"}) {
				t.Errorf("calls %q", calls)
			}
		})
	}
}

// Fail closed: a child that cannot run, exits non-zero, answers no JSON, an
// unknown state, a drift without lines or digest, or lines under an
// in-sync: the drift is unknown, never in sync, and nothing is added.
func TestACLRoundFailsClosed(t *testing.T) {
	for name, a := range map[string]aclAnswer{
		"no child":          {err: errors.New("no agentbus beside busmon")},
		"exit 1, words":     {out: "acl check: admin does not log in (WRONGPASS)", code: 1},
		"exit 1, JSON":      {out: aclJSONInSync, code: 1},
		"not JSON":          {out: "ACL in sync"},
		"unknown state":     {out: `{"state":"fine","summary":"x","lines":[],"digest":""}`},
		"drift, no line":    {out: `{"state":"drift","summary":"x","lines":[],"digest":"5555555555555555"}`},
		"drift, no digest":  {out: `{"state":"drift","summary":"x","lines":[{"kind":"-","user":"rev:a:b"}],"digest":""}`},
		"in sync, a line":   {out: `{"state":"in-sync","summary":"x","lines":[{"kind":"-","user":"rev:a:b"}],"digest":""}`},
		"auto, but exit 1":  {out: aclJSONAuto, code: 1},
		"state not a word":  {out: `{"state":"\u001b[31mdrift","summary":"x","lines":[],"digest":""}`},
		"truncated JSON":    {out: aclJSONDrift[:40]},
		"in sync, a block":  {out: `{"state":"in-sync","summary":"x","lines":[],"blocked":["default user on"],"digest":""}`},
		"timeout (context)": {err: errors.New("agentbus acl did not end in time")},
	} {
		t.Run(name, func(t *testing.T) {
			f := &aclFake{answers: map[string][]aclAnswer{"check": {a}}}
			v := aclWatchOf(f, "").Round(context.Background(), time.Now())
			if v.Known || v.Err == "" || v.Rep.State != "" || len(v.personLines()) != 0 || strings.ContainsRune(v.Err, 0x1b) {
				t.Fatalf("%+v", v)
			}
			if calls := f.verbs(); len(calls) != 1 {
				t.Errorf("calls %q", calls)
			}
		})
	}
}

// Under an agent busmon runs no child at all (the child refuses too).
func TestACLRoundRefusedUnderAnAgent(t *testing.T) {
	f := &aclFake{answers: map[string][]aclAnswer{"check": {{out: aclJSONAuto}}}}
	w := aclWatchOf(f, "reading or changing the broker's ACL as admin is the person's act, not coder's")
	v := w.Round(context.Background(), time.Now())
	if v.Known || v.Refused == "" || len(f.verbs()) != 0 {
		t.Fatalf("%+v %q", v, f.verbs())
	}
	if o := w.SyncAll(context.Background(), "abcdef0123456789", "charlie"); o.Err == "" || len(f.verbs()) != 0 {
		t.Fatalf("sync under an agent: %+v %q", o, f.verbs())
	}
}

// §6: a reviewer addition is applied on its own (acl sync --adds), then the
// drift checked again; a global block, a blocked addition or none: no sync.
func TestACLRoundAddsTheReviewerUsers(t *testing.T) {
	ctx := context.Background()
	f := &aclFake{answers: map[string][]aclAnswer{
		"check": {{out: aclJSONAuto}, {out: aclJSONInSync}},
		"adds":  {{out: `{"state":"drift","summary":"x","lines":[],"digest":"2222222222222222","applied":[{"kind":"+","user":"rev:demo:reviewer-codex","auto":true}]}`}},
	}}
	v := aclWatchOf(f, "").Round(ctx, time.Now())
	if calls := f.verbs(); !slices.Equal(calls, []string{"acl check --json", "acl sync --adds --json", "acl check --json"}) {
		t.Fatalf("calls %q", calls)
	}
	if !v.Known || v.Rep.State != aclInSync || !slices.Equal(v.Added, []string{"rev:demo:reviewer-codex"}) || v.AddErr != "" {
		t.Fatalf("%+v", v)
	}
	for name, out := range map[string]string{"global block": aclJSONBlocked, "blocked line": strings.Replace(aclJSONAuto, `"auto":true`, `"auto":true,"blocked":"x"`, 1),
		"person's addition": strings.Replace(aclJSONAuto, `"auto":true`, `"auto":false`, 1), "removal": aclJSONDrift} {
		f := &aclFake{answers: map[string][]aclAnswer{"check": {{out: out}}}}
		if v := aclWatchOf(f, "").Round(ctx, time.Now()); !v.Known || len(f.verbs()) != 1 || v.Added != nil {
			t.Errorf("%s: %+v %q", name, v, f.verbs())
		}
	}
}

// A failed addition is said, and the drift read again; a re-check that
// fails leaves the drift unknown.
func TestACLRoundAdditionFailures(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		adds    aclAnswer
		recheck aclAnswer
		known   bool
		addErr  string
	}{
		"refused by the child": {adds: aclAnswer{out: `{"state":"drift","summary":"x","lines":[],"digest":"","error":"the drift is blocked: nothing applied"}`, code: 1},
			recheck: aclAnswer{out: aclJSONAuto}, known: true, addErr: "the drift is blocked"},
		"no JSON":         {adds: aclAnswer{out: "acl sync: locked", code: 1}, recheck: aclAnswer{out: aclJSONAuto}, known: true, addErr: "exit 1: acl sync: locked"},
		"no child":        {adds: aclAnswer{err: errors.New("gone")}, recheck: aclAnswer{out: aclJSONAuto}, known: true, addErr: "gone"},
		"exit 1, no word": {adds: aclAnswer{out: `{"state":"drift","summary":"x","lines":[],"digest":""}`, code: 1}, recheck: aclAnswer{out: aclJSONAuto}, known: true, addErr: "exit 1"},
		"re-check fails":  {adds: aclAnswer{out: `{"state":"in-sync","summary":"x","lines":[],"digest":"","applied":[{"kind":"+","user":"rev:demo:reviewer-codex"}]}`}, recheck: aclAnswer{code: 1, out: "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := &aclFake{answers: map[string][]aclAnswer{"check": {{out: aclJSONAuto}, c.recheck}, "adds": {c.adds}}}
			v := aclWatchOf(f, "").Round(ctx, time.Now())
			if len(f.verbs()) != 3 || v.Known != c.known || !strings.Contains(v.AddErr, c.addErr) || (c.addErr == "") != (v.AddErr == "") {
				t.Fatalf("%+v %q", v, f.verbs())
			}
			if !c.known && (v.Err == "" || v.Rep.State != "") {
				t.Errorf("a failed re-check kept a drift: %+v", v)
			}
		})
	}
	// The child applied nothing and said nothing wrong: no second check.
	f := &aclFake{answers: map[string][]aclAnswer{"check": {{out: aclJSONAuto}}, "adds": {{out: `{"state":"drift","summary":"x","lines":[],"digest":"","applied":[]}`}}}}
	if v := aclWatchOf(f, "").Round(ctx, time.Now()); len(f.verbs()) != 2 || !v.Known || v.Rep.State != aclDrift {
		t.Errorf("%+v %q", v, f.verbs())
	}
}

// The person's yes: the digest shown, the person busmon runs as; exit 3
// gives the fresh drift; a failure its own words.
func TestACLSyncAll(t *testing.T) {
	ctx := context.Background()
	f := &aclFake{answers: map[string][]aclAnswer{"all": {{out: `{"state":"drift","summary":"x","lines":[],"digest":"abcdef0123456789","applied":[{"kind":"-","user":"rev:old:reviewer-codex"}],"warnings":["file left"]}`}}}}
	o := aclWatchOf(f, "").SyncAll(ctx, "abcdef0123456789", "charlie")
	if calls := f.verbs(); !slices.Equal(calls, []string{"acl sync --all --expect abcdef0123456789 --by charlie --json"}) {
		t.Fatalf("calls %q", calls)
	}
	if o.Err != "" || o.Changed != nil || len(o.Applied) != 1 || !slices.Equal(o.Warn, []string{"file left"}) {
		t.Fatalf("%+v", o)
	}
	// A person name that is no bus name is not passed: the child records "person".
	f = &aclFake{answers: map[string][]aclAnswer{"all": {{out: `{"state":"in-sync","summary":"x","lines":[],"digest":""}`}}}}
	aclWatchOf(f, "").SyncAll(ctx, "abcdef0123456789", "Charlie Brown")
	if calls := f.verbs(); !slices.Equal(calls, []string{"acl sync --all --expect abcdef0123456789 --json"}) {
		t.Fatalf("calls %q", calls)
	}
	changed := `{"state":"drift","summary":"ACL out of sync: +0 to add, -2 to remove, ~0 rules to update","digest":"9999999999999999","lines":[{"kind":"-","user":"rev:a:b"},{"kind":"-","user":"rev:c:d"}],"applied":[],"error":"the drift changed since you confirmed: look again"}`
	for name, c := range map[string]struct {
		a       aclAnswer
		changed bool
		err     string
	}{
		"changed":                 {a: aclAnswer{out: changed, code: 3}, changed: true},
		"changed, same digest":    {a: aclAnswer{out: strings.Replace(changed, "9999999999999999", "abcdef0123456789", 1), code: 3}, err: "cannot be read"},
		"changed, no digest":      {a: aclAnswer{out: strings.Replace(changed, "9999999999999999", "", 1), code: 3}, err: "cannot be read"},
		"changed, in sync":        {a: aclAnswer{out: strings.Replace(changed, `"state":"drift"`, `"state":"in-sync"`, 1), code: 3}, err: "cannot be read"},
		"changed, no JSON":        {a: aclAnswer{out: "acl sync: the drift changed", code: 3}, err: "exit 3"},
		"failed":                  {a: aclAnswer{out: `{"state":"drift","summary":"x","lines":[],"digest":"","error":"users.acl not saved: \u009b31mx"}`, code: 1}, err: "users.acl not saved"},
		"exit 1, no error field":  {a: aclAnswer{out: `{"state":"drift","summary":"x","lines":[],"digest":""}`, code: 1}, err: "exit 1"},
		"exit 0 with an error":    {a: aclAnswer{out: `{"state":"drift","summary":"x","lines":[],"digest":"","error":"half"}`}, err: "half"},
		"no child":                {a: aclAnswer{err: errors.New("no agentbus beside busmon")}, err: "no agentbus beside busmon"},
		"answer not JSON, exit 0": {a: aclAnswer{out: "users.acl saved"}, err: "not acl's JSON"},
	} {
		t.Run(name, func(t *testing.T) {
			f := &aclFake{answers: map[string][]aclAnswer{"all": {c.a}}}
			o := aclWatchOf(f, "").SyncAll(ctx, "abcdef0123456789", "charlie")
			if (o.Changed != nil) != c.changed || !strings.Contains(o.Err, c.err) || (c.err == "") != (o.Err == "") || strings.ContainsRune(o.Err, 0x9b) {
				t.Fatalf("%+v", o)
			}
			if c.changed && (o.Changed.Digest != "9999999999999999" || len(o.Changed.Lines) != 2 || o.Changed.Error != "") {
				t.Errorf("fresh %+v", *o.Changed)
			}
		})
	}
}

// S5 and security 2a nit a: a live name is shown escaped on one line, and a
// detail's C0, C1 and bidi controls are taken out.
func TestACLTextEscapes(t *testing.T) {
	r := aclReport{State: aclDrift, Lines: []aclLine{
		{Kind: "?", User: "a\nb"},
		{Kind: "~", User: "agent", Detail: "+~x\u009b31m\u202eevil\u2066"},
	}, Blocked: []string{"no template\u202e here"}}
	got := aclText(r)
	want := []string{`? "a\nb" ? (unknown) (unknown: left alone)`, "~ agent (+~x31mevil)", "blocked: no template here"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

// S2: only the agentbus beside busmon, symlinks resolved; none, a
// directory or a file that is not executable refuses (no PATH fallback).
func TestACLBinBeside(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "install")
	os.MkdirAll(real, 0o755)
	busmon := filepath.Join(real, "busmon")
	os.WriteFile(busmon, []byte("x"), 0o755)
	link := filepath.Join(dir, "busmon-link")
	if err := os.Symlink(busmon, link); err != nil {
		t.Fatal(err)
	}
	if _, err := aclBinBeside(link); err == nil || !strings.Contains(err.Error(), "no agentbus beside busmon") {
		t.Fatalf("none: %v", err)
	}
	ab := filepath.Join(real, "agentbus")
	os.WriteFile(ab, []byte("x"), 0o644)
	if _, err := aclBinBeside(link); err == nil || !strings.Contains(err.Error(), "not an executable") {
		t.Fatalf("not executable: %v", err)
	}
	os.Chmod(ab, 0o755)
	if p, err := aclBinBeside(link); err != nil || p != ab {
		t.Fatalf("beside the link's target: %q %v", p, err)
	}
	// An agentbus beside the link only (not beside the real busmon) is not it.
	os.Remove(ab)
	os.WriteFile(filepath.Join(dir, "agentbus"), []byte("x"), 0o755)
	if _, err := aclBinBeside(link); err == nil {
		t.Fatal("took the agentbus beside the symlink")
	}
	os.Mkdir(ab, 0o755)
	if _, err := aclBinBeside(link); err == nil {
		t.Fatal("took a directory")
	}
	if _, err := aclBinBeside(filepath.Join(dir, "gone")); err == nil {
		t.Fatal("an unresolvable busmon")
	}
}

// The fingerprint moves with a template added, config.toml changed, the
// named roles manifest changed; not on its own.
func TestACLFingerprint(t *testing.T) {
	home := t.TempDir()
	roles := filepath.Join(home, "roles.toml")
	env := map[string]string{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "ROLES_TOML": roles}
	getenv := func(k string) string { return env[k] }
	a := aclFingerprint(getenv)
	if b := aclFingerprint(getenv); a != b {
		t.Fatal("not stable")
	}
	steps := []func(){
		func() {
			os.MkdirAll(filepath.Join(home, ".config", "agentbus", "projects"), 0o755)
			os.WriteFile(filepath.Join(home, ".config", "agentbus", "projects", "demo.toml"), []byte("x"), 0o644)
		},
		func() { // a template rewritten in place: its directory unchanged
			os.WriteFile(filepath.Join(home, ".config", "agentbus", "projects", "demo.toml"), []byte("xyz"), 0o644)
		},
		func() {
			os.WriteFile(filepath.Join(home, ".config", "agentbus", "config.toml"), []byte("[broker]\n"), 0o644)
		},
		func() { os.WriteFile(roles, []byte("x"), 0o644) },
		func() { os.Remove(filepath.Join(home, ".config", "agentbus", "projects", "demo.toml")) },
	}
	for i, step := range steps {
		step()
		b := aclFingerprint(getenv)
		if b == a {
			t.Errorf("step %d: fingerprint unchanged", i)
		}
		a = b
	}
}

// The watcher publishes a round at start and another on a kick.
func TestWatchACLPublishesAndKicks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &aclFake{answers: map[string][]aclAnswer{"check": {{out: aclJSONDrift}, {out: aclJSONInSync}}}}
	w := aclWatchOf(f, "")
	st := &shared{}
	done := make(chan struct{})
	go func() { watchACL(ctx, st, w, func() string { return "same" }); close(done) }()
	waitFor := func(state string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			st.mu.Lock()
			s := st.acl.Rep.State
			st.mu.Unlock()
			if s == state {
				return
			}
		}
		t.Fatalf("never %s", state)
	}
	waitFor(aclDrift)
	w.Kick()
	waitFor(aclInSync)
	cancel()
	<-done
}

// A global block holds every line: none is the person's to confirm, even
// one the block does not name.
func TestACLPersonLinesUnderABlock(t *testing.T) {
	v := aclView{Known: true, Rep: aclReport{State: aclDrift, Digest: "0123456789abcdef", Lines: []aclLine{{Kind: "+", User: "agent"}}}}
	if len(v.personLines()) != 1 {
		t.Fatalf("control: %+v", v.personLines())
	}
	v.Rep.Blocked = []string{"the default user is on"}
	if got := v.personLines(); len(got) != 0 {
		t.Errorf("under a block: %+v", got)
	}
}

// A sync is never killed by busmon (security S-2b-2): busmon quitting while
// a sync child runs leaves that child's context live, with no deadline; a
// check is bounded by busmon's wait and quit.
func TestACLSyncChildIsNeverKilled(t *testing.T) {
	type seen struct {
		deadline bool
		err      error
	}
	got := map[string]seen{}
	f := &aclFake{answers: map[string][]aclAnswer{
		"check": {{out: aclJSONAuto}, {out: aclJSONInSync}},
		"adds":  {{out: `{"state":"drift","summary":"s","lines":[],"digest":"","applied":[{"kind":"+","user":"rev:demo:reviewer-codex","auto":true}]}`}},
		"all":   {{out: `{"state":"in-sync","summary":"x","lines":[],"digest":"","applied":[]}`}},
	}}
	var quit func()
	w := newACLWatch(func(ctx context.Context, args ...string) ([]byte, int, error) {
		verb := "check"
		if len(args) > 2 && args[1] == "sync" {
			verb = strings.TrimPrefix(args[2], "--")
			quit() // busmon quits while the sync runs
		}
		_, has := ctx.Deadline()
		got[verb] = seen{has, ctx.Err()}
		return f.run(ctx, args...)
	}, func(context.Context) string { return "" })
	for _, call := range []func(context.Context){
		func(ctx context.Context) { w.Round(ctx, time.Now()) },
		func(ctx context.Context) { w.SyncAll(ctx, "abcdef0123456789", "charlie") },
	} {
		ctx, stop := context.WithCancel(context.Background())
		quit = stop
		call(ctx)
		stop()
	}
	for _, verb := range []string{"adds", "all"} {
		if s, ok := got[verb]; !ok || s.deadline || s.err != nil {
			t.Errorf("%s: a sync child can be killed: %+v (run %v)", verb, s, ok)
		}
	}
	if s := got["check"]; !s.deadline {
		t.Error("a check is not bounded by busmon's wait")
	}
}
