package main

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/cli"
	"github.com/netbja/agent-bus-monitor/holder"
)

// expandArgs rewrites the short flags of the command line to their long
// forms from the table: the global flags before the command, then the
// command's own flags after it. Global shorts are never expanded after the
// command: there -p is a message word (mkdir -p), and -u the flag of four
// commands; --project is read anywhere, so expanding it would write to
// another project. An internal
// entry point, the scripts' roles verbs and an unknown command keep their
// arguments as they are.
func expandArgs(args []string) []string {
	i := 0
	for i < len(args) {
		a := args[i]
		f, ok := globalFlag(a)
		if !ok && !isVersion(a) {
			break
		}
		i++
		if f.Arg != "" && !strings.Contains(a, "=") {
			i++
		}
	}
	i = min(i, len(args))
	out := cli.Expand(globalFlags, nil, args[:i])
	if i == len(args) {
		return out
	}
	name, rest := args[i], args[i+1:]
	c, ok := cli.Lookup(commands, name)
	switch {
	case !ok || c.Internal,
		name == "roles" && (len(rest) == 0 || rest[0] != "doctor"),
		name == "service" && len(rest) > 0 && rest[0] == "run":
		return append(append(out, name), rest...)
	}
	return append(append(out, name), cli.Expand(nil, c.Flags, rest)...)
}

// globals is a command line with its global options taken out.
type globals struct {
	args               []string // the command and its words
	host, url, project string   // "" when not given: an empty value is refused
}

// broker is what bus.Connect takes: --url, else --host, else "".
func (g globals) broker() string {
	if g.url != "" {
		return g.url
	}
	return g.host
}

// given reports whether an option that names a project or a broker was given.
func (g globals) given() bool { return g.host != "" || g.url != "" || g.project != "" }

// set records one global option (cli.SetGlobal).
func (g *globals) set(name, value string) error {
	return cli.SetGlobal(map[string]*string{"--host": &g.host, "--url": &g.url, "--project": &g.project}[name], name, value)
}

// valueGlobal reads a long global option that takes a value at the head of
// words: its name, its value ("" when there is none) and how many words it
// takes, 0 when words starts with something else.
func valueGlobal(words []string) (name, value string, n int) {
	name, value, eq := strings.Cut(words[0], "=")
	if name != "--host" && name != "--url" && name != "--project" {
		return "", "", 0
	}
	switch {
	case eq:
		return name, value, 1
	case len(words) == 1:
		return name, "", 1
	}
	return name, words[1], 2
}

// globalArgs takes the global options out of raw, a command line that
// expandArgs has read (project-admin design §7.1). Before the command: all of
// them, and any other option is refused by its name. After it: the long
// --project, --host and --url, up to a bare "--", and none in a command whose
// trailing words are a message (Text), where they are text and must switch
// neither the project nor the broker.
func globalArgs(raw []string) (globals, error) {
	g, rest, version := globals{}, raw, false
	for len(rest) > 0 {
		if isVersion(rest[0]) {
			version, rest = true, rest[1:]
			continue
		}
		name, value, n := valueGlobal(rest)
		if n == 0 {
			break
		}
		if err := g.set(name, value); err != nil {
			return g, err
		}
		rest = rest[n:]
	}
	if len(rest) > 0 && strings.HasPrefix(rest[0], "-") && rest[0] != "-h" && rest[0] != "--help" {
		return g, fmt.Errorf("refused: unknown option %s before the command; agentbus help lists them", cli.Shown(rest[0]))
	}
	if version {
		g.args = append([]string{"version"}, rest...)
		return g, nil
	}
	g.args = []string{}
	if c, ok := cli.Lookup(commands, first(rest)); !ok || c.Text {
		g.args = append(g.args, rest...)
		return g, nil
	}
	several := takesSeveralProjects(rest)
	for len(rest) > 0 && rest[0] != "--" {
		name, value, n := valueGlobal(rest)
		switch {
		case n == 0:
			g.args, rest = append(g.args, rest[0]), rest[1:]
			continue
		case several && name == "--project" && g.project != "":
			if err := new(globals).set(name, value); err != nil {
				return g, err
			}
			g.args = append(g.args, name, value)
		default:
			if err := g.set(name, value); err != nil {
				return g, err
			}
		}
		rest = rest[n:]
	}
	g.args = append(g.args, rest...)
	return g, nil
}

