package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/frames"
	"github.com/netbja/agent-bus-monitor/internal/noderun"
	"github.com/netbja/agent-bus-monitor/internal/runslot"
	"github.com/netbja/agent-bus-monitor/notify"
)

// full takes the one slot of a machine, given its environment.
func full(t *testing.T, getenv func(string) string) (free func()) {
	t.Helper()
	s, err := runslot.Take(context.Background(), filepath.Join(notify.StateDir(getenv), "slots"), 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Release)
	return s.Release
}

func homeOnly(home string) func(string) string {
	return func(k string) string { return map[string]string{"HOME": home}[k] }
}

// placed runs a command without --on, and says the home it ran in.
func placed(t *testing.T, flags ...string) (code int, home, errs string) {
	t.Helper()
	var o, e bytes.Buffer
	code = runCap(append(flags, "--", "sh", "-c", "echo $HOME; exit 3"), os.Getenv, strings.NewReader(""), &o, &e)
	_ = os.Unsetenv(runslot.Env) // a run here leaves it in its own process
	return code, filepath.Base(strings.TrimSpace(o.String())), e.String()
}

const threeNodes = "[nodes.box]\nssh = \"me@box\"\n[nodes.mid]\nssh = \"me@mid\"\n[nodes.big]\nssh = \"me@big\"\n"

// run.place chooses by who has a slot, then by the most free ones; what has
// none or does not answer is left out (remote-nodes §4.1, §9).
func TestPlace(t *testing.T) {
	w := newNodeWorld(t, "[limits]\ncommand_slots = 1\n")
	w.write("f", "f\n")
	t.Setenv("HOME", filepath.Join(w.dir, "here"))
	w.node("mid", "[limits]\ncommand_slots = 2\n")
	big := w.node("big", "[limits]\ncommand_slots = 5\n")
	expect := func(what, wantHome, wantSaid string, flags ...string) {
		t.Helper()
		code, home, errs := placed(t, flags...)
		if code != 3 || home != wantHome || !strings.Contains(errs, wantSaid) {
			t.Errorf("%s: code %d in %q, want %q and %q\n%s", what, code, home, wantHome, wantSaid, errs)
		}
	}
	const one = "[limits]\ncommand_slots = 1\ncommand_wait = \"0\"\n"
	w.host(threeNodes)
	if _, home, errs := placed(t); home != "here" || errs != "" {
		t.Errorf("by default: in %q\n%s", home, errs)
	}
	w.host(one + "[run]\nplace = \"auto\"\n" + threeNodes)
	expect("auto, a slot here", "here", "agentbus run: on this machine ("+runtime.GOOS+"/"+runtime.GOARCH+"), waited 0s\n")
	w.host(one + "[run]\nplace = \"node\"\n" + threeNodes)
	expect("a node first", "big", "agentbus run: on big (")
	expect("--on local", "here", "", "--on", "local")
	w.host(one + "[run]\nplace = \"node\"\n" + strings.Replace(threeNodes, "me@big\"\n", "me@big\"\nslots = 1\n", 1))
	expect("the person's number for a node", "mid", "on mid (")
	w.host(one + "[run]\nplace = \"node\"\n" + threeNodes)

	// A run inside a run stays where it is.
	t.Setenv(runslot.Env, "1")
	if code, home, errs := placed(t); code != 3 || home != "here" || errs != "" {
		t.Errorf("a run in a run: code %d in %q\n%s", code, home, errs)
	}
	t.Setenv(runslot.Env, "")

	// What cannot be sent runs here, and says why.
	w.write(".gitattributes", "*.bin filter=lfs\n")
	w.write("x.bin", "x\n")
	expect("a tree that cannot be sent", "here", "not run there, so here: x.bin uses Git LFS")
	_ = os.Remove("x.bin")

	w.host(one + "[run]\nplace = \"auto\"\n" + threeNodes)
	free := full(t, os.Getenv)
	expect("auto, none here", "big", "on big (")
	putFile(t, big+"/ssh-silent", "")
	start := time.Now()
	expect("the biggest is silent", "mid", "on mid (")
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("the silent one held the run %s", d)
	}
	freeBox := full(t, homeOnly(w.home))
	// Two slots: one held leaves one free.
	freeMid := full(t, homeOnly(filepath.Join(w.dir, "mid")))
	expect("one free of two", "mid", "on mid (")
	_ = os.Remove(big + "/ssh-silent")
	putFile(t, big+"/ssh-down", "me@big: Connection refused")
	s2, err := runslot.Take(context.Background(), filepath.Join(notify.StateDir(homeOnly(filepath.Join(w.dir, "mid"))), "slots"), 2, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	code, _, errs := placed(t)
	if code != 75 || !strings.Contains(errs, "big left out for 1m0s: me@big: Connection refused") || !strings.Contains(errs, "1 going, the most at once on this machine") {
		t.Errorf("all full: code %d\n%s", code, errs)
	}
	free()
	expect("all full but here", "here", "on this machine")
	s2.Release()
	freeMid()
	freeBox()

	// The one that did not answer is not asked for a minute, then again.
	_ = os.Remove(big + "/ssh-down")
	w.host(one + "[run]\nplace = \"node\"\n" + threeNodes)
	expect("left out", "mid", "on mid (")
	down := filepath.Join(notify.StateDir(os.Getenv), "nodes/big.down")
	old := time.Now().Add(-2 * askAgainAfter)
	if err := os.Chtimes(down, old, old); err != nil {
		t.Fatal(err)
	}
	expect("asked again", "big", "on big (")
	if _, err := os.Stat(down); err == nil {
		t.Error("its trouble is kept once it answered")
	}
}

