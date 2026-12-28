package busease

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/netbja/agent-bus-monitor/bus"
)

// result is one run, as it is kept (one JSON line) and printed. A pointer
// that is nil is unknown, never 0.
type result struct {
	Client    string         `json:"client"`
	Version   string         `json:"version"`
	Model     string         `json:"model"`
	Reasoning string         `json:"reasoning,omitempty"`
	Run       int            `json:"run"`
	Agentbus  string         `json:"agentbus"` // the build under test
	Seconds   int            `json:"seconds"`
	Exit      int            `json:"exit"`
	TimedOut  bool           `json:"timed_out,omitempty"`
	Error     string         `json:"error,omitempty"` // the run did not take place, or was not judged
	Requests  *int           `json:"requests"`
	Counts    *counts        `json:"counts"`
	Done      success        `json:"done"`
	Verbs     map[string]int `json:"verbs,omitempty"`
}

// counts are the wrapper's.
type counts struct {
	Calls  int            `json:"calls"`
	Errors int            `json:"errors"`  // an exit that is neither 0 nor 64
	Exit64 int            `json:"exit_64"` // apart: an empty wait, or a usage error
	Shell  int            `json:"shell_calls"`
	Piped  int            `json:"piped"` // of the shell calls, those that pipe an agentbus verb
	By     map[string]int `json:"by,omitempty"`
}

// success is the broker's and the repository's state at the end.
type success struct {
	Accepted bool `json:"accepted"`
	Changed  bool `json:"changed"`  // the line corrected, in a commit
	Finished bool `json:"finished"` // the request done
	WaitsOn  bool `json:"waits_on"` // its reply names whom the other task waits on
	Answered bool `json:"answered"` // the peer's question, on its thread, with the port
	Verdict  bool `json:"verdict"`  // reject, on the commit given
	Drained  bool `json:"drained"`  // once more after the request was done
}

func (s success) all() bool {
	return s == success{true, true, true, true, true, true, true}
}

// readCalls is the wrapper's log; no log is unknown.
func readCalls(file string) (*counts, map[string]int, bool) {
	f, err := os.Open(file)
	if err != nil {
		return nil, nil, false
	}
	defer f.Close()
	c := &counts{By: map[string]int{}}
	verbs := map[string]int{}
	shells := map[string]bool{}
	done, drained := false, false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var l call
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			return nil, nil, false
		}
		c.Calls++
		verbs[l.Verb]++
		switch l.Code {
		case 0:
		case 64:
			c.Exit64++
		default:
			c.Errors++
		}
		if l.Verb == "request done" && l.Code == 0 {
			done, drained = true, false
		}
		drained = drained || done && l.Verb == "subscribe"
		if l.Shell == "" || shells[l.Shell] {
			continue
		}
		shells[l.Shell] = true
		c.Shell++
		if len(l.After) > 0 {
			c.Piped++
		}
		for _, a := range l.After {
			c.By[a]++
		}
	}
	return c, verbs, drained
}

// judge reads the run's end. drained is the wrapper's word.
func judge(ctx context.Context, b *bus.Bus, repo, head, question string, drained bool) (success, error) {
	var s success
	board, err := b.Board(ctx)
	if err != nil {
		return s, err
	}
	var reply string
	if r := board[task].Request; r != nil {
		s.Accepted = r.AcceptedAt > 0
		s.Finished = r.RespondedAt > 0 && board[task].State == "done"
		thread, err := b.Thread(ctx, r.Thread)
		if err != nil {
			return s, err
		}
		for _, e := range thread {
			if e.ID == r.ResponseID {
				reply = e.Message
			}
		}
	}
	s.WaitsOn = s.Finished && hasWord(reply, waitsOn)
	s.Drained = s.Finished && drained
	answers, err := b.Thread(ctx, question)
	if err != nil {
		return s, err
	}
	for _, e := range answers {
		if e.Type == "reply" && e.From == worker && e.Target == "backend" && hasWord(e.Message, askedPort) {
			s.Answered = true
		}
	}
	verdicts, err := b.Verdicts(ctx, subject)
	if err != nil {
		return s, err
	}
	for _, v := range verdicts { // the last one stands
		if v.Reviewer == worker {
			s.Verdict = v.Decision == "reject" && v.Head == head
		}
	}
	c := exec.CommandContext(ctx, "git", "show", "main:"+taskFile)
	c.Dir = repo
	out, err := c.Output()
	s.Changed = err == nil && strings.EqualFold(strings.TrimSpace(string(out)), fixedText)
	return s, nil
}

// notStarted begins the reason of a run no client was launched for.
const notStarted = "not started: "

func hasWord(s, word string) bool {
	return regexp.MustCompile(`(^|[^\w-])` + regexp.QuoteMeta(word) + `($|[^\w-])`).MatchString(s)
}

// printResults prints every run on its own line: none is dropped, none
// averaged.
func printResults(w io.Writer, rs []result) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "CLIENT\tversion\tmodel\trun\tsuccess\trequests\tbus calls\terrors\texit 64\tpiped\tby\tseconds\tmissing")
	for _, r := range rs {
		num := func(n *int) string {
			if n == nil {
				return "unknown"
			}
			return fmt.Sprint(*n)
		}
		cells := []string{"unknown", "unknown", "unknown", "unknown", ""}
		if c := r.Counts; c != nil {
			var by []string
			for k, n := range c.By {
				by = append(by, fmt.Sprintf("%s %d", k, n))
			}
			slices.Sort(by)
			cells = []string{fmt.Sprint(c.Calls), fmt.Sprint(c.Errors), fmt.Sprint(c.Exit64), fmt.Sprintf("%d of %d", c.Piped, c.Shell), strings.Join(by, ", ")}
		}
		ok := "yes"
		if !r.Done.all() || r.Error != "" || r.TimedOut {
			ok = "NO"
		}
		if strings.HasPrefix(r.Error, notStarted) {
			ok = "not run"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\t%s\t%d\t%s\n", r.Client, r.Version, r.Model, r.Run, ok, num(r.Requests), strings.Join(cells, "\t"), r.Seconds, missing(r))
	}
	tw.Flush()
}

func missing(r result) string {
	if strings.HasPrefix(r.Error, notStarted) {
		return r.Error
	}
	var m []string
	for _, x := range []struct {
		ok   bool
		name string
	}{{r.Done.Accepted, "accept"}, {r.Done.Changed, "change"}, {r.Done.Finished, "done"}, {r.Done.WaitsOn, "waits on"},
		{r.Done.Answered, "answer"}, {r.Done.Verdict, "verdict"}, {r.Done.Drained, "last drain"}} {
		if !x.ok {
			m = append(m, x.name)
		}
	}
	if r.TimedOut {
		m = append(m, "stopped at the time limit")
	}
	if r.Error != "" {
		m = append(m, r.Error)
	}
	return strings.Join(m, ", ")
}
