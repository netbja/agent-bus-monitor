package holder

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/term"

	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/service"
)

// The test binary doubles as the programs a terminal runs (never a real
// agent, spec 8): HOLDER_TEST_MODE picks one, before the tests run.
func TestMain(m *testing.M) {
	switch os.Getenv("HOLDER_TEST_MODE") {
	case "client": // a process inside a terminal driving its own holder (security S2b)
		insideClient()
		return
	case "dsr": // asks the terminal where its cursor is, as a client's startup does
		askCursor()
		return
	case "fake": // a client's input box, as agy draws it (its signature judges it)
		fakeClient()
		return
	}
	os.Exit(m.Run())
}

func insideClient() {
	cl, err := Dial(os.Getenv("AGENTBUS_HOST"), "test")
	if err != nil {
		fmt.Printf("RESULT dial=%v\n", err)
		time.Sleep(30 * time.Second)
		return
	}
	self := os.Getenv("AGENTBUS_TERM_ID")
	code := func(req any) string {
		_, err := cl.Call(req)
		var re *RemoteError
		switch {
		case err == nil:
			return "ok"
		case errors.As(err, &re):
			return re.Code
		}
		return "error"
	}
	results := []string{code(Start{Role: "echoer"}), code(Close{Term: self}), code(Submit{Kind: "clear", Term: self}),
		code(Attach{Term: self}), code(ScreenReq{Term: self}), code(List{}), code(Check{Role: "echoer"})}
	observe := "error" // an observer attach makes its connection a stream: its own connection
	if ob, err := Dial(os.Getenv("AGENTBUS_HOST"), "test"); err == nil {
		_, err := ob.Call(Attach{Term: self, Observe: true})
		var re *RemoteError
		switch {
		case err == nil:
			observe = "ok"
		case errors.As(err, &re):
			observe = re.Code
		}
	}
	fmt.Printf("RESULT start=%s check=%s close=%s submit=%s type=%s observe=%s screen=%s list=%s end\n",
		results[0], results[6], results[1], results[2], results[3], observe, results[4], results[5])
	time.Sleep(30 * time.Second)
}

func askCursor() {
	old, err := term.MakeRaw(0)
	if err != nil {
		fmt.Println("no raw:", err)
		return
	}
	os.Stdout.WriteString("\x1b[3;5H\x1b[6n")
	var got []byte
	b := make([]byte, 1)
	for len(got) < 32 {
		if n, err := os.Stdin.Read(b); err != nil || n == 0 {
			break
		}
		got = append(got, b[0])
		if b[0] == 'R' {
			break
		}
	}
	term.Restore(0, old)
	fmt.Printf("\r\ngot:%q\r\n", strings.TrimPrefix(string(got), "\x1b"))
	time.Sleep(30 * time.Second)
}

