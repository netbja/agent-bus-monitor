package busmon

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Details on a merge's card opens the PR's page (2026-12-31-busmon-chat-simple-design.md
// §4.7). No test here can reach a real browser: the PATH has the world's own programs only.

// prRepo is long: a link to it takes more than a row at 80 columns.
const (
	prRepo = "a-repository-with-a-name-that-is-as-long-as-a-forge-lets-it-be-or-nearly"
	prPage = "https://github.com/acme/" + prRepo + "/pull/101"
)

// opener is the program that opens a page on this system (§4.7).
func opener() string {
	if runtime.GOOS == "darwin" {
		return "open"
	}
	return "xdg-open"
}

// detailsWorld is a world whose project is a checkout of acme/prRepo and whose opener
// is script ("" none), with a display and no SSH, more added last. It records each call,
// one argument a line.
func detailsWorld(t *testing.T, script string, more ...string) *approvedWorld {
	t.Helper()
	w := newApprovedWorld(t, forPR(t, "cs5"))
	repo := w.path("repo")
	for _, args := range [][]string{{"init", "-q", repo}, {"-C", repo, "remote", "add", "origin", "git@github.com:acme/" + prRepo + ".git"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	w.write("config/agentbus/projects/"+w.Project+".toml", fmt.Sprintf("working_dir = %q\n", repo))
	for _, name := range []string{"git", "sh", "sleep"} {
		at, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(at, filepath.Join(w.binDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if script != "" {
		w.write("bin/"+opener(), "#!/bin/sh\necho call >> "+w.path("opened")+"\nfor a; do echo \"$a\" >> "+w.path("opened")+"; done\n"+script+"\n")
		if err := os.Chmod(w.path("bin/"+opener()), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w.Extra = append(w.Extra, "PATH="+w.binDir, "DISPLAY=:99", "WAYLAND_DISPLAY=", "SSH_CONNECTION=", "SSH_TTY=")
	w.Extra = append(w.Extra, more...)
	return w
}

// opened is what the opener was called with, "" when it was not.
func (w *approvedWorld) opened() string {
	b, _ := os.ReadFile(w.path("opened"))
	return strings.TrimSpace(string(b))
}

// queue puts PR 101 at head in the queue, with its links: raw, since files_url is a
// field this change brings.
func (w *approvedWorld) queue(head, url, filesURL string) {
	w.t.Helper()
	it := mergeItem(101, "A first one", "someone/first", true)
	it.Head = head
	w.MergeQueue(it)
	b, err := json.Marshal([]bus.MergeItem{it})
	if err != nil {
		w.t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(b, &rows); err != nil {
		w.t.Fatal(err)
	}
	for k, v := range map[string]string{"url": url, "files_url": filesURL} {
		if v != "" {
			rows[0][k] = v
		}
	}
	if b, err = json.Marshal(rows); err != nil {
		w.t.Fatal(err)
	}
	if err := w.R.HSet(bgCtx(), bus.MergeQueueKey(w.Project), "items", b).Err(); err != nil {
		w.t.Fatal(err)
	}
}

// details opens master's chat on PR 101's card and presses its Details.
func (w *approvedWorld) details(t *testing.T, cols int) *Screen {
	t.Helper()
	s := w.Launch(cols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	toCard(t, s, merge101)
	s.Press(KeyRight, KeyEnter)
	return s
}

// linkSaid waits until the card has link, whole, and words beside it; none of the
// other words is there.
func linkSaid(t *testing.T, s *Screen, d time.Duration, link, words string) {
	t.Helper()
	s.Until(d, "the card has the link whole, and says "+words, func() bool {
		all := noSpaces(flatRows(chatRows(s)))
		return strings.Contains(all, noSpaces(link)) && strings.Contains(all, noSpaces(words))
	})
	for _, other := range []string{"sent to your browser", "no browser here", "the browser did not open", "not this PR's page"} {
		if other != words && strings.Contains(noSpaces(flatRows(chatRows(s))), noSpaces(other)) {
			t.Errorf("the card says %q too, want %q alone\n%s", other, words, chatAll(s))
		}
	}
}

// copies presses Enter once more, which copies link by the terminal.
func copies(t *testing.T, s *Screen, link string) {
	t.Helper()
	s.Until(5*time.Second, "a button copies the link", func() bool { _, _, ok := buttonAt(s, "Copy the link"); return ok })
	raw := s.Mark()
	time.Sleep(200 * time.Millisecond)
	s.Press(KeyEnter)
	got := ""
	s.Until(5*time.Second, "Enter again copies", func() bool {
		if m := regexp.MustCompile(`\x1b\]52;c;([A-Za-z0-9+/=]+)`).FindStringSubmatch(s.RawSince(raw)); m != nil {
			b, _ := base64.StdEncoding.DecodeString(m[1])
			got = string(b)
		}
		return got != ""
	})
	if got != link {
		t.Errorf("Enter again copied %q, want %q", got, link)
	}
}

// stillAsked: Details approved nothing, and its card is still there.
func stillAsked(t *testing.T, w *approvedWorld, s *Screen) {
	t.Helper()
	noYes(t, w, s, "Details")
	if _, _, ok := buttonAt(s, "Later"); !ok {
		t.Errorf("the merge's card is gone\n%s", chatAll(s))
	}
}

// TestCs5OpensThePage: Details opens the PR's changed files, else its page, once, as one
// argument; the link stays on the card, whole at 80 columns, and Enter again copies it.
func TestCs5OpensThePage(t *testing.T) {
	head := strings.Repeat("1", 40)
	for name, c := range map[string]struct {
		cols       int
		files, url string
		want       string
	}{
		"its changed files": {80, prPage + "/files", prPage, prPage + "/files"},
		"its page":          {refCols, "", prPage, prPage},
		"letter case":       {refCols, "", strings.Replace(prPage, "acme", "Acme", 1), strings.Replace(prPage, "acme", "Acme", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			w := detailsWorld(t, "exit 0")
			w.queue(head, c.url, c.files)
			s := w.details(t, c.cols)
			linkSaid(t, s, 8*time.Second, c.want, "sent to your browser")
			copies(t, s, c.want)
			if got := w.opened(); got != "call\n"+c.want {
				t.Errorf("%s was called with %q, want once, with %q alone", opener(), got, c.want)
			}
			stillAsked(t, w, s)
		})
	}
}

// TestCs5NoLink: a row with no link opens busmon's own merge page, and no browser.
func TestCs5NoLink(t *testing.T) {
	w := detailsWorld(t, "exit 0")
	w.queue(strings.Repeat("1", 40), "", "")
	s := w.details(t, overCols)
	s.Until(5*time.Second, "busmon's own page is over the chat", func() bool { return chatEdge(s) == 0 && strings.Contains(s.Text(), "A first one") })
	noYes(t, w, s, "Details")
	if got := w.opened(); got != "" {
		t.Errorf("%s was called: %q", opener(), got)
	}
}

// TestCs5NoBrowser: without a display, over SSH, or without the opener, nothing is tried
// and the link is there to copy.
func TestCs5NoBrowser(t *testing.T) {
	for name, c := range map[string]struct {
		script string
		env    []string
	}{
		"no display":     {"exit 0", []string{"DISPLAY="}},
		"SSH_CONNECTION": {"exit 0", []string{"SSH_CONNECTION=10.0.0.1 1 10.0.0.2 22"}},
		"SSH_TTY":        {"exit 0", []string{"SSH_TTY=/dev/pts/9"}},
		"no opener":      {"", nil},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "no display" && runtime.GOOS == "darwin" {
				t.Skip("macOS opens a page with no DISPLAY")
			}
			w := detailsWorld(t, c.script, c.env...)
			w.queue(strings.Repeat("1", 40), prPage, "")
			s := w.details(t, 80)
			linkSaid(t, s, 5*time.Second, prPage, "no browser here")
			copies(t, s, prPage)
			stillAsked(t, w, s)
			if got := w.opened(); got != "" {
				t.Errorf("%s was called: %q", opener(), got)
			}
		})
	}
}

// TestCs5TheOpenerFails: one that fails is said; one that still runs after 5 seconds is
// left running, and busmon answers the keys meanwhile.
func TestCs5TheOpenerFails(t *testing.T) {
	t.Run("it fails", func(t *testing.T) {
		w := detailsWorld(t, "exit 3")
		w.queue(strings.Repeat("1", 40), prPage, "")
		s := w.details(t, refCols)
		linkSaid(t, s, 8*time.Second, prPage, "the browser did not open")
		copies(t, s, prPage)
		stillAsked(t, w, s)
	})
	t.Run("it stays", func(t *testing.T) {
		w := detailsWorld(t, "") // its script needs a path of the world
		w.write("bin/"+opener(), "#!/bin/sh\necho $$ > "+w.path("pid")+"\nexec sleep 60\n")
		if err := os.Chmod(w.path("bin/"+opener()), 0o755); err != nil {
			t.Fatal(err)
		}
		pid := 0
		t.Cleanup(func() {
			if pid > 1 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		})
		w.queue(strings.Repeat("1", 40), prPage, "")
		s := w.details(t, refCols)
		s.Until(5*time.Second, "it runs", func() bool {
			b, _ := os.ReadFile(w.path("pid"))
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
			return pid > 1
		})
		copies(t, s, prPage) // the link is there at once, and the screen is not held
		if strings.Contains(chatAll(s), "sent to your browser") {
			t.Errorf("it is said sent before anything is known\n%s", chatAll(s))
		}
		linkSaid(t, s, 9*time.Second, prPage, "sent to your browser")
		time.Sleep(time.Second)
		if err := syscall.Kill(pid, 0); err != nil {
			t.Errorf("the opener was ended: %v", err)
		}
		stillAsked(t, w, s)
	})
}

// TestCs5NotTheirLink: a link that is not, whole, the page of the very PR on the card or
// its changed files is shown and never opened: the row comes from the broker, where agents
// write, and the person would read another change than the one they merge.
func TestCs5NotTheirLink(t *testing.T) {
	const path = "/acme/" + prRepo
	for name, links := range map[string][]string{
		"another place": {
			"https://github.example" + path + "/pull/101",
			"https://github.com/acme/another/pull/101",
			"https://github.com/another/" + prRepo + "/pull/101",
			"https://github.com" + path + "-not/pull/101",
			"https://github.com@evil.example" + path + "/pull/101",
			"https://someone@github.com" + path + "/pull/101",
			"https://github.com:8443" + path + "/pull/101",
			"http://github.com" + path + "/pull/101",
			"file://github.com" + path + "/pull/101",
			"https://github.com" + strings.Replace(path, "repository", "repo\u017fitory", 1) + "/pull/101", // ſ folds to s
		},
		"another page": {
			"https://github.com" + path + "/pull/102",
			"https://github.com" + path + "/pull/1011",
			"https://github.com" + path + "/pull/101/commits/0123456",
			"https://github.com" + path + "/pull/101?w=1",
			"https://github.com" + path + "/pull/101/files#diff-0",
			"https://github.com" + path + "/releases/download/v1/setup.sh",
			"https://github.com" + path + "/issues/new?title=x",
			"https://github.com" + path + "/pull/101/../../../another/one/pull/101",
			"https://github.com" + path + "/pull/101/%2e%2e/102",
			"https://github.com" + path + `/pull/101\..\102`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := detailsWorld(t, "exit 0")
			head := func(i int) string { return fmt.Sprintf("%040x", 0xabc0000+i) }
			w.queue(head(0), links[0], "")
			s := w.details(t, refCols)
			for i, link := range links {
				if i > 0 { // each at a head of its own: another card
					w.queue(head(i), prPage, link) // the other field is no way round
					s.Until(10*time.Second, "the next card", func() bool {
						_, _, copying := buttonAt(s, "Copy the link")
						return !copying && strings.Contains(chatAll(s), head(i)[:7])
					})
					toCard(t, s, merge101)
					s.Press(KeyRight, KeyEnter)
				}
				linkSaid(t, s, 5*time.Second, link, "not this PR's page")
			}
			copies(t, s, links[len(links)-1])
			stillAsked(t, w, s)
			if got := w.opened(); got != "" {
				t.Errorf("%s was called: %q", opener(), got)
			}
		})
	}
}
