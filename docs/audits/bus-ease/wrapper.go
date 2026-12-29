package busease

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/economy"
)

// wrapperConfig is what the program reads beside itself when it runs under
// the name agentbus: a client may start commands with an environment of its
// own, so none of it comes from there.
type wrapperConfig struct {
	Real string   `json:"real"` // the agentbus under test
	Log  string   `json:"log"`
	Env  []string `json:"env"` // the run's project, identity, broker and home
}

// call is one line of the log: closed names and numbers, no word of a
// command line.
type call struct {
	Verb  string   `json:"verb"`
	Code  int      `json:"code"`
	Shell string   `json:"shell,omitempty"` // the shell call it ran in
	After []string `json:"after,omitempty"` // what an agentbus verb of that shell call is piped to
}

// brokerFlags name another broker: the run has one.
var brokerFlags = []string{"--url", "-u", "--host", "-H"}

// ownEnv are the variables that name a broker, an identity or a session: a
// run gets none of the machine's.
func ownEnv(name string) bool {
	for _, p := range []string{"AGENT_BUS_", "AGENTBUS_", "REDIS_", "ROLES_TOML", "CLAUDE_CODE_", "CLAUDECODE", "CLAUDE_ENV_FILE", "BASH_ENV", "BASH_FUNC_agentbus"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func cleanEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		if name, _, _ := strings.Cut(kv, "="); !ownEnv(name) {
			out = append(out, kv)
		}
	}
	return out
}

// wrapper is the program under the name agentbus: it runs the real one on
// the run's broker and logs the call.
func wrapper(args []string) int {
	exe, err := os.Executable()
	if err != nil {
		return wrapperFailed(err)
	}
	text, err := os.ReadFile(exe + ".json")
	if err != nil {
		return wrapperFailed(err)
	}
	var cfg wrapperConfig
	if err := json.Unmarshal(text, &cfg); err != nil {
		return wrapperFailed(err)
	}
	c := call{Verb: verbOf(args)}
	if c.Shell, c.After = shellCall(os.Getppid()); c.Shell == "" {
		// `sh -c "agentbus …"`: the shell became this process, with no pipe.
		_, start := procStat(os.Getpid())
		c.Shell = strconv.Itoa(os.Getpid()) + "." + start
	}
	if f := otherBroker(args); f != "" {
		fmt.Fprintf(os.Stderr, "agentbus: %s is not for this project: its broker is set\n", f)
		c.Code = 1
	} else {
		cmd := exec.Command(cfg.Real, args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		cmd.Env = append(cleanEnv(os.Environ()), cfg.Env...)
		err := cmd.Run()
		var exit *exec.ExitError
		switch {
		case errors.As(err, &exit):
			c.Code = exit.ExitCode()
		case err != nil:
			return wrapperFailed(err)
		}
	}
	line, _ := json.Marshal(c)
	f, err := os.OpenFile(cfg.Log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.Write(append(line, '\n'))
		f.Close()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bus-ease: this call is not counted:", err)
	}
	return c.Code
}

func wrapperFailed(err error) int {
	fmt.Fprintln(os.Stderr, "bus-ease wrapper:", err)
	return 1
}

// otherBroker is the flag before the verb that names a broker, "" for none.
func otherBroker(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") && verbOf([]string{a}) != "other" {
			return ""
		}
		for _, f := range brokerFlags {
			if a == f || strings.HasPrefix(a, f+"=") {
				return f
			}
		}
	}
	return ""
}

// requestActs are the acts of request, its closed table.
var requestActs = map[string]bool{"accept": true, "review": true, "block": true, "done": true, "next": true, "branch": true, "send": true}

// verbOf is the verb by economy's closed table, else "other".
func verbOf(args []string) string {
	class := economy.Class("Bash", "agentbus "+strings.Join(args, " "))
	verb := strings.TrimPrefix(class, "Bash:agentbus ")
	if strings.HasPrefix(verb, "run ") {
		return "run"
	}
	if i := slices.Index(args, "request"); verb == "request" && i >= 0 && i+1 < len(args) && requestActs[args[i+1]] {
		return verb + " " + args[i+1]
	}
	return verb
}

// shellCall is the shell call a process pid belongs to (its outermost
// process with the same command line, so a subshell is not another call) and
// what an agentbus verb in it is piped to. "" when /proc does not say.
func shellCall(pid int) (id string, after []string) {
	argv := cmdline(pid)
	script, ok := shellScript(argv)
	if !ok {
		return "", nil
	}
	ppid, start := procStat(pid)
	for ppid > 1 && strings.Join(cmdline(ppid), "\x00") == strings.Join(argv, "\x00") {
		pid = ppid
		ppid, start = procStat(pid)
	}
	return strconv.Itoa(pid) + "." + start, economy.PipesOf(evaluated(script)).After
}

func cmdline(pid int) []string {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil || len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

// procStat is a process's parent and start time.
func procStat(pid int) (ppid int, start string) {
	b, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	_, rest, _ := strings.Cut(string(b), ") ") // the name before it may hold spaces
	f := strings.Fields(rest)
	if len(f) < 20 {
		return 0, ""
	}
	ppid, _ = strconv.Atoi(f[1])
	return ppid, f[19]
}

var (
	shells  = regexp.MustCompile(`^(ba|z|da|k)?sh$`)
	dashC   = regexp.MustCompile(`^-[a-z]*c$`)
	evalled = regexp.MustCompile(`(?:^|[\s;&|{(])\\?'?eval'?\s+`)
)

// shellScript is the command text of `sh -c TEXT`.
func shellScript(argv []string) (string, bool) {
	if len(argv) == 0 || !shells.MatchString(strings.TrimPrefix(filepath.Base(argv[0]), "-")) {
		return "", false
	}
	for i, a := range argv[1:] {
		if dashC.MatchString(a) && i+2 < len(argv) {
			return argv[i+2], true
		}
	}
	return "", false
}

// evaluated is the text a client's shell wrapper evals (Claude Code runs
// `… && eval 'THE COMMAND' < /dev/null`), else the script itself.
func evaluated(script string) string {
	var texts []string
	for rest := script; ; {
		at := evalled.FindStringIndex(rest)
		if at == nil {
			break
		}
		rest = rest[at[1]:]
		text, n := shellWord(rest)
		texts = append(texts, text)
		rest = rest[n:]
	}
	if len(texts) == 0 {
		return script
	}
	return strings.Join(texts, "\n")
}

// shellWord is the word s begins with, its quotes removed, and its length.
func shellWord(s string) (string, int) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case ' ', '\t', '\n', ';', '&', '|', '<', '>', '(', ')':
			return b.String(), i
		case '\'':
			for i++; i < len(s) && s[i] != '\''; i++ {
				b.WriteByte(s[i])
			}
		case '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\\\"$`", s[i+1]) >= 0 {
					i++
				}
				b.WriteByte(s[i])
			}
		case '\\':
			if i++; i < len(s) {
				b.WriteByte(s[i])
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), len(s)
}