// A link lost before the run is sent: it runs here. After: nobody knows, and
// it is not run twice (§9).
func TestPlaceCuts(t *testing.T) {
	w := newNodeWorld(t, "[limits]\ncommand_slots = 1\ncommand_wait = \"20s\"\n")
	w.write("f", "f\n")
	t.Setenv("HOME", filepath.Join(w.dir, "here"))
	w.host("[run]\nplace = \"node\"\n[nodes.box]\nssh = \"me@box\"\n")
	for _, c := range []struct {
		cut  string
		code int
		home string
		said string
	}{
		{"3 before", 3, "here", "not run there, so here: box: "}, // the pack
		// The slot it had seen free, taken meanwhile: no wait there.
		{"4 fill", 3, "here", "not run there, so here: box: 1 going"},
		// The run: whether it arrived, nobody here can know.
		{"4 before", 75, ".", "the link to box was lost: result unknown"},
		{"4 after", 75, ".", "the link to box was lost: result unknown"},
	} {
		putFile(t, w.home+"/ssh-cut", c.cut)
		start := time.Now()
		code, home, errs := placed(t)
		if d := time.Since(start); code != c.code || home != c.home || !strings.Contains(errs, c.said) || d > 10*time.Second {
			t.Errorf("%s: code %d in %q after %s\n%s", c.cut, code, home, d, errs)
		}
	}
	_ = os.Remove(w.home + "/ssh-cut")
	if code, home, errs := placed(t); code != 3 || home != "box" {
		t.Errorf("no cut: code %d in %q\n%s", code, home, errs)
	}
}

// A node of another protocol, of R1's (which says no slots) or of another
// system is not chosen; a program it lacks is not a failure.
func TestPlaceOtherNodes(t *testing.T) {
	w := newNodeWorld(t, "")
	w.write("f", "f\n")
	t.Setenv("HOME", filepath.Join(w.dir, "here"))
	w.host("[run]\nplace = \"node\"\n[nodes.box]\nssh = \"me@box\"\n")
	answer := func(hello string) {
		var b bytes.Buffer
		_ = frames.Write(&b, 1, []byte(hello))
		putFile(t, w.home+"/ssh-answer", b.String())
	}
	for _, hello := range []string{
		`{"proto":9,"build":"z","most":4,"free":4}`,
		`{"proto":1,"build":"r1","os":"` + runtime.GOOS + `","arch":"` + runtime.GOARCH + `"}`,
		`{"proto":1,"build":"z","os":"plan9","arch":"mips","most":4,"free":4}`,
	} {
		answer(hello)
		if code, home, errs := placed(t); code != 3 || home != "here" || strings.Contains(errs, "left out") {
			t.Errorf("%s: code %d in %q\n%s", hello, code, home, errs)
		}
	}
	answer(`{"proto":9,"build":"z"}`)
	if code, _, errs := w.run("true"); code != 75 || !strings.Contains(errs, "agentbus node check box --update") {
		t.Errorf("another protocol: code %d\n%s", code, errs)
	}
	_ = os.Remove(w.home + "/ssh-answer")
	tool := filepath.Join(w.dir, "bin/only-here")
	putFile(t, tool, "#!/bin/sh\necho here\n")
	_ = os.Chmod(tool, 0o755)
	var o, e bytes.Buffer
	if code := runCap([]string{"--", "only-here"}, os.Getenv, nil, &o, &e); code != 0 || o.String() != "here\n" || !strings.Contains(e.String(), "only-here is not on its PATH") {
		t.Errorf("a program the node lacks: code %d %q\n%s", code, &o, &e)
	}
	// run.env names what else goes.
	t.Setenv("MINE", "yes")
	if _, out, _ := w.run("echo $MINE"); out != "\n" {
		t.Errorf("a variable nobody named went: %q", out)
	}
	w.host("[run]\nenv = [\"MINE\"]\n[nodes.box]\nssh = \"me@box\"\n")
	if _, out, _ := w.run("echo $MINE"); out != "yes\n" {
		t.Errorf("run.env: %q", out)
	}
}

