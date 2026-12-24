package main

import (
	"fmt"
	"slices"
	"strings"
)

// rulesVerbs are the verbs a Codex rules file allows
// (rolecfg.CodexRulesText), watch for subscribe's alias.
var rulesVerbs = []string{"verdict", "report", "status", "subscribe", "watch", "gate", "reports", "thread"}

// rulesVerbFlags are the flags of rulesVerbs as reviewed at the head the
// rules ship with: none reads or writes a local path, or picks a broker URL,
// a user, a password, a config or a projects folder. A flag added to one of
// these verbs fails TestRulesVerbFlagsReviewed until it is judged here.
var rulesVerbFlags = map[string][]string{
	"verdict":   {"pr", "subject", "as", "ref", "head", "finding"},                      // finding: kinds from bus.FindingKinds, checked; reads nothing
	"report":    {"auto", "needs", "to", "action", "task", "done", "commit", "no-code"}, // commit: a hex sha, checked; no-code: reply text; neither reads a path
	"status":    nil,
	"subscribe": {"since", "drain", "brief", "loop"},
	"gate":      {"note", "subject", "mine", "by", "dry-run", "as"},
	"reports":   {"unread", "to", "json"},
	"thread":    nil,
}

// auditRulesCall is the flag audit (onboarding-hardening §8.2 item 4,
// security F2 b, c). A call a rules file allows runs outside Codex's
// sandbox, and a prefix rule leaves its trailing words free. So a call of an
// allowed verb in the rules spelling (agentbus --project <p> <verb> …,
// whoever runs it: the file sits in the person's user-wide Codex folder), or
// any call of such a verb from a rules role, is refused before any read or
// write when it carries:
//   - --host or --url (-H, -u, --host=…, --url=…), anywhere: it picks the
//     broker, and a matched call would send its credentials there with no
//     prompt;
//   - a --project (-p, --project=…) other than the leading one, naming
//     another project or none;
//   - words after `gate <agent>` or `subscribe --drain [--brief] <agent>`,
//     which take none: `gate <role> close` matches the gate rule.
//
// extractFlag scans every argument, so a word of a message counts as a flag.
// raw is the command line with its short global flags expanded; args is
// what globalArgs left of it.
func auditRulesCall(d rulesBind, project string, raw, args []string) error {
	if len(args) == 0 || !slices.Contains(rulesVerbs, args[0]) {
		return nil
	}
	spelled := len(raw) >= 3 && raw[0] == "--project" && raw[1] == project && slices.Contains(rulesVerbs, raw[2])
	caller := d.IsRules != nil && d.Getenv != nil && d.IsRules(agentIdentity(d.Getenv))
	if !spelled && !caller {
		return nil
	}
	verb := args[0]
	refuse := func(why string) error {
		return fmt.Errorf("%s refused: %s (a call a Codex rules file allows runs outside the sandbox: agentbus --project %s %s …, with no flag that picks a broker or another project)", verb, why, project, verb)
	}
	start := 0
	if spelled {
		start = 2 // the leading --project <p> is the rule's own
	}
	for i := start; i < len(raw); i++ {
		a := raw[i]
		name, value, hasValue := strings.Cut(a, "=")
		switch {
		case name == "--host" || name == "-H":
			return refuse("--host picks the broker")
		case name == "--url" || name == "-u":
			return refuse("--url picks the broker")
		case name == "--project" || name == "-p":
			if !hasValue {
				if i+1 >= len(raw) {
					return refuse("--project without a project")
				}
				value = raw[i+1]
				i++
			}
			if value != project {
				return refuse(fmt.Sprintf("--project %q is not %s", value, project))
			}
		}
	}
	switch verb {
	case "gate":
		if len(args) > 2 && args[1] != "close" {
			return refuse("gate <agent> takes nothing after the agent")
		}
	case "subscribe", "watch":
		rest := args[1:]
		n := 0
		for n < len(rest) && (rest[n] == "--drain" || rest[n] == "--brief") {
			n++
		}
		if slices.Contains(rest[:n], "--drain") && len(rest) > n+1 {
			return refuse("subscribe --drain [--brief] <agent> takes nothing after the agent")
		}
	}
	return nil
}
