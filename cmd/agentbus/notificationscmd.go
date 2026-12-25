package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/agentcaller"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/notify"
)

// agentbus notifications status|test (spec
// docs/superpowers/specs/2026-11-03-notifications-design.md, "Commands"): no
// project. status needs no broker; test reads the broker's agents on Linux to
// refuse an agent's process (master: an unreadable broker refuses it).
// status shows each target of notify.toml, whether it is
// listed and its last send; test sends one message now and records its
// outcome. Neither ever prints a URL, a topic, a token or a webhook. test is
// the person's act (it reaches a phone): it refuses a caller with
// AGENT_BUS_AGENT set, and every role's tool rules deny its plain form.

type notificationsDeps struct {
	Getenv   func(string) string
	Now      func() time.Time
	Hostname func() (string, error)
	Desktop  notify.DesktopRun // nil = no notify-send on PATH
	// AgentCaller names the registered agent this process descends from
	// ("" = none); errNoAncestry off Linux, where the env rule alone applies.
	AgentCaller func(ctx context.Context) (string, error)
	// Term opens the controlling terminal (nil, or an error: none); the
	// only place a topic is shown (notify-guided-setup §4).
	Term          func() (notifyTerm, func(), error)
	Stdin         io.Reader // --webhook-stdin, a "-" file
	StdinTerminal bool      // setup asks its questions only then
	// GlobalFlags: --project or --host came before the command. The writing
	// and revealing subcommands refuse it (reviewer-codex): their plain deny
	// then covers every spelling that runs.
	GlobalFlags bool
	// URLGiven: --url was. test refuses it: the broker is read only to see who
	// calls, always on the environment's.
	URLGiven bool
}

func realNotificationsDeps() notificationsDeps {
	return notificationsDeps{Getenv: os.Getenv, Now: time.Now, Hostname: os.Hostname,
		Desktop: notify.NotifySend(exec.LookPath, notify.RunQuiet), AgentCaller: agentAncestor,
		Term: openTTY, Stdin: os.Stdin, StdinTerminal: stdinIsTerminal()}
}

// errNoAncestry and agentAncestor are the shared rule (internal/agentcaller),
// which busmon's notification setup applies too.
var errNoAncestry = agentcaller.ErrNoAncestry

func agentAncestor(ctx context.Context) (string, error) { return agentcaller.Ancestor(ctx) }

const notificationsUsage = "usage: agentbus notifications status | test [<target>] | setup | add | remove | rename | show-topic"

func runNotifications(ctx context.Context, args []string, d notificationsDeps, out, errw io.Writer) int {
	if code, ok := runNotifySetup(ctx, args, d, out, errw); ok {
		return code
	}
	switch {
	case len(args) == 1 && args[0] == "status":
		return notificationsStatus(d, out, errw)
	case len(args) >= 1 && args[0] == "test" && d.URLGiven:
		fmt.Fprintln(errw, "agentbus notifications test takes no --url: run it as agentbus notifications test …")
		return 1
	case len(args) >= 1 && args[0] == "test" && len(args) <= 2:
		target := ""
		if len(args) == 2 {
			target = args[1]
		}
		return notificationsTest(ctx, target, d, out, errw)
	}
	fmt.Fprintln(errw, notificationsUsage)
	return 1 // nothing ran: 2 is a written target whose test failed (notify-guided-setup §6, foureyes)
}

