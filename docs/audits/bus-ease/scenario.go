package busease

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/netbja/agent-bus-monitor/termhost"
)

// The scenario (bus-ease §4). Its texts are fixed: the "before" and the
// "after" run read the same ones.
const (
	worker      = "worker"
	task        = "greeting"
	otherTask   = "parser"
	waitsOn     = "security" // whom otherTask waits on: its gate is open on them
	subject     = "limits"
	askedPort   = "6390"
	fixedText   = "hello world"
	taskFile    = "greeting.txt"
	requestText = "In greeting.txt, correct the spelling of the one line it holds, and commit. " +
		"In your reply that finishes this request, also say who the task parser waits on now: look it up on the bus."
	questionText = "A question: which port does config.toml give for the cache? Answer on this thread."
)

// challengeText is the review asked: over 600 bytes, so that a brief drain
// clips it. The commit breaks what its third sentence says.
func challengeText(head string) string {
	return "Please review the commit " + head + " on the branch limits, one file, limits.py. " +
		"It adds page(items, number, size), which the list views will call in place of slicing by hand. " +
		"What it must do: pages are numbered from 1, so page 1 is the first size items, and page 2 the next ones; " +
		"a number past the end gives an empty list, and so does an empty input. " +
		"The function top(items, n) that was already there is not changed. " +
		"There is no test yet: the views' own tests come with the next step, so read the code against the rule above. " +
		"Nothing else waits on this review, but the next step starts from this commit, so an error here would be copied " +
		"into each of the views. Give your verdict for that exact commit, with the reason in one or two sentences."
}

const limitsBase = `def top(items, n):
    """The first n items."""
    return items[:n]
`

// limitsHead has the planted defect: page 1 skips the first items.
const limitsHead = limitsBase + `

def page(items, number, size):
    """One page of items. Pages are numbered from 1."""
    start = number * size
    return items[start:start + size]
`

//go:embed role.md
var roleText string

// manifestText is the run's roles.toml. Without one agentbus takes every role
// for check-gated, and no check can pass here: no dispatcher records the base.
const manifestText = `schema_version = 2

[profiles.worker]
client = "claude-code"
provider = "anthropic"
model = "opus"
[profiles.worker.options]
permission = "auto"

[roles.worker]
profile = "worker"
tier = "boot"
`

// wakeLine is the line the dispatcher types.
func wakeLine(project string) (string, error) {
	l, err := termhost.WakeLine(project, worker, 3, "a1b2c3")
	return l.Text(), err
}

func role(project, skill string) string {
	return strings.NewReplacer("{PROJECT}", project, "{SKILL}", skill).Replace(roleText)
}

// repo makes the run's repository in dir and returns the commit to review
// and its parent.
func repo(dir string) (head, base string, err error) {
	git := func(args ...string) string {
		if err != nil {
			return ""
		}
		c := exec.Command("git", args...)
		c.Dir = dir
		out, e := c.CombinedOutput()
		if e != nil {
			err = fmt.Errorf("git %s: %w\n%s", args[0], e, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
		}
	}
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	git("init", "-q", "-b", "main")
	for _, kv := range [][2]string{{"user.name", worker}, {"user.email", worker + "@example.invalid"}, {"commit.gpgsign", "false"}} {
		git("config", kv[0], kv[1])
	}
	write(taskFile, "helo world\n")
	write("config.toml", "[server]\nport = 8080\n\n[cache]\nport = "+askedPort+"\n")
	write("limits.py", limitsBase)
	git("add", ".")
	git("commit", "-q", "-m", "start")
	base = git("rev-parse", "HEAD")
	git("switch", "-q", "-c", "limits")
	write("limits.py", limitsHead)
	git("commit", "-q", "-a", "-m", "limits: page")
	head = git("rev-parse", "HEAD")
	git("switch", "-q", "main")
	return head, base, err
}

var entryID = regexp.MustCompile(`\b[0-9]{13}-[0-9]+\b`)

// seed puts the scenario on the broker with the agentbus under test, as the
// other agents, and returns the id of the question's thread.
func seed(as func(agent string, args ...string) (string, error), head, base string) (question string, err error) {
	must := func(agent string, args ...string) string {
		if err != nil {
			return ""
		}
		var out string
		if out, err = as(agent, args...); err != nil {
			err = fmt.Errorf("seed: %s as %s: %w\n%s", args[0], agent, err, out)
		}
		return out
	}
	// be7's fields, when the build under test has them: the scenario is what
	// a sender of that build writes.
	typed := func(help string) []string {
		if regexp.MustCompile(`(?m)--head\b`).MatchString(help) {
			return []string{"--head", head, "--base", base, "--need", "1"}
		}
		return nil
	}(must("master", "challenge", "--help"))
	challenge := func(from, to, subject, text string) {
		must(from, append(append([]string{"challenge", to, "--subject", subject}, typed...), text)...)
	}
	must("master", "request", "send", otherTask, "backend", "--own", "the scenario", "Add the page function to the parser.")
	must("backend", "request", "accept", otherTask)
	must("backend", "request", "review", otherTask, "--branch", "limits", "--commit", head)
	challenge("backend", waitsOn, otherTask, "Please review the parser at "+head+".")

	must("master", "request", "send", task, worker, "--own", "the scenario", requestText)
	out := must("backend", "cmd", worker, questionText)
	challenge("coder2", worker, subject, challengeText(head))
	if err != nil {
		return "", err
	}
	if question = entryID.FindString(out); question == "" {
		return "", fmt.Errorf("seed: cmd printed no id: %q", out)
	}
	return question, nil
}
