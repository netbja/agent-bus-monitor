package busmon

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The code of a card (2027-01-02-code-of-card-design.md).

// codeWait is the longest a fact of git takes to be drawn: a pass each 10 s
// (§3.3), its reads, and a slow machine.
const codeWait = 25 * time.Second

// codeWorld is a world whose project has a repository on this machine, its
// delivery base dev: one commit, known as dev and origin/dev.
type codeWorld struct {
	*World
	g     gitRepo
	first string

	obsMu sync.Mutex
	obs   map[string]bus.Observation
}

func newCodeWorld(t *testing.T, step string) *codeWorld {
	t.Helper()
	return codeIn(t, NewWorld(t, forPR(t, step)))
}

// codeIn gives a world its repository.
func codeIn(t *testing.T, in *World) *codeWorld {
	t.Helper()
	w := &codeWorld{World: in}
	w.Set("waiting.popup_after", `"0"`)
	w.g = gitRepo{t, w.path("repo")}
	if err := os.MkdirAll(w.g.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	w.g.git("init", "-q", "-b", "dev")
	w.g.put("a.go", "package a\n\nfunc One() int { return 1 }\n")
	w.g.put("doc.md", "# A\n\ntext\n")
	w.first = w.g.commit("first")
	w.toOrigin(w.first)
	w.write("config/agentbus/projects/"+w.Project+".toml", fmt.Sprintf("working_dir = %q\n[delivery]\nbase = \"dev\"\n", w.g.dir))
	return w
}

// toOrigin makes sha the tip of origin/dev, as a fetch does.
func (w *codeWorld) toOrigin(sha string) { w.g.git("update-ref", "refs/remotes/origin/dev", sha) }

// worktree is a new worktree of branch from dev's first commit, in the folder name.
func (w *codeWorld) worktree(name, branch string) gitRepo {
	w.t.Helper()
	dir := w.path("wt/" + name)
	w.g.git("worktree", "add", "-q", "-b", branch, dir, w.first)
	return gitRepo{w.g.t, dir}
}

// written sets when path was last written.
func written(t *testing.T, g gitRepo, path string, ago time.Duration) {
	t.Helper()
	at := time.Now().Add(-ago)
	if err := os.Chtimes(filepath.Join(g.dir, path), at, at); err != nil {
		t.Fatal(err)
	}
}

// commitAgo commits all of g, made ago.
func commitAgo(g gitRepo, msg string, ago time.Duration) string {
	g.t.Helper()
	at := fmt.Sprintf("@%d +0000", time.Now().Add(-ago).Unix())
	g.t.Setenv("GIT_AUTHOR_DATE", at)
	g.t.Setenv("GIT_COMMITTER_DATE", at)
	defer os.Unsetenv("GIT_AUTHOR_DATE")
	defer os.Unsetenv("GIT_COMMITTER_DATE")
	return g.commit(msg)
}

// observe is what the dispatcher sees of an agent's terminal, renewed until the
// test ends: busy, or quiet since. The agent is one of agentOn's.
func (w *codeWorld) observe(agent string, busy bool, since time.Duration) {
	w.t.Helper()
	st := "idle"
	if busy {
		st = "working"
	}
	w.obsMu.Lock()
	start := w.obs == nil
	if start {
		w.obs = map[string]bus.Observation{}
	}
	w.obs[agent] = bus.Observation{Busy: busy, State: st, Since: time.Now().Add(-since).UnixMilli(), PID: os.Getpid()}
	w.obsMu.Unlock()
	if err := w.putObs(); err != nil {
		w.t.Fatal(err)
	}
	if !start {
		return
	}
	stop, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				_ = w.putObs() // refused once a test has stopped the dispatcher
			}
		}
	}()
	w.t.Cleanup(func() { close(stop); <-ended })
}

func (w *codeWorld) putObs() error {
	w.obsMu.Lock()
	defer w.obsMu.Unlock()
	for n, o := range w.obs {
		o.At = time.Now().UnixMilli()
		w.obs[n] = o
	}
	return w.Bus.FencedPutObserved(bgCtx(), leaseToken, w.obs)
}

// second is the second line of name's card, its frame, its edge and the sign of
// its code left out; "" when the card is not drawn.
func second(s *Screen, name string) string {
	return strings.TrimRight(signRe.ReplaceAllString(secondWhole(s, name), ""), " ")
}

// signRe is the sign of the code, at a card's right (cc2).
var signRe = regexp.MustCompile(`(?:±|\x{F022E} )(\d+)$`)