// testRoles are the scripted programs, by role: each a command the test
// launch returns (the production launch is TemplateLaunch).
func testRoles(t *testing.T) func(Start) (Command, error) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sh := func(script string) Command { return Command{Argv: []string{"/bin/sh", "-c", script}} }
	return func(s Start) (Command, error) {
		switch s.Role {
		case "echoer":
			// Mode 2004 before hello: the emulator reads the bytes in order, so
			// a screen showing hello has the mode too. After it, a test that
			// waited for hello could read the screen between the two writes
			// (TestHolderStartScreenClose's "mode 2004 not seen" under load).
			return sh(`printf '\033[?2004hhello %s\n' "$AGENTBUS_TERM_ID"; exec sleep 30`), nil
		case "exiter":
			return sh(`printf 'bye\n'; sleep 0.2; exit 7`), nil
		case "insider":
			return Command{Argv: []string{self, "-test.run=^$"}, Env: []string{"HOLDER_TEST_MODE=client"}}, nil
		case "forker": // its client is a double-forked grandchild, orphaned at once
			return sh(`( HOLDER_TEST_MODE=client "` + self + `" -test.run='^$' & ) ; exec sleep 30`), nil
		case "leaver": // its shell exits, a child that ignores SIGHUP stays in its process group
			return sh(`trap '' HUP; sleep 60 & echo "CHILD $!"; exit 0`), nil
		case "orphaner":
			return sh(`( sleep 1.5 & ) ; exec sleep 30`), nil
		case "tree":
			return sh(`sleep 31 & sleep 32 & wait`), nil
		case "hupper": // ignores SIGHUP: only the grace's SIGKILL ends it
			return sh(`trap '' HUP; printf 'ready\n'; exec sleep 30`), nil
		case "termer": // vt-osc-title: the terminal type the program is told
			return sh(`printf 'term=%s color=%s\n' "$TERM" "$COLORTERM"; exec sleep 30`), nil
		case "termer-own": // a role's own TERM wins
			return Command{Argv: []string{"/bin/sh", "-c", `printf 'term=%s\n' "$TERM"; exec sleep 30`}, Env: []string{"TERM=screen"}}, nil
		case "talker":
			return sh(`printf 'ready\n'; exec cat`), nil
		case "asker": // a DA query the emulator answers (holder-drain-auto 1C: no input from anyone)
			return sh(`printf 'ready\n'; printf '\033[c'; sleep 0.3; printf 'asked\n'; exec sleep 30`), nil
		case "osc":
			return sh(`printf 'ready\n'; read x; printf '\033]52;c;aGk=\007|\033]8;;https://evil.example\033\\link\033]8;;\033\\|\033[21t|\033[6n|end\n'; exec sleep 30`), nil
		case "sizer": // prints its terminal's size at start and at each change, read by polling: no signal to miss
			return sh(`printf 'w\n'; p=; while :; do s=$(stty size); if [ "$s" != "$p" ]; then printf '%s\n' "$s"; p=$s; fi; sleep 0.05; done`), nil
		case "fake", "fake-no2004", "fake-noland", "fake-dialog", "fake-return", "fake-slow", "fake-stale", "fake-dialog-close", "fake-busy":
			return Command{Argv: []string{self, "-test.run=^$"}, Env: []string{"HOLDER_TEST_MODE=fake", "FAKE=" + s.Role}, Client: "agy"}, nil
		case "dsr":
			return Command{Argv: []string{self, "-test.run=^$"}, Env: []string{"HOLDER_TEST_MODE=dsr"}}, nil
		}
		return Command{}, fmt.Errorf("role %s is not in the manifest", s.Role)
	}
}

// newTestHolder serves a holder for project demo in a fresh run directory.
func newTestHolder(t *testing.T) (*Server, string) {
	t.Helper()
	return newTestHolderWith(t, func(*Config) {})
}

func newTestHolderWith(t *testing.T, set func(*Config)) (*Server, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "hx") // short: a socket path holds 103 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	os.Chmod(dir, 0o700)
	sock, err := SocketPath(func(k string) string {
		if k == "XDG_RUNTIME_DIR" {
			return dir
		}
		return ""
	}, "demo", service.BuildKey("test"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Project: "demo", Build: "test", Socket: sock, Launch: testRoles(t), Grace: 2 * time.Second}
	set(&cfg)
	s, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go s.Serve(ctx)
	t.Cleanup(func() { cancel(); s.Shutdown() })
	return s, sock
}

