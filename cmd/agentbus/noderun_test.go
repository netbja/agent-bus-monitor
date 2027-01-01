package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/frames"
	"github.com/netbja/agent-bus-monitor/internal/noderun"
	"github.com/netbja/agent-bus-monitor/internal/runslot"
	"github.com/netbja/agent-bus-monitor/notify"
)

// fakeSSH is ssh to this machine: the words after "--" are the host and the
// command line that its shell runs, in an environment of the node's alone and
// a home of its own, $FAKE_NODES/<name>. It carries bytes as ssh does, so that
// killing it cuts the link at both ends. FAKE_SSH_DOWN is what a connection
// that fails says; a node's own file ssh-down does it for that node alone,
// ssh-silent never answers, ssh-answer is all it says, and ssh-cut (a frame's
// type, "before" or "after") loses the link at the host's frame of that type;
// "fill" gives the node's one slot to another run then.
func fakeSSH(args []string) int {
	i := slices.Index(args, "--")
	if i < 0 || len(args) != i+3 || slices.Contains(args[:i], "BatchMode=yes") != (args[i+2] == noderun.ServeLine) {
		fmt.Fprintln(os.Stderr, "fake ssh: not our words:", args)
		return 255
	}
	_, name, _ := strings.Cut(args[i+1], "@")
	home := filepath.Join(os.Getenv("FAKE_NODES"), name)
	why := os.Getenv("FAKE_SSH_DOWN")
	if b, err := os.ReadFile(home + "/ssh-down"); err == nil {
		why = string(b)
	}
	if why != "" {
		fmt.Fprintln(os.Stderr, why)
		return 255
	}
	if _, err := os.Stat(home + "/ssh-silent"); err == nil {
		time.Sleep(time.Minute)
		return 255
	}
	if b, err := os.ReadFile(home + "/ssh-answer"); err == nil {
		_, _ = os.Stdout.Write(b)
		return 0
	}
	var cutAt byte
	var cutHow string
	if b, err := os.ReadFile(home + "/ssh-cut"); err == nil {
		_, _ = fmt.Sscan(string(b), &cutAt, &cutHow)
	}
	c := exec.Command("sh", "-c", args[i+2])
	c.Env = []string{"AGENTBUS_E2E_FAKE=agentbus", "HOME=" + home, "XDG_CONFIG_HOME=" + home + "/cfg", "PATH=" + os.Getenv("FAKE_NODE_PATH"), "USER=node"}
	in, _ := c.StdinPipe()
	c.Stdout, c.Stderr = struct{ io.Writer }{os.Stdout}, struct{ io.Writer }{os.Stderr} // pipes of ours: nothing of the link stays with the node
	go func() {
		defer in.Close()
		if cutAt == 0 {
			_, _ = io.Copy(in, os.Stdin)
			return
		}
		for {
			typ, b, err := frames.Read(os.Stdin)
			if err != nil {
				return
			}
			if typ == cutAt && cutHow == "before" {
				os.Exit(255)
			}
			if typ == cutAt && cutHow == "fill" {
				if s, err := runslot.Take(context.Background(), filepath.Join(notify.StateDir(homeOnly(home)), "slots"), 1, 0, nil); err == nil {
					defer s.Release()
				}
			}
			_ = frames.Write(in, typ, b)
			if typ == cutAt && cutHow == "after" {
				os.Exit(255)
			}
		}
	}()
	if err := c.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		return 255
	}
	return 0
}

// nodeWorld is a host with one node, box, and a repository to run from.
type nodeWorld struct {
	t          *testing.T
	repo, home string // home is the node's
	dir        string
}

