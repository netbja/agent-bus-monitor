package noderun

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/frames"
)

// repository is a git repository with files, and its snapshot.
func repository(t *testing.T, files map[string]string) (string, Snapshot) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Take(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, s
}

// git runs git with stdin in dir.
func git(t *testing.T, dir, stdin string, args ...string) string {
	t.Helper()
	out, err := gitAt{dir, repoEnv(snapshotWho...)}.out(context.Background(), strings.NewReader(stdin), args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func packOf(t *testing.T, dir, commit string) []byte {
	return []byte(git2(t, dir, commit+"\n", "pack-objects", "--revs", "--stdout", "-q"))
}

// git2 is git, its output whole.
func git2(t *testing.T, dir, stdin string, args ...string) string {
	t.Helper()
	out, err := gitAt{dir, repoEnv()}.out(context.Background(), strings.NewReader(stdin), args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// served gives a node in home the frames that write puts on the link, and
// returns what it answered last and whether the command ran.
func served(t *testing.T, home string, write func(s *sender)) (last exit, ran bool) {
	t.Helper()
	t.Chdir(t.TempDir()) // serve moves to the tree
	t.Setenv("PWD", "")
	var in, out bytes.Buffer
	write(&sender{w: &in})
	open, end := io.Pipe() // the link stays open: its end would be a cut
	defer end.Close()
	Serve(ServeDeps{Build: "b", Cores: "4", Home: home, Data: filepath.Join(home, "data"), In: io.MultiReader(&in, open), Out: &out, Now: time.Now, Timeout: time.Minute,
		Run: func(context.Context, Ask, RunIO) Done { ran = true; return Done{} }})
	for {
		typ, b, err := frames.Read(&out)
		if err == io.EOF {
			return last, ran
		}
		if err != nil {
			t.Fatal(err)
		}
		if typ == frameExit {
			if err := json.Unmarshal(b, &last); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func goodHello() hello {
	return hello{Proto: Proto, Build: "b", Format: "sha1", Node: "box", Repo: Key("r"), Tree: Key("t")}
}

// ask sends a whole run.
func ask(h hello, pack []byte, a Ask) func(*sender) {
	return func(s *sender) {
		_ = s.json(frameHello, h)
		for len(pack) > 0 {
			n := min(len(pack), 1000)
			_ = s.raw(framePack, pack[:n])
			pack = pack[n:]
		}
		_ = s.raw(framePack, nil)
		_ = s.json(frameRun, a)
	}
}

// A node takes nothing that is not whole, and writes nothing outside its
// folder (remote-nodes §4.4, §9).
func TestServeRefuses(t *testing.T) {
	dir, snap := repository(t, map[string]string{"f": strings.Repeat("text\n", 2000)})
	pack := packOf(t, dir, snap.Commit)
	blob := git(t, dir, "../../etc/passwd", "hash-object", "-w", "--stdin")
	commit := func(line string) string { // a tree that git add would not make
		b, err := gitAt{dir, repoEnv(snapshotWho...)}.out(context.Background(), strings.NewReader(line), "hash-object", "-t", "tree", "-w", "--stdin", "--literally")
		if err != nil {
			t.Fatal(err)
		}
		return git(t, dir, "", "commit-tree", "-m", "x", strings.TrimSpace(b))
	}
	raw := func(oid string) string {
		var b []byte
		for i := 0; i < len(oid); i += 2 {
			hi, lo := strings.IndexByte("0123456789abcdef", oid[i]), strings.IndexByte("0123456789abcdef", oid[i+1])
			b = append(b, byte(hi<<4|lo))
		}
		return string(b)
	}
	sub := git(t, dir, "100644 blob "+blob+"\tpwned\n", "mktree")
	up := commit("40000 ..\x00" + raw(sub))
	dotgit := commit("40000 .git\x00" + raw(sub))
	link := commit("120000 out\x00" + raw(blob))
	absolute := commit("120000 out\x00" + raw(git(t, dir, "/etc/passwd", "hash-object", "-w", "--stdin")))
	broken := append(bytes.Clone(pack[:len(pack)-30]), bytes.Repeat([]byte("x"), 30)...)
	with := func(f func(*hello)) hello { h := goodHello(); f(&h); return h }

	run := Ask{Snapshot: snap.Commit, Argv: []string{"true"}}
	for name, c := range map[string]struct {
		write func(*sender)
		want  string
	}{
		"another protocol":     {ask(with(func(h *hello) { h.Proto = 9 }), pack, run), "speaks protocol 1"},
		"a key that is a path": {ask(with(func(h *hello) { h.Repo = "../../../../x" }), pack, run), "key"},
		"a relative folder":    {ask(with(func(h *hello) { h.Dir = "here" }), pack, run), "absolute"},
		"a broken pack":        {ask(goodHello(), broken, run), "index-pack"},
		"no pack at all":       {ask(goodHello(), []byte("hello"), run), "index-pack"},
		"a cut pack":           {ask(goodHello(), pack[:len(pack)/2], run), "index-pack"},
		"objects not sent":     {ask(goodHello(), nil, run), "git ls-tree"},
		"a path up":            {ask(goodHello(), packOf(t, dir, up), Ask{Snapshot: up, Argv: run.Argv}), "index-pack"},
		"a path in .git":       {ask(goodHello(), packOf(t, dir, dotgit), Ask{Snapshot: dotgit, Argv: run.Argv}), "index-pack"},
		"a link out":           {ask(goodHello(), packOf(t, dir, link), Ask{Snapshot: link, Argv: run.Argv}), "out is a link out of the tree"},
		"an absolute link":     {ask(goodHello(), packOf(t, dir, absolute), Ask{Snapshot: absolute, Argv: run.Argv}), "out is a link out of the tree"},
		"a snapshot's name":    {ask(goodHello(), pack, Ask{Snapshot: "--help", Argv: run.Argv}), "not a snapshot"},
		"a folder up":          {ask(goodHello(), pack, Ask{Snapshot: snap.Commit, Prefix: "../x", Argv: run.Argv}), "out of the tree"},
		"a bus variable":       {ask(goodHello(), pack, Ask{Snapshot: snap.Commit, Argv: run.Argv, Env: map[string]string{"AGENT_BUS_AGENT": "x"}}), "not taken"},
		"no command":           {ask(goodHello(), pack, Ask{Snapshot: snap.Commit}), "no command"},
		"a person's words":     {func(s *sender) { _, _ = io.WriteString(s.w, "hello there, node\n") }, "is for agentbus"},
	} {
		t.Run(name, func(t *testing.T) {
			above := t.TempDir()
			home := filepath.Join(above, "a", "home")
			e, ran := served(t, home, c.write)
			if ran || e.Code != NotRun || !strings.Contains(e.Refused, c.want) {
				t.Errorf("ran %v, %+v, want %q", ran, e, c.want)
			}
			_ = filepath.WalkDir(above, func(p string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() && !strings.HasPrefix(p, filepath.Join(home, "data", "agentbus", "node")+"/") {
					t.Errorf("written outside: %s", p)
				}
				return nil
			})
		})
	}
	if e, ran := served(t, t.TempDir(), ask(goodHello(), pack, run)); !ran || e != (exit{}) {
		t.Errorf("a good run: ran %v, %+v", ran, e)
	}
}

// A link is followed through the tree's other links, as the kernel does.
func TestLinkLeaves(t *testing.T) {
	links := map[string]string{"here": ".", "up": "here/..", "sub/in": "../f", "sub/out": "../../f", "sub/deep": "a/b", "sub/a/b/back": "../../..",
		"via": "sub/deep/../../../f", "via2": "sub/deep/../../../../f", "abs": "/f", "toabs": "abs", "loop": "loop", "dir": "sub", "dir2": "dir/../f"}
	for name, want := range map[string]bool{"here": false, "up": true, "sub/in": false, "sub/out": true, "via": false, "via2": true,
		"abs": true, "toabs": true, "loop": false, "dir2": false, "sub/a/b/back": false} {
		if got := leaves(name, links); got != want {
			t.Errorf("%s: leaves %v, want %v", name, got, want)
		}
	}
}

type writes func([]byte)

func (w writes) Write(p []byte) (int, error) { w(p); return len(p), nil }

// A signal that comes while the run is being sent never goes before it: the
// node would take it for a broken link. The link is dropped instead.
func TestSignalNeverBeforeTheRun(t *testing.T) {
	var p *stops
	var sent []byte
	dropped := 0
	s := &sender{}
	s.w = writes(func(b []byte) {
		if b[4] == frameRun {
			p.on(syscall.SIGINT)
		}
		sent = append(sent, b[4])
	})
	p = &stops{drop: func() { dropped++ }}
	if err := p.start(s, Ask{}); err != nil || dropped != 1 || p.code() != 130 || string(sent) != string([]byte{frameRun}) {
		t.Errorf("err %v, dropped %d, code %d, sent %v", err, dropped, p.code(), sent)
	}

	// One that came before the run: the run is not sent.
	sent, dropped = nil, 0
	p = &stops{drop: func() { dropped++ }}
	p.on(syscall.SIGINT)
	if err := p.start(s, Ask{}); err != errStopped || dropped != 1 || p.code() != 130 || len(sent) != 0 {
		t.Errorf("stopped before: err %v, dropped %d, code %d, sent %v", err, dropped, p.code(), sent)
	}

	// Once it is sent, the first goes to the node and the second drops.
	signals := make(chan byte, 2)
	s = &sender{w: writes(func(b []byte) { signals <- b[4] })}
	dropped = 0
	p = &stops{drop: func() { dropped++ }}
	_ = p.start(s, Ask{})
	<-signals
	p.on(syscall.SIGTERM)
	if typ := <-signals; typ != frameSignal || dropped != 0 {
		t.Errorf("the first signal: frame %d, dropped %d", typ, dropped)
	}
	if p.on(syscall.SIGINT); dropped != 1 || p.code() != 143 {
		t.Errorf("the second: dropped %d, code %d", dropped, p.code())
	}
}

// A stop between the snapshot and ssh's start keeps the interrupt's status: ssh is
// not started, and that is no fault of the link.
func TestSignalBeforeTheDial(t *testing.T) {
	dir, _ := repository(t, map[string]string{"f": "f\n"})
	t.Cleanup(func() { dialNode = dial })
	dialNode = func(ctx context.Context, d Deps) (*link, error) {
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		<-ctx.Done()
		return dial(ctx, d)
	}
	var errs bytes.Buffer
	if c := Run(t.Context(), Deps{Dir: dir, Node: Node{Name: "box", SSH: "box"}, Stdout: &errs, Stderr: &errs}, Ask{Argv: []string{"true"}}); c != 130 || errs.Len() != 0 {
		t.Errorf("code %d, want 130; said %q", c, errs.String())
	}
}

// The close of a pump gives all that was written, whatever the link's pace,
// and waits for no process left behind.
func TestPumpKeepsTheEnd(t *testing.T) {
	slow := make(chan struct{})
	var got bytes.Buffer
	w, closeIt, err := pump(writes(func(b []byte) { <-slow; got.Write(b) }))
	if err != nil {
		t.Fatal(err)
	}
	left, err := syscall.Dup(int(w.Fd())) // a process left behind
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(left)
	_, _ = w.Write([]byte("first "))
	time.Sleep(20 * time.Millisecond) // the pump now waits on the link
	_, _ = w.Write([]byte("last"))
	time.AfterFunc(1200*time.Millisecond, func() { close(slow) })
	closeIt()
	if got.String() != "first last" {
		t.Errorf("got %q", got.String())
	}
}

// A tree that a command broke, or a git killed in it, is made anew.
func TestServeRepairsATree(t *testing.T) {
	dir, snap := repository(t, map[string]string{"f": "f\n"})
	pack := packOf(t, dir, snap.Commit)
	home := t.TempDir()
	run := ask(goodHello(), pack, Ask{Snapshot: snap.Commit, Argv: []string{"true"}})
	node := filepath.Join(home, "data/agentbus/node", Key("r"))
	tree := filepath.Join(node, Key("t")+"-0")
	for name, harm := range map[string]func() error{
		"nothing": func() error { return nil },
		"git's lock left": func() error {
			return os.WriteFile(filepath.Join(node, "git/worktrees", Key("t")+"-0", "index.lock"), nil, 0o600)
		},
		"its .git removed": func() error { return os.Remove(filepath.Join(tree, ".git")) },
		"another repository's": func() error {
			return os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: "+dir+"/.git\n"), 0o600)
		},
		"a folder for the file": func() error {
			_ = os.Remove(filepath.Join(tree, "f"))
			return os.Mkdir(filepath.Join(tree, "f"), 0o700)
		},
	} {
		if e, ran := served(t, home, run); !ran {
			t.Fatalf("%s: before: %+v", name, e)
		}
		if err := harm(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		e, ran := served(t, home, run)
		if b, _ := os.ReadFile(filepath.Join(tree, "f")); !ran || string(b) != "f\n" {
			t.Errorf("%s: %+v, f is %q", name, e, b)
		}
	}
	if out := git(t, dir, "", "status", "--porcelain"); out != "?? f" {
		t.Errorf("the other repository was touched: %q", out)
	}
}

// What no run has used for 14 days goes, and nothing that one uses.
func TestTidy(t *testing.T) {
	dir, snap := repository(t, map[string]string{"f": "f\n"})
	pack := packOf(t, dir, snap.Commit)
	home := t.TempDir()
	node := filepath.Join(home, "data/agentbus/node")
	for _, h := range []struct{ repo, tree string }{{"r", "t"}, {"r", "old"}, {"gone", "t"}, {"busy", "t"}} {
		hi := goodHello()
		hi.Repo, hi.Tree = Key(h.repo), Key(h.tree)
		if e, ran := served(t, home, ask(hi, pack, Ask{Snapshot: snap.Commit, Argv: []string{"true"}})); !ran {
			t.Fatalf("%+v", e)
		}
	}
	old := time.Now().Add(-keepFor - time.Hour)
	for _, l := range []string{Key("r") + "/" + Key("old") + "-0.lock", Key("gone") + ".lock", Key("busy") + ".lock"} {
		if err := os.Chtimes(filepath.Join(node, l), old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(node, "mine.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(node, "mine"), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(filepath.Join(node, "mine.lock"), old, old)
	s, err := openStore("", home, filepath.Join(home, "data"))
	if err != nil {
		t.Fatal(err)
	}
	busy, err := s.lock(Key("busy"), syscall.LOCK_SH, false)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	s.tidy(context.Background(), Key("r"), time.Now())
	for name, want := range map[string]bool{
		Key("r") + "/" + Key("t") + "-0": true, Key("r") + "/" + Key("old") + "-0": false,
		Key("gone"): false, Key("busy"): true, "mine": true,
	} {
		if _, err := os.Stat(filepath.Join(node, name)); (err == nil) != want {
			t.Errorf("%s: there %v, want %v", name, err == nil, want)
		}
	}
	if refs := git(t, filepath.Join(node, Key("r"), "git"), "", "for-each-ref", "--format=%(refname)"); refs != "refs/agentbus/"+Key("t")+"-0" {
		t.Errorf("refs %q", refs)
	}
}

// A terminal gets text and colours from a node, and no other control.
func TestFilter(t *testing.T) {
	for in, want := range map[string]string{
		"plain é\t1\r\n":                        "plain é\t1\r\n",
		"\x1b[1;31mred\x1b[0m":                  "\x1b[1;31mred\x1b[0m",
		"\x1b]0;title\x07":                      "^[]0;title^G",
		"\x1b[2J\x1b[6n":                        "^[[2J^[[6n",
		"\x1b\x1b[1m":                           "^[\x1b[1m",
		"\x1b\xc2\x9b6n":                        "^[M-^[6n",
		"a\x00b\x7f\x18":                        "a^@b^?^X",
		"\u00a0\u00e9\u0085":                    "\u00a0\u00e9M-^E",
		"\x1b[" + strings.Repeat("1", 40) + "m": "^[[" + strings.Repeat("1", 40) + "m",
	} {
		var whole, split strings.Builder
		f := &filter{w: &whole}
		_, _ = f.Write([]byte(in))
		f.flush()
		g := &filter{w: &split}
		for i := range len(in) {
			_, _ = g.Write([]byte{in[i]})
		}
		g.flush()
		if whole.String() != want || split.String() != want {
			t.Errorf("%q: %q, byte by byte %q, want %q", in, whole.String(), split.String(), want)
		}
	}
}

// ssh never asks, and shares a connection only where its socket fits.
func TestSSHArgs(t *testing.T) {
	short, err := os.MkdirTemp("/tmp", "ab")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(short)
	for dir, shared := range map[string]bool{short: true, filepath.Join(short, strings.Repeat("x", 80)): false, "": false, short + "/%h": false} {
		got := strings.Join(sshArgs(Deps{Node: Node{SSH: "me@box"}, Control: dir}), " ")
		if !strings.HasPrefix(got, "-T -o BatchMode=yes ") || !strings.HasSuffix(got, " -- me@box agentbus node serve") || strings.Contains(got, "ControlMaster=auto") != shared {
			t.Errorf("control in %q: %s", dir, got)
		}
	}
}