func dial(t *testing.T, sock string) *Client {
	t.Helper()
	cl, err := Dial(sock, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	return cl
}

func startRole(t *testing.T, cl *Client, role string) TermInfo {
	t.Helper()
	r, err := cl.Call(Start{Role: role, Cols: 100, Rows: 30})
	if err != nil || r.Term == nil {
		t.Fatalf("start %s: %+v %v", role, r, err)
	}
	return *r.Term
}

// waitScreen polls the screen until it holds want.
func waitScreen(t *testing.T, cl *Client, id, want string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var text string
	for time.Now().Before(deadline) {
		r, err := cl.Call(ScreenReq{Term: id})
		if err == nil && r.Screen != nil {
			text = strings.Join(r.Screen.Lines, "\n")
			if strings.Contains(text, want) {
				return text
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("screen of %s never showed %q:\n%s", id, want, text)
	return ""
}

func termOf(t *testing.T, cl *Client, id string) TermInfo {
	t.Helper()
	r, err := cl.Call(List{})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range r.Terms {
		if x.ID == id {
			return x
		}
	}
	t.Fatalf("no %s in %+v", id, r.Terms)
	return TermInfo{}
}

// Start, Screen, Activity, List and Close on a real PTY (spec 4.2, 4.4):
// the program is the holder's child, sees AGENTBUS_TERM_ID and
// AGENTBUS_HOST, its output reaches the emulator with no viewer, its pid
// and start time are reported, and Close ends it.
func TestHolderStartScreenClose(t *testing.T) {
	s, sock := newTestHolder(t)
	if st, err := os.Lstat(sock); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v %v", st.Mode(), err)
	}
	cl := dial(t, sock)
	if cl.Welcome.Proto != Proto || cl.Welcome.Build != "test" {
		t.Fatalf("welcome %+v", cl.Welcome)
	}
	a := startRole(t, cl, "echoer")
	if a.ID != "t1" || a.Role != "echoer" || !a.Alive || a.PID <= 0 || a.Build != "test" {
		t.Fatalf("started %+v", a)
	}
	if st, err := dispatch.ProcStart(a.PID); err != nil || st != a.PIDStart {
		t.Fatalf("pid start %d, proc says %d %v", a.PIDStart, st, err)
	}
	if ppid := parentOf(a.PID); ppid != os.Getpid() {
		t.Fatalf("the program's parent is %d, not the holder %d", ppid, os.Getpid())
	}
	waitScreen(t, cl, a.ID, "hello t1")
	r, _ := cl.Call(ScreenReq{Term: a.ID})
	if !r.Screen.BracketedPaste {
		t.Fatalf("mode 2004 not seen: %+v", r.Screen)
	}
	if r.Screen.Cols != 100 || r.Screen.Rows != 30 { // its size as started, for busmon's preview (agent-detail-frames)
		t.Fatalf("size %dx%d, want 100x30", r.Screen.Cols, r.Screen.Rows)
	}
	if r, err := cl.Call(ActivityReq{Term: a.ID}); err != nil || r.Activity.OutputAt <= 0 {
		t.Fatalf("activity %+v %v", r.Activity, err)
	}
	if r, err := cl.Call(Describe{}); err != nil || r.Info.Project != "demo" || r.Info.Terms != 1 || r.Info.Socket != sock {
		t.Fatalf("describe %+v %v", r.Info, err)
	}
	// Its own process, for the live check's crash (holder hardening §5).
	if r, _ := cl.Call(Describe{}); r.Info.PID != os.Getpid() || r.Info.Start == 0 {
		t.Fatalf("describe names process %d (start %d), not %d", r.Info.PID, r.Info.Start, os.Getpid())
	} else if st, err := dispatch.ProcStart(os.Getpid()); err != nil || st != r.Info.Start {
		t.Fatalf("start %d, proc says %d %v", r.Info.Start, st, err)
	}
	run := filepath.Dir(filepath.Dir(filepath.Dir(sock))) // <run>/agentbus/demo/<socket>
	h, _ := NewHost("demo", "test", func(k string) string {
		if k == "XDG_RUNTIME_DIR" {
			return run
		}
		return ""
	})
	if p, err := h.Process(context.Background()); err != nil || p.PID != os.Getpid() || p.Start == 0 {
		t.Fatalf("Process %+v %v", p, err)
	}
	// Each holder with its own list (holder-behind): this one, listed, with
	// its one live terminal.
	if hs, err := h.Holders(context.Background()); err != nil || len(hs) != 1 || hs[0].Build != "test" || !hs[0].Listed || hs[0].Live != 1 || hs[0].Socket != sock || hs[0].PID != os.Getpid() {
		t.Fatalf("Holders %+v %v", hs, err)
	}
	if _, err := cl.Call(Ping{}); err != nil {
		t.Fatal(err)
	}
	b := startRole(t, cl, "echoer") // never reuses a terminal
	if b.ID == a.ID || b.PID == a.PID {
		t.Fatalf("a second start reused %+v", b)
	}
	r, err := cl.Call(Close{Term: a.ID})
	if err != nil || r.Term.Alive || r.Term.Exit == nil {
		t.Fatalf("close %+v %v", r.Term, err)
	}
	if x := termOf(t, cl, a.ID); x.Alive {
		t.Fatalf("listed alive after close: %+v", x)
	}
	if !termOf(t, cl, b.ID).Alive {
		t.Fatal("closing one closed the other")
	}
	var re *RemoteError
	if _, err := cl.Call(Close{Term: "t99"}); !errors.As(err, &re) || re.Code != CodeUnknown {
		t.Fatalf("an unknown term: %v", err)
	}
	if _, err := cl.Call(Start{Role: "nobody"}); !errors.As(err, &re) || re.Code != CodeRefused {
		t.Fatalf("a role the launch refuses: %v", err)
	}
	_ = s
}

func parentOf(pid int) int {
	st, ok := readProcStat(pid)
	if !ok {
		return 0
	}
	return st.ppid
}

// The program's own exit status is observed by its Wait, the subreaper
// beside it notwithstanding (spec 8, subreaper).
func TestHolderObservesTheExitStatus(t *testing.T) {
	_, sock := newTestHolder(t)
	cl := dial(t, sock)
	o := startRole(t, cl, "orphaner") // the reaper busy beside it
	e := startRole(t, cl, "exiter")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if x := termOf(t, cl, e.ID); !x.Alive {
			if x.Exit == nil || *x.Exit != 7 {
				t.Fatalf("exit %+v", x.Exit)
			}
			if !termOf(t, cl, o.ID).Alive {
				t.Fatal("the orphaner's own program ended")
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the exit was never observed")
}

// A double-forked orphan inside a terminal stays the holder's (subreaper)
// and is reaped when it exits: no zombie is left. The orphan lives 1.5 s:
// long enough to be seen adopted, however slow the first read.
func TestHolderReapsOrphans(t *testing.T) {
	_, sock := newTestHolder(t)
	cl := dial(t, sock)
	o := startRole(t, cl, "orphaner")
	orphan := 0
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && orphan == 0 {
		for _, pid := range childrenOf(os.Getpid()) {
			if st, ok := readProcStat(pid); ok && pid != o.PID && st.comm == "sleep" {
				orphan = pid
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if orphan == 0 {
		t.Fatalf("the orphan was never adopted: children %v", childrenOf(os.Getpid()))
	}
	for time.Now().Before(deadline) {
		if _, ok := readProcStat(orphan); !ok { // reaped: gone from /proc, not a zombie
			if !termOf(t, cl, o.ID).Alive {
				t.Fatal("the terminal's own program ended")
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	st, _ := readProcStat(orphan)
	t.Fatalf("orphan %d not reaped (state %c)", orphan, st.state)
}

// Security S2b: a process inside a terminal (and its double-forked
// grandchild) may read but is refused Start, Close, Submit and an attach
// that types; an observer attach is not refused for being in-tree. From
// outside, the same calls are not refused as in-tree.
func TestHolderRefusesInTree(t *testing.T) {
	_, sock := newTestHolder(t)
	cl := dial(t, sock)
	for _, role := range []string{"insider", "forker"} {
		x := startRole(t, cl, role)
		text := waitScreen(t, cl, x.ID, " end")
		want := "RESULT start=in_tree check=in_tree close=in_tree submit=in_tree type=in_tree observe=ok screen=ok list=ok end"
		if !strings.Contains(strings.ReplaceAll(text, "\n", ""), want) {
			t.Fatalf("%s:\n%s\nwant %q", role, text, want)
		}
	}
	e := startRole(t, cl, "echoer")
	var re *RemoteError
	if _, err := cl.Call(Submit{Kind: "clear", Term: e.ID}); !errors.As(err, &re) || re.Code != CodeNotReady {
		t.Fatalf("submit from outside, to a program of no client: %v", err) // served, not in-tree
	}
	if _, err := dial(t, sock).Call(Attach{Term: e.ID}); err != nil {
		t.Fatalf("an attach that types, from outside: %v", err)
	}
	if terms := termOf(t, cl, e.ID); !terms.Alive {
		t.Fatal("the in-tree close ended a terminal")
	}
}

// The terminal's process tree (spec 4.3b): its program and descendants.
func TestHolderProcesses(t *testing.T) {
	_, sock := newTestHolder(t)
	cl := dial(t, sock)
	x := startRole(t, cl, "tree")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r, err := cl.Call(Processes{Term: x.ID})
		if err != nil {
			t.Fatal(err)
		}
		sleeps := 0
		for _, p := range r.Procs {
			if p.Command == "sleep" && p.PPID == x.PID && p.Start > 0 {
				sleeps++
			}
		}
		if len(r.Procs) >= 3 && r.Procs[0].PID == x.PID && sleeps == 2 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the tree was never read")
}

// The holder answers the program's queries itself, no viewer attached
// (spec 4.6, S3): a cursor position request gets its report.
func TestHolderAnswersQueries(t *testing.T) {
	_, sock := newTestHolder(t)
	cl := dial(t, sock)
	x := startRole(t, cl, "dsr")
	waitScreen(t, cl, x.ID, `got:"[3;5R"`)
}

// The handshake: hello first, in the holder's protocol; any other first
// frame or protocol is refused and the connection closed. A client with no
// hello gets nothing done.
func TestHolderHandshake(t *testing.T) {
	_, sock := newTestHolder(t)
	raw := func(t *testing.T, first any) string {
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		b, _ := EncodeControl(first)
		WriteFrame(c, FrameControl, b)
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, body, err := ReadFrame(c)
		if err != nil {
			return "closed"
		}
		if _, _, err := ReadFrame(c); err == nil {
			t.Fatal("the connection stayed open after a refused hello")
		}
		return string(body)
	}
	if got := raw(t, Hello{Proto: Proto + 1, Build: "x"}); !strings.Contains(got, "protocol 2 is not served") {
		t.Fatalf("another protocol: %s", got)
	}
	if got := raw(t, Start{Role: "echoer"}); !strings.Contains(got, "the first frame is hello") {
		t.Fatalf("no hello: %s", got)
	}
	// After the welcome: a frame outside the closed set is refused, the
	// connection kept.
	cl := dial(t, sock)
	if err := WriteFrame(cl.c, FrameControl, []byte(`{"op":"start","role":"echoer","argv":["sh"]}`)); err != nil {
		t.Fatal(err)
	}
	_, body, err := ReadFrame(cl.c)
	if err != nil || !strings.Contains(string(body), CodeBadFrame) || !strings.Contains(string(body), `takes no field \"argv\"`) {
		t.Fatalf("an argv field: %s %v", body, err)
	}
	if r, err := cl.Call(List{}); err != nil || len(r.Terms) != 0 {
		t.Fatalf("the refused start started something: %+v %v", r, err)
	}
	if err := WriteFrame(cl.c, FrameData, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, body, _ := ReadFrame(cl.c); !strings.Contains(string(body), "a data frame outside an attach") {
		t.Fatalf("a data frame: %s", body)
	}
}

// Another uid is refused before any frame is read (security S6): the
// connection closes with no welcome.
func TestHolderRefusesAnotherUser(t *testing.T) {
	_, sock := newTestHolderWith(t, func(c *Config) {
		c.peerOf = func(c *net.UnixConn) (Peer, error) {
			p, err := PeerOf(c)
			p.UID++
			return p, err
		}
	})
	if _, err := Dial(sock, "test"); err == nil {
		t.Fatal("a peer of another uid was welcomed")
	}
}

// Close sends SIGHUP first: a program that ends on it ends at once, well
// before the grace's SIGKILL.
func TestHolderCloseHangsUpFirst(t *testing.T) {
	_, sock := newTestHolder(t) // grace 2 s
	cl := dial(t, sock)
	x := startRole(t, cl, "echoer")
	waitScreen(t, cl, x.ID, "hello")
	began := time.Now()
	if _, err := cl.Call(Close{Term: x.ID}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(began); d > time.Second {
		t.Fatalf("close took %v: no SIGHUP before the grace's SIGKILL", d)
	}
}

// A terminal ends with its whole process group (reviewer-codex on 5b): its
// leader's exit ends what is left of the group (a child that ignores SIGHUP
// gets SIGKILL after the grace), while the leader is unreaped and the
// group's number still its own.
func TestHolderEndsAnExitedLeadersGroup(t *testing.T) {
	_, sock := newTestHolder(t) // grace 2 s
	cl := dial(t, sock)
	x := startRole(t, cl, "leaver")
	text := waitScreen(t, cl, x.ID, "CHILD ")
	var child int
	for _, l := range strings.Split(text, "\n") {
		if n, ok := strings.CutPrefix(strings.TrimSpace(l), "CHILD "); ok {
			child, _ = strconv.Atoi(n)
		}
	}
	if child <= 0 {
		t.Fatalf("no child pid in %q", text)
	}
	gone := func() bool {
		st, ok := readProcStat(child)
		return !ok || st.state == 'Z'
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline) && !gone(); time.Sleep(50 * time.Millisecond) {
	}
	if !gone() {
		t.Fatal("the HUP-ignoring child outlived its terminal")
	}
	if x := termOf(t, cl, x.ID); x.Alive || x.Exit == nil || *x.Exit != 0 {
		t.Fatalf("the leader's exit %+v", x)
	}
}

// Close signals a group only while its leader is unreaped (reviewer-codex,
// 5b round 2): a terminal that ended is never signalled again, by one Close
// or many, since its group's number may belong to another terminal now.
func TestHolderCloseNeverSignalsAnEndedTerminal(t *testing.T) {
	type sent struct {
		pid int
		sig syscall.Signal
	}
	var mu sync.Mutex
	var got []sent
	record := func(pid int, sig syscall.Signal) error {
		mu.Lock()
		got = append(got, sent{pid, sig})
		mu.Unlock()
		return syscall.Kill(pid, sig)
	}
	_, sock := newTestHolderWith(t, func(c *Config) { c.kill = record })
	cl := dial(t, sock)
	e := startRole(t, cl, "exiter")
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline) && termOf(t, cl, e.ID).Alive; time.Sleep(50 * time.Millisecond) {
	}
	mu.Lock()
	got = nil // whatever its exit sent to its own group
	mu.Unlock()
	for i := 0; i < 2; i++ {
		if _, err := cl.Call(Close{Term: e.ID}); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	if len(got) != 0 {
		t.Fatalf("an ended terminal signalled: %+v", got)
	}
	mu.Unlock()
	a := startRole(t, cl, "echoer")
	waitScreen(t, cl, a.ID, "hello")
	if _, err := cl.Call(Close{Term: a.ID}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 || got[0] != (sent{-a.PID, syscall.SIGHUP}) {
		t.Fatalf("a live terminal's close sent %+v", got)
	}
}

// Listen: a socket that answers is another holder (refused); a stale one is
// replaced.
func TestHolderListen(t *testing.T) {
	s, sock := newTestHolder(t)
	other, err := NewServer(Config{Project: "demo", Build: "test", Socket: sock, Launch: testRoles(t)})
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Listen(); err == nil || !strings.Contains(err.Error(), "already answers") {
		t.Fatalf("a live socket: %v", err)
	}
	s.Shutdown()
	stale := filepath.Join(filepath.Dir(sock), "holder-stale.0123456789.sock")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: stale, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	l.Close()
	third, _ := NewServer(Config{Project: "demo", Build: "test", Socket: stale, Launch: testRoles(t)})
	if err := third.Listen(); err != nil {
		t.Fatalf("a stale socket: %v", err)
	}
	third.Shutdown()
	if _, err := NewServer(Config{Project: "Bad", Build: "test", Socket: stale, Launch: testRoles(t)}); err == nil {
		t.Fatal("an invalid project")
	}
}

// reviewer-codex on 5b round 3: one /proc scan can miss a process forked
// while it reads (the parent read only once it exited, the child after the
// directory listing). The scan never decides whether the group is ended:
// the group gets its SIGKILL at the leader's exit whatever the scan says, so
// a member it missed (here: a scan that always reports none) still ends.
func TestHolderEndsTheGroupWhatTheScanMissed(t *testing.T) {
	_, sock := newTestHolderWith(t, func(c *Config) { c.others = func(int) bool { return false } })
	cl := dial(t, sock)
	x := startRole(t, cl, "leaver")
	text := waitScreen(t, cl, x.ID, "CHILD ")
	var child int
	for _, l := range strings.Split(text, "\n") {
		if n, ok := strings.CutPrefix(strings.TrimSpace(l), "CHILD "); ok {
			child, _ = strconv.Atoi(n)
		}
	}
	if child <= 0 {
		t.Fatalf("no child pid in %q", text)
	}
	gone := func() bool {
		st, ok := readProcStat(child)
		return !ok || st.state == 'Z'
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline) && !gone(); time.Sleep(50 * time.Millisecond) {
	}
	if !gone() {
		_ = syscall.Kill(child, syscall.SIGKILL)
		t.Fatal("a group member the scan missed outlived its terminal")
	}
}

// vt-osc-title (2026-11-16): the holder's terminals are x/vt, an xterm with
// 256 colours and truecolor. The services run with TERM=dumb (systemd), and
// Claude Code under it drew its dim placeholder and prompt suggestions
// unstyled: its ready signature read them as typed text. Every terminal is
// told what it is, whatever the holder inherited; a role's own TERM wins.
func TestHolderTerminalIsAnXterm(t *testing.T) {
	t.Setenv("TERM", "dumb")
	t.Setenv("COLORTERM", "")
	_, sock := newTestHolder(t)
	cl := dial(t, sock)
	a := startRole(t, cl, "termer")
	waitScreen(t, cl, a.ID, "term=xterm-256color color=truecolor")
	b := startRole(t, cl, "termer-own")
	waitScreen(t, cl, b.ID, "term=screen")
}