// node runs agentbus node as the person.
func (w *nodeWorld) cmd(in string, args ...string) (code int, out string) {
	w.t.Helper()
	var b bytes.Buffer
	code = runNode(args, nodeCmdDeps{Getenv: os.Getenv, Ancestor: func(context.Context) (string, error) { return "", nil }, In: strings.NewReader(in), Out: &b, Err: &b})
	return code, b.String()
}

// From no agentbus there to none of ours left (§4.4).
func TestNodeCommands(t *testing.T) {
	w := newNodeWorld(t, "")
	w.write("f", "f\n")
	kept := "# mine\n[run]\nplace = \"local\"\n"
	w.host(kept)
	bin := w.home + "/.local/bin/agentbus"
	_ = os.Remove(bin)
	expect := func(wantCode int, want []string, in string, args ...string) {
		t.Helper()
		code, out := w.cmd(in, args...)
		for _, s := range want {
			if !strings.Contains(out, s) {
				t.Errorf("%q does not say %q", args, s)
				code = -1
			}
		}
		if code != wantCode {
			t.Errorf("%q: code %d\n%s", args, code, out)
		}
	}
	config := filepath.Join(w.dir, "cfg/agentbus/config.toml")
	has := func(want string) {
		t.Helper()
		if b, _ := os.ReadFile(config); string(b) != want {
			t.Errorf("config.toml:\n%s\nwant:\n%s", b, want)
		}
	}
	expect(0, []string{"no node: agentbus node add"}, "", "list")
	expect(1, []string{"is not a node's name"}, "", "add", "local", "me@box")
	expect(1, []string{"is not what ssh takes"}, "", "add", "box", "-oProxyCommand=x")
	expect(1, []string{"--slots 0"}, "", "add", "box", "me@box", "--slots", "0")
	expect(1, []string{"--dir \"x\""}, "", "add", "box", "me@box", "--dir", "x")
	expect(2, []string{"usage"}, "", "add", "box")
	putFile(t, w.home+"/ssh-down", "me@box: Permission denied (publickey).")
	expect(1, []string{"Permission denied"}, "", "add", "box", "me@box")
	_ = os.Remove(w.home + "/ssh-down")

	// Another system: how to build it, and nothing copied.
	path := os.Getenv("FAKE_NODE_PATH")
	putFile(t, w.dir+"/mac/uname", "#!/bin/sh\n[ \"$1\" = -s ] && echo Darwin || echo arm64\n")
	_ = os.Chmod(w.dir+"/mac/uname", 0o755)
	t.Setenv("FAKE_NODE_PATH", w.dir+"/mac:"+path)
	expect(1, []string{"GOOS=darwin GOARCH=arm64 go build", "--binary /tmp/agentbus-box"}, "", "add", "box", "me@box")
	t.Setenv("FAKE_NODE_PATH", path)
	has(kept)
	if _, err := os.Stat(bin); err == nil {
		t.Error("a binary was copied")
	}

	// An older one that ~/.local/bin does not hide.
	putFile(t, w.dir+"/old/agentbus", "#!/bin/sh\ncat "+w.dir+"/old/hello\n")
	_ = os.Chmod(w.dir+"/old/agentbus", 0o755)
	t.Setenv("FAKE_NODE_PATH", w.dir+"/old:"+path)
	for _, hello := range []string{`{"proto":9,"build":"z"}`, `{"proto":1,"build":"r1"}`} {
		var b bytes.Buffer
		_ = frames.Write(&b, 1, []byte(hello))
		putFile(t, w.dir+"/old/hello", b.String())
		expect(1, []string{"copying ", "finds an older agentbus before"}, "", "add", "box", "me@box")
	}
	_ = os.Remove(bin)
	t.Setenv("FAKE_NODE_PATH", path)
	has(kept)

	dir := filepath.Join(w.home, "ab")
	expect(0, []string{"copying ", "box (me@box): answers in ", "runs       2 at once, 2 free now", "git        /", `restrict,command="` + bin + ` node serve"`},
		"", "add", "box", "me@box", "--slots", "2", "--dir", dir)
	has(kept + "\n[nodes.box]\nssh = \"me@box\"\ndir = \"" + dir + "\"\nslots = 2\n")
	expect(1, []string{"already a node"}, "", "add", "box", "me@box")
	if code, _, errs := w.run("exit 4"); code != 4 {
		t.Fatalf("a run on it: code %d\n%s", code, errs)
	}
	expect(0, []string{"box   me@box  2", "run.place = \"local\""}, "", "list")
	expect(0, []string{"folder     " + dir}, "", "check", "box")
	before, _ := os.Stat(bin)
	expect(0, []string{"copying "}, "", "check", "box", "--update")
	if after, err := os.Stat(bin); err != nil || os.SameFile(before, after) {
		t.Error("check --update copied nothing")
	}
	expect(1, []string{`no node "other" (known: box)`}, "", "check", "other")
	putFile(t, w.home+"/ssh-down", "me@box: No route to host")
	expect(1, []string{"not usable", "No route to host"}, "", "check", "box")
	_ = os.Remove(w.home + "/ssh-down")

	// Another host's copies there are not this one's.
	other := filepath.Join(dir, noderun.Key("other"))
	putFile(t, other+"/host", noderun.Key("another host")+"\n")
	expect(0, []string{"1 repositories of this machine", "nothing was removed"}, "no\n", "remove", "box")
	expect(0, []string{"box is removed"}, "yes\n", "remove", "box")
	has(kept + "\n") // the blank line that add put before the table
	if left, _ := filepath.Glob(dir + "/*/git"); len(left) != 0 {
		t.Errorf("copies left: %q", left)
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("another host's copy was removed")
	}
	// One that no longer answers: only the table goes, and it is said.
	w.host(kept + "[nodes.box]\nssh = \"me@box\"\n")
	putFile(t, w.home+"/ssh-down", "me@box: No route to host")
	expect(0, []string{"No route to host", "there stays", "box is removed"}, "yes\n", "remove", "box")
}