// takesSeveralProjects: the command reads every --project after the first
// itself. backup, restore and external add take several; mem person recall's is a filter.
func takesSeveralProjects(args []string) bool {
	if args[0] == "backup" || args[0] == "restore" || args[0] == "external" {
		return true
	}
	var verb []string // without a --host or --url that stands among its words
	for rest := args; len(rest) > 0 && len(verb) < 3; {
		if name, _, n := valueGlobal(rest); n > 0 && name != "--project" {
			rest = rest[n:]
			continue
		}
		verb, rest = append(verb, rest[0]), rest[1:]
	}
	return slices.Equal(verb, []string{"mem", "person", "recall"})
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// isVersion: --version, -V's long form, or -v, which came before it.
func isVersion(a string) bool { return a == "--version" || a == "-v" }

// globalFlag reports whether a is a global flag: -p, --project or
// --project=value.
func globalFlag(a string) (cli.Flag, bool) {
	name, _, _ := strings.Cut(a, "=")
	for _, f := range globalFlags {
		if a == "-"+string(f.Short) || name == "--"+f.Long {
			return f, true
		}
	}
	return cli.Flag{}, false
}

// printVersion is agentbus version's output: the protocol, the release, then
// the build its holders are known by (busmon's /drain reads it: the build the
// drain moves to is this binary's, not busmon's).
func printVersion(w io.Writer) {
	fmt.Fprintf(w, "agentbus protocol v%d\nagentbus version %s\nagentbus build %s\n", bus.ProtocolVersion, buildinfo.Version, holder.BuildID())
}

// helpRequest reports whether args (the global flags removed) ask for help,
// and for which command ("" for the index): help [cmd], --help, -h,
// <cmd> [<verb>] --help|-h, or --help as a word of its own anywhere before a
// "--": typed to ask, it was sent or stored as a message's text (idea add
// --help). Within a quoted message it is text, and so are an internal command's
// words, another program's.
func helpRequest(args []string) (string, bool) {
	isHelp := func(s string) bool { return s == "help" || s == "--help" || s == "-h" }
	switch {
	case len(args) == 0:
		return "", false
	case isHelp(args[0]):
		if len(args) > 1 {
			return args[1], true
		}
		return "", true
	case len(args) > 1 && args[1] != "help" && isHelp(args[1]):
		return args[0], true
	}
	c, ok := cli.Lookup(commands, args[0])
	if !ok || c.Internal {
		return "", false
	}
	if len(args) > 2 && args[2] == "-h" && hasVerb(c, args[1]) {
		return args[0], true
	}
	words := args
	if i := slices.Index(args, "--"); i >= 0 {
		words = args[:i]
	}
	if slices.Contains(words, "--help") {
		return args[0], true
	}
	return "", false
}

// hasVerb: w is one of c's verbs, as idea's add, read from its usage.
func hasVerb(c cli.Command, w string) bool {
	return slices.ContainsFunc(c.Usage, func(u string) bool {
		f := strings.Fields(u)
		return len(f) > 1 && f[1] == w
	})
}

// helpUnsent is the line said beside the help when args, a command with a
// message, had words besides --help: they were not sent. "" none.
func helpUnsent(args []string) string {
	if len(args) < 3 || args[0] == "help" {
		return ""
	}
	c, ok := cli.Lookup(commands, args[0])
	n := len(args) - 2 // the command and --help
	if ok && hasVerb(c, args[1]) {
		n--
	}
	if !ok || !c.Text || n <= 0 {
		return ""
	}
	return "nothing was done: --help asks for this help; a message that says --help goes in quotes"
}

// runHelp prints the index, or one command's help: exit 0, or 2 for an
// unknown command.
func runHelp(name string, out, errw io.Writer) int {
	if name == "" {
		cli.Index(out, "agentbus", globalFlags, commands, helpPage)
		return 0
	}
	c, ok := cli.Lookup(commands, name)
	if !ok {
		fmt.Fprintf(errw, "error: unknown command %q; agentbus help lists them\n", cli.Shown(name))
		return 2
	}
	cli.Render(out, "agentbus", c)
	return 0
}

// helpSections groups every command for the top-level help, in the order
// shown (TestEveryCommandInOneSection: each registered command exactly once).
var helpSections = []cli.Section{
	{Title: "AGENT COMMANDS", Names: []string{"status", "report", "reports", "background", "handoff", "park", "checkback"}},
	{Title: "MESSAGE COMMANDS", Names: []string{"cmd", "reply", "notify", "thread", "show", "ask", "asks", "answer", "listen", "subscribe", "history"}},
	{Title: "REVIEW COMMANDS", Names: []string{"challenge", "verdict", "verdicts", "review", "gate", "audit"}},
	{Title: "WORK COMMANDS", Names: []string{"summary", "board", "request", "retro", "mine", "init", "plan", "idea", "merge-queue", "merge", "promote", "deliver", "ci", "run"}},
	{Title: "TERMINAL COMMANDS", Names: []string{"agents", "pop", "retire", "reload", "swap", "swaps", "pane", "bind", "screen", "attach", "self-repair", "pilot"}},
	{Title: "PROJECT COMMANDS", Names: []string{"up", "start", "create", "down", "restart", "pause", "resume", "suspend", "shutdown", "projects", "info", "past", "service", "holder", "dispatch", "missions", "mission", "delivery-base"}},
	{Title: "USAGE COMMANDS", Names: []string{"usage", "budget", "tokens", "economy", "quota", "models", "refresh", "limits"}},
	{Title: "ADMIN COMMANDS", Names: []string{"config", "identity", "notifications", "roles", "health", "backup", "restore", "acl", "external", "update", "mem", "check", "doctor", "term", "version", "help"}},
	{Title: "INTERNAL COMMANDS", Names: []string{"setup", "peer", "fake-client", "statusline", "broker", "agent-enter", "code-intel", "node"}},
}

// helpPage is the top-level help: the sections, then the examples and where
// to read more.
var helpPage = cli.Page{
	Sections:  helpSections,
	Examples:  []string{"agentbus up", "agentbus status", "agentbus board", "agentbus update"},
	LearnMore: []string{"Use `agentbus help <command>` for more about a command."},
}

// environmentBrokerOnly reports whether args is a command that reads the
// environment's broker, or none: --url would be ignored there, and the command
// run on a broker the caller did not name, so main refuses it. They are the
// entry points of hooks, units and launchers, and what acts on this machine's
// own broker. up and start refuse it themselves, notifications too.
func environmentBrokerOnly(args []string) bool {
	verb := ""
	if len(args) > 1 {
		verb = args[1]
	}
	switch args[0] {
	case "acl":
		return true
	case "check":
		return verb == "holder-restart"
	case "roles":
		return verb != "doctor" && verb != "adopt"
	}
	c, ok := cli.Lookup(commands, args[0])
	return ok && c.Internal
}

// refusesOptionsItself: the notifications commands that take no --project,
// --host or --url say so themselves, with exit 1 (project-admin design §7.1).
func refusesOptionsItself(args []string) bool {
	return len(args) > 1 && args[0] == "notifications" &&
		slices.Contains([]string{"setup", "add", "remove", "rename", "show-topic", "test"}, args[1])
}
