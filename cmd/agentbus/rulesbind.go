package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/notify"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// rulesBind is what the caller binding reads (codex-auto-approve §4 A, "The
// name bound to the caller"). It holds no bus: the proof comes from the
// holder alone, which no agent can steer, and reads no broker key, so a
// snapshot an agent wrote into {p}:agents proves nothing, and the reviewer
// ACL user's denied SCAN cannot stop it.
type rulesBind struct {
	Getenv   func(string) string
	IsRules  func(role string) bool // the manifest's rules roles; nil when it cannot be read: nothing bound
	Terms    func(ctx context.Context, project string) ([]termhost.Term, error)
	Ancestor func(candidates []int, self int) (int, bool)
	Start    func(pid int) (uint64, error)
	Self     int
	Log      func(line string) error // one line per call that passes the binding
}

// realRulesBind reads the launcher's manifest (ROLES_TOML, else the
// repository's), the project's existing Codex rules file, the holder and
// /proc.
func realRulesBind(project string) rulesBind {
	d := rulesBind{Getenv: os.Getenv, Terms: identTerms, Ancestor: dispatch.AncestorAmong, Start: dispatch.ProcStart, Self: os.Getpid(),
		Log: func(line string) error { return appendRulesLog(os.Getenv, project, line) }}
	var isRules func(string) bool
	if path, err := manifestPath(os.Environ()); err == nil && path != "" {
		if m, err := rolecfg.Load(path); err == nil {
			isRules = m.IsRulesRole
		}
	}
	file, err := rolecfg.CodexRulesRoles(os.Getenv, project)
	d.IsRules = rulesNames(isRules, file, err)
	return d
}

// rulesNames is who the binding covers: the manifest's rules roles and every
// role the project's existing rules file allows, whatever build wrote it (an
// upgrade leaves an old file in place until a rules role relaunches:
// concierge-rules-s1). A file that cannot be read binds every writer: what it
// allows is unknown. nil when nothing is bound.
func rulesNames(isRules func(string) bool, file []string, fileErr error) func(string) bool {
	if fileErr != nil {
		return func(string) bool { return true }
	}
	if len(file) == 0 {
		return isRules
	}
	return func(role string) bool { return slices.Contains(file, role) || (isRules != nil && isRules(role)) }
}

// rulesWriter is the name a command writes or drains as, for the verbs a
// rules file allows that act as a role: status's and report's author (the
// first argument left after report's flags, as sendReport reads it), a
// verdict's author as the ledger records it (senderIdentity: the agent, else
// the person's identity), the agent a subscribe reads for. "" for any other
// command, or one that will not parse (it fails on its own).
func rulesWriter(getenv func(string) string, cmd string, rest []string) string {
	switch cmd {
	case "status":
		if len(rest) > 0 {
			return rest[0]
		}
	case "report":
		if ra, err := parseReportArgs(rest); err == nil && len(ra.rest) > 0 {
			return ra.rest[0]
		}
	case "subscribe", "watch":
		// A drain acknowledges the role's waiting entries: it is bound like
		// a write (onboarding-hardening §8.2, the CODEX_HOME caveat). Every
		// form is, whatever its flags; one that will not parse exits before
		// any read.
		if sa, err := parseSubscribeArgs(rest); err == nil {
			return sa.agent
		}
	case "verdict":
		// The name the ledger records: the agent, else the person's identity
		// (main writes the verdict as senderIdentity). Binding only
		// AGENT_BUS_AGENT let a person-fallback verdict pass unbound (security F1).
		name, _ := senderIdentity(getenv)
		return name
	}
	return ""
}