// An agent reads the nodes; it does not change them.
func TestNodeCommandsAreThePersons(t *testing.T) {
	w := newNodeWorld(t, "")
	changes := [][]string{{"add", "b2", "me@box"}, {"remove", "box"}, {"check", "box", "--update"}}
	for _, args := range changes {
		for name, d := range map[string]nodeCmdDeps{
			"its variable": {Getenv: func(k string) string {
				if k == "AGENT_BUS_AGENT" {
					return "coder"
				}
				return os.Getenv(k)
			}},
			"its process":   {Getenv: os.Getenv, Ancestor: func(context.Context) (string, error) { return "coder", nil }},
			"not known":     {Getenv: os.Getenv, Ancestor: func(context.Context) (string, error) { return "", errors.New("no broker") }},
			"in a terminal": {Getenv: os.Getenv, Above: func(string) string { return "under the holder" }},
		} {
			var b bytes.Buffer
			d.In, d.Out, d.Err = strings.NewReader("yes\n"), &b, &b
			if code := runNode(args, d); code != 1 || strings.Count(b.String(), "\n") != 1 {
				t.Errorf("%q with %s: code %d\n%s", args, name, code, &b)
			}
		}
	}
	t.Setenv("AGENT_BUS_AGENT", "coder")
	if code, out := w.cmd("", "check", "box"); code != 0 {
		t.Errorf("check: code %d\n%s", code, out)
	}
	if code, out := w.cmd("", "list"); code != 0 {
		t.Errorf("list: code %d\n%s", code, out)
	}
}