// secondWhole is the same with the sign.
func secondWhole(s *Screen, name string) string {
	cols := columnsDrawn(s)
	if cols == nil {
		return ""
	}
	_, y, col, ok := CardPos(s, cols, name)
	if !ok {
		return ""
	}
	// its edge, or the selected card's frame, goes; a ▌ in the bar stays
	return strings.TrimLeft(strings.TrimRight(colText(s, cols[col], y+1), " │"), " │▌")
}

var barRe = regexp.MustCompile(`(▰*)([▎▌▊]?)(▱*)`)

// bar is the eight cells of a card's second line: the steps done, and the share
// of the one under way ("" none). ok false with no bar, or another number of cells.
func bar(line string) (done int, share string, ok bool) {
	for _, m := range barRe.FindAllStringSubmatch(line, -1) {
		if len([]rune(m[0])) == 8 {
			return len([]rune(m[1])), m[2], true
		}
	}
	return 0, "", false
}

// afterBar is what follows the bar on a card's second line.
func afterBar(line string) string {
	for _, at := range barRe.FindAllStringIndex(line, -1) {
		if len([]rune(line[at[0]:at[1]])) == 8 {
			return strings.TrimSpace(line[at[1]:])
		}
	}
	return ""
}

// awaitBar waits until name's card has this bar.
func awaitBar(t *testing.T, s *Screen, what, name string, done int, share string) {
	t.Helper()
	if !s.WaitFor(codeWait, func(string) bool {
		d, sh, ok := bar(second(s, name))
		return ok && d == done && sh == share
	}) {
		t.Fatalf("%s: %s's card says %q, want %d steps done and the share %q:\n%s", what, name, second(s, name), done, share, s.Text())
	}
}

// inspector is the Task inspector's lines, its frame left out.
func inspector(s *Screen) (out []string) {
	ix, iy, ok := s.Find("Task inspector")
	if !ok {
		return nil
	}
	for y := iy + 1; y < s.rows; y++ {
		r := []rune(s.Line(y))
		if ix-2 >= len(r) {
			continue
		}
		l := strings.TrimRight(string(r[ix-2:]), " ")
		if strings.Contains(l, "╰") {
			break
		}
		out = append(out, strings.TrimRight(strings.Trim(strings.TrimSpace(l), "│"), " "))
	}
	return out
}

// ccStep is a step's line in the inspector: its group, its mark, what it says.
type ccStep struct{ Group, Mark, Says string }

var (
	ccSteps  = []string{"accepted", "branch", "code", "commits", "review", "approved", "PR", "merged"}
	ccStepRe = regexp.MustCompile(`^\s*([✓·?●○!–◆])\s+(accepted|branch|code|commits|review|approved|PR|merged)(?:\s+(.*))?$`)
)

// readSteps reads the steps from the inspector, and their order.
func readSteps(s *Screen) (steps map[string]ccStep, order []string) {
	steps = map[string]ccStep{}
	group := ""
	for _, l := range inspector(s) {
		switch g := strings.TrimSpace(l); g {
		case "In progress", "Review", "Merge":
			group = g
			continue
		}
		if m := ccStepRe.FindStringSubmatch(l); m != nil {
			if _, twice := steps[m[2]]; !twice {
				steps[m[2]] = ccStep{group, m[1], strings.Join(strings.Fields(m[3]), " ")}
				order = append(order, m[2])
			}
		}
	}
	return steps, order
}

// says waits until the inspector has needle on one line.
func says(t *testing.T, s *Screen, what, needle string) {
	t.Helper()
	if !s.WaitFor(codeWait, func(string) bool { return saysNow(s, needle) }) {
		t.Errorf("%s: the inspector does not say %q:\n%s", what, needle, strings.Join(inspector(s), "\n"))
	}
}

func saysNow(s *Screen, needle string) bool {
	return strings.Contains(strings.Join(strings.Fields(strings.Join(inspector(s), " ")), " "), needle) // a sentence may take two lines
}

// stepIs waits until the inspector gives step this mark and words: a regexp of
// all it says.
func stepIs(t *testing.T, s *Screen, what, step, mark, words string) {
	t.Helper()
	re := regexp.MustCompile("^(?:" + words + ")$")
	var got ccStep
	if !s.WaitFor(codeWait, func(string) bool {
		steps, _ := readSteps(s)
		got = steps[step]
		return strings.Contains(mark, got.Mark) && got.Mark != "" && re.MatchString(got.Says)
	}) {
		t.Errorf("%s: step %q is %+v, want one of %q and %q:\n%s", what, step, got, mark, words, strings.Join(inspector(s), "\n"))
	}
}