// bindRulesCaller runs before the bus. It takes verdict's --as <a> (only first
// after the verb, equal to AGENT_BUS_AGENT, exit 2 otherwise) and removes it.
// Then, when the name written as is a rules role, it requires the holder's
// proof that this process runs in that role's own terminal, else exit 1:
// nothing reaches the broker. A passed call is logged. Every other name is
// unchanged.
func bindRulesCaller(ctx context.Context, d rulesBind, project string, args []string) ([]string, int, error) {
	if len(args) == 0 {
		return args, 0, nil
	}
	cmd, rest := args[0], args[1:]
	if cmd == "verdict" {
		var err error
		if rest, err = verdictAs(d.Getenv, rest); err != nil {
			return args, 2, err
		}
		args = append([]string{cmd}, rest...)
	}
	who := rulesWriter(d.Getenv, cmd, rest)
	if who == "" || d.IsRules == nil || !d.IsRules(who) {
		return args, 0, nil
	}
	t, err := holderSelf(ctx, d, project, who)
	if err != nil {
		return args, 1, fmt.Errorf("%s %s refused: only %s's own session writes as %s (%v)", cmd, who, who, who, err)
	}
	if d.Log != nil {
		line := fmt.Sprintf("%s %s %s term=%s pid=%d", time.Now().UTC().Format(time.RFC3339), who, cmd, t.ID, d.Self)
		if err := d.Log(line); err != nil {
			fmt.Fprintf(os.Stderr, "agentbus: the call is allowed, but its log line was not written: %v\n", err)
		}
	}
	return args, 0, nil
}

// verdictAs checks and removes verdict's --as <a>.
func verdictAs(getenv func(string) string, rest []string) ([]string, error) {
	i := slices.Index(rest, "--as")
	if i < 0 {
		return rest, nil
	}
	if i != 0 {
		return rest, errors.New("verdict: --as is accepted only first after the verb: verdict --as <you> …")
	}
	if len(rest) < 2 || !bus.ValidName(rest[1]) {
		return rest, errors.New("verdict: --as takes your agent name")
	}
	if slices.Contains(rest[2:], "--as") {
		return rest, errors.New("verdict: --as is given once")
	}
	if self := agentIdentity(getenv); rest[1] != self {
		return rest, fmt.Errorf("verdict: --as %s, but this process is %q (AGENT_BUS_AGENT): refused", rest[1], self)
	}
	return rest[2:], nil
}

// holderSelf is the holder's proof that this process runs in project's alive
// terminal named agent: the program the holder spawned there is an ancestor
// of this process, with the start time the holder recorded. AGENTBUS_TERM_ID
// is neither needed nor trusted.
func holderSelf(ctx context.Context, d rulesBind, project, agent string) (termhost.Term, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	terms, err := d.Terms(ctx, project)
	if err != nil {
		return termhost.Term{}, fmt.Errorf("the holder could not be read: %w", err)
	}
	for _, t := range terms {
		if t.Name != agent || t.Project != project || !t.Alive {
			continue
		}
		if _, _, ok := termHoldsSelf(t, d.Self, d.Ancestor, d.Start); ok {
			return t, nil
		}
	}
	return termhost.Term{}, errors.New("no terminal of " + agent + " on the holder runs this process")
}

// identTerms are project's terminals on its holders (a seam for tests): what
// holderSelf looks for this process in.
var identTerms = func(ctx context.Context, project string) ([]termhost.Term, error) {
	h, err := holder.NewHost(project, holder.BuildID(), os.Getenv)
	if err != nil {
		return nil, err
	}
	return h.List(ctx, project)
}

// termHoldsSelf: t's spawned program is an ancestor of self, and its start
// time, read now, is the one the holder recorded (an unreadable one fails).
func termHoldsSelf(t termhost.Term, self int, ancestor func([]int, int) (int, bool), start func(int) (uint64, error)) (int, uint64, bool) {
	if t.PID <= 0 {
		return 0, 0, false
	}
	pid, ok := ancestor([]int{t.PID}, self)
	if !ok {
		return 0, 0, false
	}
	s, err := start(pid)
	if err != nil || s != t.PIDStart {
		return 0, 0, false
	}
	return pid, s, true
}

// appendRulesLog appends line to <state>/codex-rules/<project>.log (0600 in a
// 0700 folder), the record of every call the rules file let through.
func appendRulesLog(getenv func(string) string, project, line string) error {
	dir := notify.StateDir(getenv)
	if dir == "" {
		return errors.New("no state folder (XDG_STATE_HOME or HOME)")
	}
	dir = filepath.Join(dir, "codex-rules")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, project+".log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(line + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
