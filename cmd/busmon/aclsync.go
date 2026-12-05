package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// The broker's ACL drift in busmon (acl-sync §2, §5, §6; PR 2b). busmon holds
// no admin password: it runs `agentbus acl check --json` and `acl sync` as
// its children, only the agentbus beside its own executable (security S2),
// and only when no agent runs it (the same refusal the child repeats before
// it reads the admin file). A check runs at start, on F5, when the cheap
// local fingerprint of its inputs changes, and every 10 minutes. A reviewer
// addition is applied on its own (`acl sync --adds`); every other line waits
// for the person: v on Now's row, the lines read again in the box, yes typed.
// A failed or partial read is never "in sync": the drift is unknown.

// aclLine is one drift line as acl check --json gives it.
type aclLine struct {
	Kind    string `json:"kind"`
	User    string `json:"user"`
	Detail  string `json:"detail,omitempty"`
	Auto    bool   `json:"auto,omitempty"`
	Blocked string `json:"blocked,omitempty"`
}

// aclReport is acl check --json's answer, and acl sync --json's (Applied,
// Warnings and Error are sync's).
type aclReport struct {
	State    string    `json:"state"`
	Note     string    `json:"note,omitempty"`
	Summary  string    `json:"summary"`
	Lines    []aclLine `json:"lines"`
	Blocked  []string  `json:"blocked,omitempty"`
	Digest   string    `json:"digest"`
	Applied  []aclLine `json:"applied,omitempty"`
	Warnings []string  `json:"warnings,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// The check's states (setup.Check*: busmon does not link the admin package).
const (
	aclOff       = "off"
	aclElsewhere = "elsewhere"
	aclRemote    = "remote"
	aclInSync    = "in-sync"
	aclDrift     = "drift"
)

// aclExitChanged is acl sync --all's exit when the confirmed digest is no
// longer the fresh one (cmd/agentbus exitDriftChanged).
const aclExitChanged = 3

// aclView is what busmon knows of the drift: Known only from a check that
// answered whole; Err when the last one failed (the drift is then unknown,
// never in sync); Refused when busmon may not run one at all.
type aclView struct {
	Known   bool
	Rep     aclReport
	Err     string
	Refused string
	At      time.Time
	Added   []string // the last automatic additions
	AddErr  string   // the last automatic addition failed: why
}

// personLines are the lines the person's yes applies: a removal, a re-rule,
// an addition that is not automatic; none blocked.
func (v aclView) personLines() []aclLine {
	if !v.Known || v.Rep.State != aclDrift || len(v.Rep.Blocked) > 0 {
		return nil
	}
	var out []aclLine
	for _, l := range v.Rep.Lines {
		if l.Blocked == "" && !l.Auto && (l.Kind == "+" || l.Kind == "-" || l.Kind == "~") {
			out = append(out, l)
		}
	}
	return out
}

// autoAdds are the automatic reviewer additions a check shows, none when a
// global block stands.
func (r aclReport) autoAdds() []string {
	if r.State != aclDrift || len(r.Blocked) > 0 {
		return nil
	}
	var out []string
	for _, l := range r.Lines {
		if l.Kind == "+" && l.Auto && l.Blocked == "" {
			out = append(out, l.User)
		}
	}
	return out
}

// aclText is the drift's lines as every screen shows them: each user through
// bus.ShownACLUser (S5), each detail through Preview (C0, C1 and bidi taken
// out, security 2a nit a), one line each.
func aclText(r aclReport) []string {
	var out []string
	for _, l := range r.Lines {
		s := Preview(l.Kind) + " " + aclShown(l.User)
		if l.Detail != "" {
			s += " (" + Preview(l.Detail) + ")"
		}
		if l.Kind == "?" {
			s += " (unknown: left alone)"
		}
		if l.Auto {
			s += " (added on its own)"
		}
		if l.Blocked != "" {
			s += " [blocked: " + Preview(l.Blocked) + "]"
		}
		out = append(out, s)
	}
	for _, b := range r.Blocked {
		out = append(out, "blocked: "+Preview(b))
	}
	return out
}

// aclRunner runs the agentbus beside busmon with args: its stdout and exit
// code; err when it could not run or did not end (no exit code to read).
type aclRunner func(ctx context.Context, args ...string) (out []byte, code int, err error)

// aclBinBeside is the agentbus beside exe (symlinks resolved), or why
// there is none: no PATH, no AGENTBUS_BIN (security S2).
func aclBinBeside(exe string) (string, error) {
	r, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", fmt.Errorf("busmon's own path cannot be resolved (%v)", err)
	}
	p := filepath.Join(filepath.Dir(r), "agentbus")
	fi, err := os.Stat(p)
	switch {
	case err != nil:
		return "", fmt.Errorf("no agentbus beside busmon (%s): the ACL is checked only with it", p)
	case fi.IsDir() || fi.Mode()&0o111 == 0:
		return "", fmt.Errorf("%s is not an executable: the ACL is checked only with the agentbus beside busmon", p)
	}
	return p, nil
}

// aclOutMax bounds what busmon reads of a child's output.
const aclOutMax = 1 << 20

// liveACLRunner runs the agentbus beside this busmon, with this process's
// environment, its output bounded; the child repeats the agent refusal.
func liveACLRunner() aclRunner {
	return func(ctx context.Context, args ...string) ([]byte, int, error) {
		exe, err := os.Executable()
		if err != nil {
			return nil, 0, fmt.Errorf("busmon's own path cannot be read (%v)", err)
		}
		bin, err := aclBinBeside(exe)
		if err != nil {
			return nil, 0, err
		}
		var out, errw boundedBuf
		out.max, errw.max = aclOutMax, 4096
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Environ(), nil, &out, &errw
		err = cmd.Run()
		var ee *exec.ExitError
		switch {
		case ctx.Err() != nil:
			return nil, 0, fmt.Errorf("agentbus %s did not end in time", args[0])
		case errors.As(err, &ee):
			if out.Len() == 0 { // no JSON answer: its own words
				return []byte(lastTextLine(errw.String())), ee.ExitCode(), nil
			}
			return out.Bytes(), ee.ExitCode(), nil
		case err != nil:
			return nil, 0, err
		case out.over:
			return nil, 0, errors.New("agentbus answered more than busmon reads")
		}
		return out.Bytes(), 0, nil
	}
}

// boundedBuf keeps its first max bytes and says when more came.
type boundedBuf struct {
	bytes.Buffer
	max  int
	over bool
}

func (b *boundedBuf) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); len(p) > room {
		b.over = true
		b.Buffer.Write(p[:max(0, room)])
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

var _ io.Writer = (*boundedBuf)(nil)

func lastTextLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// aclWatch runs the checks and the syncs: one at a time (mu), each after the
// agent refusal.
type aclWatch struct {
	run    aclRunner
	refuse func(ctx context.Context) string
	wait   time.Duration // one child's bound
	kick   chan struct{}
	mu     sync.Mutex
}

// aclChildWait bounds a check or a sync (the lock's 10 s wait, the broker).
const aclChildWait = 45 * time.Second

func newACLWatch(run aclRunner, refuse func(ctx context.Context) string) *aclWatch {
	return &aclWatch{run: run, refuse: refuse, wait: aclChildWait, kick: make(chan struct{}, 1)}
}

// liveACLWatch is busmon's: the agentbus beside it, refused under an agent.
func liveACLWatch(getenv func(string) string) *aclWatch {
	return newACLWatch(liveACLRunner(), func(ctx context.Context) string {
		return agentcaller.Refuse(ctx, getenv, agentcaller.Ancestor, "reading or changing the broker's ACL as admin", "busmon")
	})
}

// Kick asks for a check now (F5, after a sync); one waiting is enough.
func (w *aclWatch) Kick() {
	if w == nil {
		return
	}
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// child runs one acl verb and decodes its JSON answer; ok false with why.
func (w *aclWatch) child(ctx context.Context, args ...string) (aclReport, int, error) {
	c, cancel := context.WithTimeout(ctx, w.wait)
	if len(args) > 1 && args[1] == "sync" {
		// A sync writes: busmon never kills it (security S-2b-2). Killed
		// between its live changes and the one ACL SAVE, it would leave them
		// unsaved and unaudited, its own failure path never run. It outlives
		// busmon's quit and its wait; the child bounds itself (the ACL lock's
		// 10 s wait, the broker client's timeouts).
		cancel()
		c, cancel = context.WithCancel(context.WithoutCancel(ctx))
	}
	defer cancel()
	out, code, err := w.run(c, args...)
	if err != nil {
		return aclReport{}, code, err
	}
	var r aclReport
	if jerr := json.Unmarshal(out, &r); jerr != nil {
		if code != 0 {
			return aclReport{}, code, fmt.Errorf("exit %d: %s", code, Preview(lastTextLine(string(out))))
		}
		return aclReport{}, code, fmt.Errorf("its answer is not acl's JSON (%v)", jerr)
	}
	return r, code, nil
}

// check is acl check --json, whole or an error.
func (w *aclWatch) check(ctx context.Context) (aclReport, error) {
	r, code, err := w.child(ctx, "acl", "check", "--json")
	switch {
	case err != nil:
		return aclReport{}, fmt.Errorf("acl check: %v", err)
	case code != 0:
		return aclReport{}, fmt.Errorf("acl check: exit %d", code)
	}
	switch r.State {
	case aclOff, aclElsewhere, aclRemote, aclInSync:
		if len(r.Lines) > 0 || len(r.Blocked) > 0 {
			return aclReport{}, fmt.Errorf("acl check: %s with drift lines", r.State)
		}
	case aclDrift:
		if len(r.Lines) == 0 && len(r.Blocked) == 0 || r.Digest == "" {
			return aclReport{}, errors.New("acl check: a drift with no line or no digest")
		}
	default:
		return aclReport{}, fmt.Errorf("acl check: unknown state %q", Preview(r.State))
	}
	return r, nil
}

// Round is one check, and the automatic additions it shows applied then
// checked again (§6): the view to publish.
func (w *aclWatch) Round(ctx context.Context, now time.Time) aclView {
	w.mu.Lock()
	defer w.mu.Unlock()
	v := aclView{At: now}
	if why := w.refuse(ctx); why != "" {
		v.Refused = why
		return v
	}
	r, err := w.check(ctx)
	if err != nil {
		v.Err = err.Error()
		return v
	}
	v.Known, v.Rep = true, r
	if len(r.autoAdds()) == 0 {
		return v
	}
	s, code, err := w.child(ctx, "acl", "sync", "--adds", "--json")
	for _, l := range s.Applied {
		v.Added = append(v.Added, l.User)
	}
	switch {
	case err != nil:
		v.AddErr = err.Error()
	case s.Error != "":
		v.AddErr = Preview(s.Error)
	case code != 0:
		v.AddErr = fmt.Sprintf("exit %d", code)
	}
	if len(v.Added) == 0 && v.AddErr == "" { // planned again under the lock: nothing left to add
		return v
	}
	if r, err = w.check(ctx); err != nil { // what the additions left: unknown until read
		v.Known, v.Rep, v.Err = false, aclReport{}, err.Error()
		return v
	}
	v.Rep = r
	return v
}

// aclSyncOutcome is acl sync --all's answer to the person's yes.
type aclSyncOutcome struct {
	Applied []aclLine
	Changed *aclReport // the fresh drift, when the confirmed one changed
	Warn    []string
	Err     string
}

// SyncAll is the person's yes (§6): acl sync --all --expect digest --by
// person, after the refusal is checked again. Only busmon's own typed yes
// calls it (security 2a nit b): by is the person busmon runs as.
func (w *aclWatch) SyncAll(ctx context.Context, digest, by string) aclSyncOutcome {
	w.mu.Lock()
	defer w.mu.Unlock()
	if why := w.refuse(ctx); why != "" {
		return aclSyncOutcome{Err: why}
	}
	args := []string{"acl", "sync", "--all", "--expect", digest}
	if bus.ValidName(by) {
		args = append(args, "--by", by)
	}
	r, code, err := w.child(ctx, append(args, "--json")...)
	o := aclSyncOutcome{Applied: r.Applied, Warn: r.Warnings}
	switch {
	case err != nil:
		o.Err = err.Error()
	case code == aclExitChanged:
		if r.State != aclDrift || r.Digest == "" || r.Digest == digest {
			o.Err = "the drift changed, but its new lines cannot be read: look again"
			break
		}
		fresh := r
		fresh.Applied, fresh.Warnings, fresh.Error = nil, nil, ""
		o.Changed = &fresh
	case code != 0 || r.Error != "":
		o.Err = Preview(cmpOr(r.Error, fmt.Sprintf("exit %d", code)))
	}
	return o
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// aclEvery is the unattended re-check; aclFingerEvery how often the cheap
// fingerprint is read.
const (
	aclEvery       = 10 * time.Minute
	aclFingerEvery = 20 * time.Second
)

// aclFingerprint is the check's inputs read without the broker (§5): the
// templates directory's listing, the person's config.toml (broker.reviewers,
// broker.acl), the roles manifest ROLES_TOML names (else the owner
// checkout's, which busmon does not locate: the 10-minute check sees it), its
// own build. A file that cannot be read is part of it, as unreadable.
func aclFingerprint(getenv func(string) string) string {
	var b strings.Builder
	b.WriteString(holder.BuildID())
	stat := func(p string) {
		fi, err := os.Stat(p)
		if err != nil {
			fmt.Fprintf(&b, "|%s:none", p)
			return
		}
		fmt.Fprintf(&b, "|%s:%d:%d", p, fi.Size(), fi.ModTime().UnixNano())
	}
	stat(config.Path(getenv))
	if p := getenv("ROLES_TOML"); p != "" {
		stat(p)
	}
	dir := rolecfg.ProjectsDir(getenv)
	names, err := filepath.Glob(filepath.Join(dir, "*.toml"))
	if err != nil {
		b.WriteString("|templates:unreadable")
	}
	sort.Strings(names)
	for _, n := range names {
		stat(n)
	}
	stat(dir)
	return b.String()
}

// watchACL publishes the drift until ctx ends: at start, on a kick, on a
// fingerprint change, every aclEvery.
func watchACL(ctx context.Context, st *shared, w *aclWatch, finger func() string) {
	fp := finger()
	last := time.Time{}
	t := time.NewTicker(aclFingerEvery)
	defer t.Stop()
	for {
		v := w.Round(ctx, time.Now())
		last = v.At
		if ctx.Err() != nil {
			return
		}
		st.mu.Lock()
		st.acl = v
		st.mu.Unlock()
		for again := false; !again; {
			select {
			case <-ctx.Done():
				return
			case <-w.kick:
				again = true
			case <-t.C:
				if f := finger(); f != fp || time.Since(last) >= aclEvery {
					fp, again = f, true
				}
			}
		}
	}
}