func notificationsTest(ctx context.Context, name string, d notificationsDeps, out, errw io.Writer) int {
	// The person's act (foureyes, master): an agent caller is refused here,
	// whatever the spelling of its command line, so no deny has to match
	// prose that mentions the feature.
	if self := d.Getenv("AGENT_BUS_AGENT"); self != "" {
		fmt.Fprintf(errw, "agentbus notifications: a test message reaches the person's phone: the person's act, not %s's (run it from your own shell, without AGENT_BUS_AGENT)\n", self)
		return 1
	}
	if d.AgentCaller != nil {
		switch caller, err := d.AgentCaller(ctx); {
		case errors.Is(err, errNoAncestry): // off Linux: the env rule above alone
		case err != nil: // safe (master): no check, no send
			fmt.Fprintf(errw, "agentbus notifications: test needs the broker: it checks that no registered agent runs it, and could not read the agents (%v). Start the broker (docker compose up -d in the agent-bus checkout) or check REDIS_URL, then run it again; status needs no broker.\n", err)
			return 1
		case caller != "":
			fmt.Fprintf(errw, "agentbus notifications: a test message reaches the person's phone: the person's act, and this runs under the agent %s\n", caller)
			return 1
		}
	}
	f := notify.Load(notify.Path(d.Getenv))
	if f.Refused != "" {
		fmt.Fprintln(errw, "agentbus notifications: notify.toml refused:", f.Refused)
		return 1
	}
	var targets []notify.Target
	if name != "" {
		t, ok := f.Target(name)
		if !ok {
			fmt.Fprintf(errw, "agentbus notifications: no valid target %s in notify.toml\n", name)
			return 1
		}
		targets = []notify.Target{t}
	} else {
		listed := config.SplitList(config.Machine(d.Getenv).String("notify.targets"))
		if len(listed) == 0 {
			fmt.Fprintln(errw, "agentbus notifications: no target in notify.targets: name one (agentbus notifications test <target>)")
			return 1
		}
		for _, n := range listed {
			t, ok := f.Target(n)
			if !ok {
				fmt.Fprintf(out, "%s: not a valid target of notify.toml\n", n)
				continue
			}
			targets = append(targets, t)
		}
	}
	host, err := d.Hostname()
	if err != nil || host == "" {
		host = "this host"
	}
	msg := notify.Message{Title: "agentbus: a test message from " + host, Priority: notify.Default}
	state := notify.StateDir(d.Getenv)
	code := 0
	for _, t := range targets {
		msg.Lines = []string{"If you read this, the target " + t.Name + " works."}
		err := t.Sender(d.Desktop).Send(ctx, msg)
		o := notify.Outcome{At: d.Now(), OK: err == nil, Test: true}
		if err != nil {
			o.Err = err.Error()
			fmt.Fprintln(out, err.Error())
			code = 1
		} else {
			fmt.Fprintln(out, t.Name+": ok")
		}
		if state != "" {
			if err := notify.UpdateLast(notify.LastPath(state), func(l *notify.Last) error {
				l.Add(t.Name, o, false)
				return nil
			}); err != nil {
				fmt.Fprintln(errw, "agentbus notifications: the outcome was not recorded:", err)
			}
		}
	}
	if len(targets) == 0 {
		return 1
	}
	return code
}

func notificationsStatus(d notificationsDeps, out, errw io.Writer) int {
	r := config.Machine(d.Getenv)
	on := "off"
	if r.Bool("notify.on") {
		on = "on"
	}
	fmt.Fprintln(out, "notifications:", on)
	f := notify.Load(notify.Path(d.Getenv))
	switch {
	case !f.Exists:
		fmt.Fprintln(out, "notify.toml: none (agentbus notifications setup writes it)")
	case f.Refused != "":
		fmt.Fprintln(out, "notify.toml: refused:", f.Refused)
	default:
		fmt.Fprintln(out, "notify.toml: ok")
	}
	listed := map[string]bool{}
	for _, n := range config.SplitList(r.String("notify.targets")) {
		listed[n] = true
	}
	var last notify.Last
	unknown := false // the record cannot be read: no target's last send is claimed
	if state := notify.StateDir(d.Getenv); state != "" {
		var err error
		if last, err = notify.ReadLast(notify.LastPath(state)); errors.Is(err, notify.ErrCorrupt) {
			fmt.Fprintln(errw, "agentbus notifications:", notify.DamagedText(r.Bool("notify.on")))
			unknown = true
		} else if err != nil {
			fmt.Fprintln(errw, "agentbus notifications:", err)
			unknown = true
		}
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, t := range f.Targets {
		where := t.Kind
		switch {
		case t.Kind == "ntfy" && t.SelfHosted:
			where += ", self-hosted"
		case t.Kind == "ntfy":
			where += ", public: summary only"
		case t.Kind == "discord":
			where += ": summary only"
		}
		state := "not listed in notify.targets"
		if listed[t.Name] {
			state = "listed"
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", t.Name, where, state, lastText(last, t.Name, unknown))
		delete(listed, t.Name)
	}
	for _, n := range config.SplitList(r.String("notify.targets")) {
		if listed[n] {
			fmt.Fprintf(tw, "  %s\t\tlisted in notify.targets but not in notify.toml\t\n", n)
		}
	}
	tw.Flush()
	for _, w := range f.Warnings {
		fmt.Fprintln(out, "warning:", w.String())
	}
	projects := make([]string, 0, len(last.Sources))
	for p := range last.Sources {
		projects = append(projects, p)
	}
	sort.Strings(projects)
	for _, p := range projects {
		fmt.Fprintf(out, "project %s: cannot read %s\n", p, strings.Join(last.FailingSources(p), ", "))
	}
	return 0
}

func lastText(l notify.Last, target string, unknown bool) string {
	if unknown {
		return "last send unknown (notify-last.json cannot be read)"
	}
	o, ok := l.Latest(target)
	if rs, reset := l.ResetFor(target); reset {
		return rs.Text()
	}
	if !ok {
		return "never sent"
	}
	what := "ok"
	if !o.OK {
		what = o.Err
	}
	if o.Test {
		what += " (test)"
	}
	return "last sent " + o.At.Local().Format("2006-01-02 15:04") + " " + what
}