func newNodeWorld(t *testing.T, nodeConfig string) *nodeWorld {
	t.Helper()
	if testing.Short() {
		t.Skip("runs git and processes")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &nodeWorld{t, filepath.Join(dir, "work"), filepath.Join(dir, "box"), dir}
	putFile(t, filepath.Join(dir, "cfg/agentbus/config.toml"), "[nodes.box]\nssh = \"me@box\"\n")
	w.node("box", nodeConfig)
	putFile(t, filepath.Join(dir, "bin/ssh"), "#!/bin/sh\nAGENTBUS_E2E_FAKE=ssh exec '"+self+"' \"$@\"\n")
	if err := os.Chmod(filepath.Join(dir, "bin/ssh"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Without an agentbus that this machine has installed.
	t.Setenv("FAKE_NODE_PATH", strings.Join(slices.DeleteFunc(filepath.SplitList(os.Getenv("PATH")), func(d string) bool {
		_, err := os.Stat(filepath.Join(d, "agentbus"))
		return err == nil
	}), ":"))
	t.Setenv("FAKE_NODES", dir)
	t.Setenv("PATH", filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("AGENT_BUS_PROJECT", "secret-project")
	t.Setenv(runslot.Env, "") // the suite itself is a capped run
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	if err := os.MkdirAll(w.repo, 0o755); err != nil {
		t.Fatal(err)
	}
	w.git("init", "-q", "-b", "dev")
	t.Chdir(w.repo)
	return w
}

// node makes a node's home, with its agentbus where node add puts it.
func (w *nodeWorld) node(name, config string) string {
	w.t.Helper()
	home := filepath.Join(w.dir, name)
	putFile(w.t, filepath.Join(home, "cfg/agentbus/config.toml"), config)
	self, _ := os.Executable()
	if err := errors.Join(os.MkdirAll(home+"/.local/bin", 0o755), os.Symlink(self, home+"/.local/bin/agentbus")); err != nil {
		w.t.Fatal(err)
	}
	return home
}

// host writes this machine's config.toml.
func (w *nodeWorld) host(text string) {
	w.t.Helper()
	putFile(w.t, filepath.Join(w.dir, "cfg/agentbus/config.toml"), text)
}

func putFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (w *nodeWorld) git(args ...string) string {
	w.t.Helper()
	c := exec.Command("git", append([]string{"-C", w.repo, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	out, err := c.CombinedOutput()
	if err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (w *nodeWorld) write(name, text string) {
	w.t.Helper()
	putFile(w.t, filepath.Join(w.repo, name), text)
}

// run is run --cap --on box of a shell script.
func (w *nodeWorld) run(script string, flags ...string) (code int, out, errs string) {
	w.t.Helper()
	var o, e bytes.Buffer
	args := slices.Concat(flags, []string{"--on", "box", "--", "sh", "-c", script})
	code = runCap(args, os.Getenv, strings.NewReader(""), &o, &e)
	return code, o.String(), e.String()
}

// start is the same in a process of its own.
func (w *nodeWorld) start(script string) (*exec.Cmd, *bytes.Buffer) {
	w.t.Helper()
	self, _ := os.Executable()
	c := exec.Command(self, "run", "--cap", "--on", "box", "--", "sh", "-c", script)
	c.Env = append(os.Environ(), "AGENTBUS_E2E_FAKE=agentbus")
	var errs bytes.Buffer
	c.Stderr = &errs
	if err := c.Start(); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = c.Process.Kill() })
	return c, &errs
}

// tree is a folder's files: mode, then text or link, without git's own.
const tree = `find . -name .git -prune -o ! -type d -print | LC_ALL=C sort | while read -r f; do
 if [ -L "$f" ]; then echo "$f -> $(readlink "$f")"; else x=-; [ -x "$f" ] && x=x; echo "$f $x $(cksum < "$f")"; fi; done`

var ranOn = regexp.MustCompile(`(?m)^agentbus run: on box \(\w+/\w+, .*[0-9.]+ cores\), tree ([0-9a-f]{7}), waited 0s, sent ([0-9.]+ \w+)$`)

// The node's tree is the worktree's, uncommitted changes included, without
// what is both ignored and untracked; the repository here is not touched
// (remote-nodes §4.2, §9).
func TestNodeRunsOnTheSameTree(t *testing.T) {
	w := newNodeWorld(t, "")
	for _, f := range []string{"same", "staged", "unstaged", "deleted", "mode", "sub/file", "kept.log"} {
		w.write(f, f+"\n")
	}
	noise := make([]byte, 100<<10) // what no compression makes small
	_, _ = rand.Read(noise)
	w.write("noise", string(noise))
	w.write(".gitignore", "*.log\n.env\n")
	w.git("add", "-A")
	w.git("add", "-f", "kept.log")
	w.git("commit", "-qm", "one")
	w.write("stashed", "s\n")
	w.git("stash", "-u")
	w.write("staged", "staged now\n")
	w.git("add", "staged")
	w.write("unstaged", "unstaged now\n")
	w.write("new file", "new\n")
	w.write("kept.log", "changed, tracked and ignored\n")
	if err := errors.Join(os.Remove("deleted"), os.Chmod("mode", 0o755), os.Symlink("../same", "sub/link")); err != nil {
		t.Fatal(err)
	}
	want, err := exec.Command("sh", "-c", tree).Output()
	if err != nil {
		t.Fatal(err)
	}
	w.write(".env", "SECRET=1\n")
	w.write("out.log", "ignored\n")
	index, _ := os.ReadFile(".git/index")
	refs := w.git("for-each-ref")

	code, out, errs := w.run(tree + "; exit 7")
	if code != 7 || out != string(want) {
		t.Fatalf("code %d, the node's tree:\n%s\nwant:\n%s\n%s", code, out, want, errs)
	}
	if after, _ := os.ReadFile(".git/index"); !bytes.Equal(after, index) || w.git("for-each-ref") != refs {
		t.Error("the repository's index or its branches changed")
	}
	if !strings.Contains(errs, "ignored by git, so not sent: .env, out.log\n") {
		t.Errorf("a failed run does not name the files not sent:\n%s", errs)
	}
	lines := strings.Split(strings.TrimSpace(errs), "\n")
	m := ranOn.FindStringSubmatch(lines[len(lines)-1])
	if m == nil || !strings.HasSuffix(m[2], " kB") {
		t.Fatalf("the last line does not say where it ran:\n%s", errs)
	}

	// Again: nothing to send. What git ignores on the node stays (a cache), a
	// file the command made goes, one it changed comes back, and is counted.
	if code, _, errs := w.run("echo c > cache.log; echo j > junk; echo x >> same; rm staged"); code != 0 ||
		!strings.Contains(errs, "2 tracked file(s) changed on box") || !strings.Contains(errs, "tree "+m[1]) || !strings.Contains(errs, "sent 0 B") {
		t.Fatalf("code %d\n%s", code, errs)
	}
	// An edit in the same second as the index, of the same length: the copy of
	// the index must not hide it.
	w.write("same", "SAME\n")
	code, out, errs = w.run("cat same staged cache.log; ls junk 2>/dev/null; pwd")
	if code != 0 || !strings.HasPrefix(out, "SAME\nstaged now\nc\n/") || strings.Contains(out, "junk") || !strings.HasPrefix(strings.Split(out, "\n")[3], w.home) {
		t.Fatalf("code %d, %q\n%s", code, out, errs)
	}
	if m := ranOn.FindStringSubmatch(errs); m == nil || !strings.HasSuffix(m[2], " B") || m[2] == "0 B" {
		t.Errorf("a small change is not a small pack:\n%s", errs)
	}
}

// An edit that leaves a file's size and time as the index has them, made in
// the index's own instant, is read again by git only if the index is not
// younger than the file (racy-git.txt): the copy keeps its time.
func TestNodeSeesARacyEdit(t *testing.T) {
	w := newNodeWorld(t, "")
	w.write("f", "one\n")
	w.git("add", "f")
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	set := func() {
		if err := errors.Join(os.Chtimes("f", at, at), os.Chtimes(".git/index", at, at)); err != nil {
			t.Fatal(err)
		}
	}
	w.git("config", "core.trustctime", "false")
	set()
	w.git("update-index", "--refresh")
	set()
	w.write("f", "two\n")
	set()
	if code, out, errs := w.run("cat f"); code != 0 || out != "two\n" {
		t.Fatalf("code %d, %q\n%s", code, out, errs)
	}
}

// The command gets a closed list of this environment, its folder in the
// tree, and nothing on its input.
func TestNodeEnvironment(t *testing.T) {
	w := newNodeWorld(t, "")
	w.write("sub/f", "f\n")
	t.Setenv("LC_TIME", "C")
	t.Setenv("GOFLAGS", "-v")
	t.Setenv("API_TOKEN", "secret")
	t.Chdir("sub")
	code, out, errs := w.run("env; cat; ls; basename $PWD")
	if code != 0 || !strings.Contains(out, "LC_TIME=C\n") || !strings.Contains(out, "GOFLAGS=-v\n") || !strings.HasSuffix(out, "f\nsub\n") {
		t.Fatalf("code %d, %q\n%s", code, out, errs)
	}
	if strings.Contains(out, "secret") || strings.Contains(out, "AGENT_BUS_") {
		t.Errorf("the node got what it must not:\n%s", out)
	}
	if err := os.Mkdir("empty", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir("empty")
	if code, _, errs := w.run("true"); code != 75 || !strings.Contains(errs, "no folder sub/empty") {
		t.Errorf("a folder git does not send: code %d\n%s", code, errs)
	}
}

// What cannot be sent whole, or has no node, is refused by name and runs
// nowhere.
func TestNodeRefusals(t *testing.T) {
	w := newNodeWorld(t, "")
	w.write("a.txt", "a\n")
	refused := func(name string, code int, want string, flags ...string) {
		t.Helper()
		got, out, errs := w.run("echo ran", flags...)
		if got != code || out != "" || !strings.Contains(errs, want) {
			t.Errorf("%s: code %d, %q\n%s", name, got, out, errs)
		}
	}
	refused("a flag above the person's cap", 2, "above limits.command_time", "--time", "99h")

	w.write(".gitattributes", "*.bin filter=lfs\n*.txt filter=nothing\n")
	if code, out, errs := w.run("echo ran"); code != 0 || out != "ran\n" {
		t.Errorf("a filter nothing defines: code %d\n%s", code, errs)
	}
	w.write("big.bin", "b\n")
	refused("git lfs", 2, "big.bin uses Git LFS")
	_ = os.Remove("big.bin")
	w.git("config", "filter.nothing.clean", "cat")
	refused("a filter in use", 2, "a.txt uses the git filter nothing")
	_ = os.Remove(".gitattributes")

	w.write("inner/f", "f\n")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-qm", "x"}} {
		w.git(append([]string{"-C", "inner"}, args...)...)
	}
	refused("a repository inside", 2, "inner is a submodule")
	_ = os.RemoveAll("inner")

	if err := os.Symlink("../../etc/passwd", "out"); err != nil {
		t.Fatal(err)
	}
	refused("a link out of the tree", 75, "box: out is a link out of the tree")
	_ = os.Remove("out")

	t.Setenv("FAKE_SSH_DOWN", "me@box: Permission denied (publickey).")
	refused("no connection", 75, "not run: box: me@box: Permission denied (publickey).")
	t.Setenv("FAKE_SSH_DOWN", "Host key verification failed.")
	refused("an unknown host", 75, "connect once by hand, ssh me@box")
	t.Setenv("FAKE_SSH_DOWN", "")

	var errs bytes.Buffer
	if code := runCap([]string{"--on", "other", "--", "true"}, os.Getenv, nil, io.Discard, &errs); code != 2 || !strings.Contains(errs.String(), `no node "other" (known: box)`) {
		t.Errorf("an unknown node: code %d\n%s", code, &errs)
	}
	if code := runCap([]string{"--on", "--", "true"}, os.Getenv, nil, io.Discard, io.Discard); code != 2 {
		t.Errorf("--on without a node: code %d", code)
	}
	t.Chdir(t.TempDir())
	refused("no repository", 2, "only a git worktree can be sent")
}

// The node's own caps hold, and the host's where they are smaller.
func TestNodeLimits(t *testing.T) {
	for _, c := range []struct {
		file      string
		ask       noderun.Ask
		mem, soft int64
		time      time.Duration
		cpu       int
		said      bool
	}{
		{"", noderun.Ask{}, -1, -1, 30 * time.Minute, 0, false},
		{"", noderun.Ask{Mem: "1048576", Time: "1m0s", CPU: 50}, 1 << 20, 1 << 20, time.Minute, 50, false},
		{"", noderun.Ask{Mem: "99T"}, -1, -1, 30 * time.Minute, 0, true},
		{"[limits]\ncommand_memory = \"2G\"\ncommand_time = \"5m\"\ncommand_cpu = 100\n", noderun.Ask{Mem: "4G", Time: "30m", CPU: 300}, 2 << 30, 0, 5 * time.Minute, 100, true},
		{"[limits]\ncommand_memory = \"off\"\ncommand_time = \"0\"\n", noderun.Ask{Mem: "4G", Time: "30m"}, 4 << 30, 0, 30 * time.Minute, 0, false},
	} {
		c.ask.Argv = []string{"x"}
		getenv := limitsEnv(t, c.file)
		own, _, err := capLimits([]string{"--", "x"}, getenv)
		if err != nil {
			t.Fatal(err)
		}
		if c.mem < 0 {
			c.mem, c.soft = own.Mem, own.Soft
		}
		if c.cpu == 0 {
			c.cpu = own.CPU // a quota on this machine
		}
		l, said, err := nodeLimits(c.ask, getenv)
		if err != nil || l.Mem != c.mem || l.Soft != c.soft || l.Time != c.time || l.CPU > c.cpu || (said != "") != c.said {
			t.Errorf("%q %+v: %+v %q %v", c.file, c.ask, l, said, err)
		}
	}
	for _, a := range []noderun.Ask{{Mem: "x"}, {Time: "-1s"}, {CPU: -1}} {
		a.Argv = []string{"x"}
		if _, _, err := nodeLimits(a, limitsEnv(t, "")); err == nil {
			t.Errorf("%+v: taken", a)
		}
	}
}

// gone waits for a process to end.
func gone(t *testing.T, pid int) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		if b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil && strings.Contains(string(b), ") Z ") {
			return // ended; its parent here may be a container's first process, which reaps nobody
		}
		if time.Now().After(end) {
			t.Fatalf("process %d still runs", pid)
		}
	}
}

// pidIn waits for a file that the node's command writes its pid in.
func pidIn(t *testing.T, path string) int {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if b, _ := os.ReadFile(path); strings.HasSuffix(string(b), "\n") {
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
	}
	t.Fatal("the command did not start")
	return 0
}

// A cut link, a killed runner and a signal each end the command on the node
// and free its slot; a cut is never a failure of the command (§4.3).
func TestNodeCutsAndSignals(t *testing.T) {
	w := newNodeWorld(t, "[limits]\ncommand_slots = 1\ncommand_wait = \"0\"\n")
	w.write("f", "f\n")
	pidfile := filepath.Join(w.home, "pid")
	long := "trap '' HUP; echo $$ > " + pidfile + "; sleep 60; echo finished"
	kill := func(pid int, s syscall.Signal) { t.Helper(); _ = syscall.Kill(pid, s) }
	sshOf := func(host int) int {
		t.Helper()
		out, err := exec.Command("pgrep", "-P", strconv.Itoa(host)).Output()
		pid, cerr := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil || cerr != nil {
			t.Fatalf("no ssh under %d: %q %v", host, out, err)
		}
		return pid
	}
	for _, c := range []struct {
		name string
		hit  func(host int)
		code int
		say  string
	}{
		{"ssh killed", func(host int) { kill(sshOf(host), syscall.SIGKILL) }, 75, "the link to box was lost: result unknown"},
		{"ssh killed under a command that writes", func(host int) { kill(sshOf(host), syscall.SIGKILL) }, 75, "the link to box was lost: result unknown"},
		{"the runner killed", func(host int) { kill(host, syscall.SIGKILL) }, -1, ""},
		{"interrupted", func(host int) { kill(host, syscall.SIGINT) }, 130, "agentbus run: on box"},
		{"stopped", func(host int) { kill(host, syscall.SIGTERM) }, 143, "agentbus run: on box"},
		// The command ignores HUP: asked again, the link is dropped.
		{"asked twice", func(host int) {
			kill(host, syscall.SIGHUP)
			time.Sleep(200 * time.Millisecond)
			kill(host, syscall.SIGHUP)
		}, 129, "what ran there is killed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_ = os.Remove(pidfile)
			script := long
			if strings.HasSuffix(c.name, "writes") { // and that no broken pipe stops
				script = "trap '' PIPE HUP; echo $$ > " + pidfile + "; while :; do echo x; done 2>/dev/null"
			}
			cmd, errs := w.start(script)
			pid := pidIn(t, pidfile)
			c.hit(cmd.Process.Pid)
			_ = cmd.Wait()
			if got := cmd.ProcessState.ExitCode(); got != c.code || !strings.Contains(errs.String(), c.say) {
				t.Errorf("code %d, want %d\n%s", got, c.code, errs)
			}
			gone(t, pid)
			// The slot is free, the same tree usable.
			for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
				if code, _, errs := w.run("true"); code == 0 {
					break
				} else if time.Now().After(end) {
					t.Fatalf("the node is not free: code %d\n%s", code, errs)
				}
			}
		})
	}
	if code, _, errs := w.run("sleep 60", "--time", "300ms"); code != 137 || !strings.Contains(errs, "killed at time cap 300ms") {
		t.Errorf("the host's time cap: code %d\n%s", code, errs)
	}
	// What leaves the command's group does not hold the run.
	start := time.Now()
	if code, out, errs := w.run("setsid sleep 20 & echo done"); code != 0 || out != "done\n" || time.Since(start) > 15*time.Second {
		t.Errorf("a process left behind: code %d, %q after %s\n%s", code, out, time.Since(start), errs)
	}
}

// pausingReader is a reader that stops for a while at the first byte.
type pausingReader struct {
	once sync.Once
	bytes.Buffer
}

func (s *pausingReader) Write(p []byte) (int, error) {
	s.once.Do(func() { time.Sleep(2 * time.Second) })
	return s.Buffer.Write(p)
}

// A link slower than the command loses nothing of its output.
func TestNodeKeepsTheEndOfTheOutput(t *testing.T) {
	w := newNodeWorld(t, "")
	w.write("f", "f\n")
	script := `seq -f "line %010.0f" 1 10000; echo LAST; exit 3`
	want, _ := exec.Command("sh", "-c", script).Output()
	var out pausingReader
	var errs bytes.Buffer
	code := runCap([]string{"--on", "box", "--", "sh", "-c", script}, os.Getenv, nil, &out, &errs)
	if code != 3 || !bytes.Equal(out.Bytes(), want) {
		t.Errorf("code %d, %d bytes of %d\n%s", code, out.Len(), len(want), &errs)
	}
}

// A stop ends the wait for a slot on the node, at once.
func TestNodeStopWhileItWaits(t *testing.T) {
	w := newNodeWorld(t, "[limits]\ncommand_slots = 1\ncommand_wait = \"1m\"\n")
	w.write("f", "f\n")
	pidfile := filepath.Join(w.home, "pid")
	first, _ := w.start("echo $$ > " + pidfile + "; sleep 60")
	pidIn(t, pidfile)
	self, _ := os.Executable()
	c := exec.Command(self, "run", "--cap", "--on", "box", "--", "sh", "-c", "touch "+w.home+"/ran")
	c.Env = append(os.Environ(), "AGENTBUS_E2E_FAKE=agentbus")
	said, err := c.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	line := make([]byte, 256)
	n, _ := said.Read(line) // the wait is said
	if !strings.Contains(string(line[:n]), "waiting for a slot") {
		t.Fatalf("said %q", line[:n])
	}
	start := time.Now()
	_ = c.Process.Signal(syscall.SIGTERM)
	rest, _ := io.ReadAll(said)
	_ = c.Wait()
	if got := c.ProcessState.ExitCode(); got != 143 || time.Since(start) > 10*time.Second || !strings.Contains(string(rest), "stopped before it started") {
		t.Errorf("code %d after %s\n%s", got, time.Since(start), rest)
	}
	if _, err := os.Stat(w.home + "/ran"); err == nil {
		t.Error("the command ran")
	}
	_ = first.Process.Signal(syscall.SIGTERM)
	_ = first.Wait()
}

// Two runs of one worktree at once: each has a tree of its own, and the
// node's slots hold for both.
func TestNodeTwoRunsAtOnce(t *testing.T) {
	w := newNodeWorld(t, "[limits]\ncommand_slots = 1\n")
	w.write("f", "f\n")
	log := filepath.Join(w.home, "log")
	var wg sync.WaitGroup
	var errs [2]string
	for i := range 2 {
		wg.Go(func() {
			var o, e bytes.Buffer
			script := fmt.Sprintf("echo in >> %s; sleep 0.5; echo out $PWD >> %s", log, log)
			if code := runCap([]string{"--on", "box", "--", "sh", "-c", script}, os.Getenv, nil, &o, &e); code != 0 {
				t.Errorf("code %d\n%s", code, &e)
			}
			errs[i] = e.String()
		})
	}
	wg.Wait()
	b, _ := os.ReadFile(log)
	f := strings.Fields(string(b))
	if len(f) != 6 || f[0] != "in" || f[1] != "out" || f[3] != "in" || f[2] == f[5] {
		t.Errorf("two at once, or one tree for two:\n%s", b)
	}
	if !strings.Contains(errs[0]+errs[1], "1 going, the most at once on the node: waiting") {
		t.Errorf("the wait is not said:\n%s", errs)
	}
}

// A key's forced command takes its own form only, and node serve says so
// to a person.
func TestNodeServeForm(t *testing.T) {
	env := func(asked string) func(string) string {
		return func(k string) string {
			if k == "SSH_ORIGINAL_COMMAND" {
				return asked
			}
			return ""
		}
	}
	for _, c := range []struct {
		args  []string
		asked string
		want  string
	}{
		{[]string{"serve"}, "sh", "this key runs only"},
		{[]string{"serve"}, noderun.ServeCommand + "; sh", "this key runs only"},
		{nil, "", "usage"},
		{[]string{"serve", "x"}, "", "usage"},
	} {
		var errs bytes.Buffer
		if code := runNode(c.args, nodeCmdDeps{Getenv: env(c.asked), In: strings.NewReader(""), Out: io.Discard, Err: &errs}); code != 2 || !strings.Contains(errs.String(), c.want) {
			t.Errorf("%q asked %q: code %d\n%s", c.args, c.asked, code, &errs)
		}
	}
}

// The real thing, on demand: AGENTBUS_TEST_SSHD=1, with sshd installed. This
// machine is the node, through a server of the test's own on 127.0.0.1 and a
// key whose forced command is the node's.
func TestNodeThroughARealSSHD(t *testing.T) {
	if os.Getenv("AGENTBUS_TEST_SSHD") == "" {
		t.Skip("on demand: AGENTBUS_TEST_SSHD=1")
	}
	sshd, err := exec.LookPath("sshd")
	if err != nil {
		sshd = "/usr/sbin/sshd"
	}
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Fatal(err)
	}
	w := newNodeWorld(t, "[limits]\ncommand_slots = 1\ncommand_wait = \"0\"\n")
	w.write("f", "f\n")
	dir, err := os.MkdirTemp("/tmp", "abssh") // short: a shared connection's socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("XDG_STATE_HOME", dir+"/s")
	for _, k := range []string{"host", "user"} {
		if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", dir+"/"+k).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	self, _ := os.Executable()
	port, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	pub := func(k string) string {
		b, _ := os.ReadFile(dir + "/" + k + ".pub")
		return strings.TrimSpace(string(b))
	}
	putFile(t, dir+"/serve", "#!/bin/sh\nexec '"+self+"' node serve\n")
	putFile(t, dir+"/keys", fmt.Sprintf("restrict,command=\"sh %s/serve\" %s\n", dir, pub("user")))
	putFile(t, dir+"/known", fmt.Sprintf("[127.0.0.1]:%d %s\n", port, pub("host")))
	putFile(t, dir+"/sshd_config", fmt.Sprintf("Port %d\nListenAddress 127.0.0.1\nHostKey %s/host\nAuthorizedKeysFile %s/keys\nPidFile none\nStrictModes no\nUsePAM no\nPermitRootLogin yes\nSetEnv AGENTBUS_E2E_FAKE=agentbus HOME=%s XDG_CONFIG_HOME=%s/cfg PATH=%s\n",
		port, dir, dir, w.home, w.home, os.Getenv("FAKE_NODE_PATH")))
	putFile(t, dir+"/ssh_config", fmt.Sprintf("Host *\n HostName 127.0.0.1\n Port %d\n IdentityFile %s/user\n IdentitiesOnly yes\n UserKnownHostsFile %s/known\n", port, dir, dir))
	putFile(t, dir+"/bin/ssh", "#!/bin/sh\nexec "+ssh+" -F "+dir+"/ssh_config \"$@\"\n")
	_ = os.Chmod(dir+"/bin/ssh", 0o755)
	t.Setenv("PATH", dir+"/bin:"+os.Getenv("PATH"))
	putFile(t, filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "agentbus/config.toml"), "[nodes.box]\nssh = \"box\"\n")
	server := exec.Command(sshd, "-D", "-e", "-f", dir+"/sshd_config")
	var said bytes.Buffer
	server.Stderr = &said
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = exec.Command(dir+"/bin/ssh", "-o", "ControlPath="+dir+"/s/agentbus/ssh/"+noderun.Key("box"), "-O", "exit", "box").Run()
		_ = server.Process.Kill()
		_ = server.Wait()
	})
	var code int
	var out, errs string
	for range 50 {
		if code, out, errs = w.run("cat f; exit 3"); code != 75 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if code != 3 || out != "f\n" || !ranOn.MatchString(errs) {
		t.Fatalf("code %d, %q\n%s\nsshd: %s", code, out, errs, &said)
	}
	pidfile := filepath.Join(w.home, "pid")
	for _, hit := range []struct {
		name string
		do   func(host int)
		code int
	}{
		{"ssh killed", func(host int) { _ = exec.Command("pkill", "-9", "-P", strconv.Itoa(host)).Run() }, 75},
		{"the runner killed", func(host int) { _ = syscall.Kill(host, syscall.SIGKILL) }, -1},
		{"interrupted", func(host int) { _ = syscall.Kill(host, syscall.SIGINT) }, 130},
	} {
		_ = os.Remove(pidfile)
		cmd, errs := w.start("echo $$ > " + pidfile + "; sleep 60")
		pid := pidIn(t, pidfile)
		hit.do(cmd.Process.Pid)
		_ = cmd.Wait()
		if got := cmd.ProcessState.ExitCode(); got != hit.code {
			t.Errorf("%s: code %d, want %d\n%s", hit.name, got, hit.code, errs)
		}
		gone(t, pid)
	}
	if out, err := exec.Command(dir+"/bin/ssh", "box", "id").CombinedOutput(); err == nil || !strings.Contains(string(out), "this key runs only") {
		t.Errorf("the key runs another command: %v %s", err, out)
	}
}
