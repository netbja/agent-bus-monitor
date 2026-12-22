package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// script is a program that counts its runs in a file and exits with the code
// the runs list gives (the last code repeats).
func script(t *testing.T, codes ...int) (func() *exec.Cmd, func() int) {
	t.Helper()
	dir := t.TempDir()
	count := filepath.Join(dir, "runs")
	var b strings.Builder
	b.WriteString("#!/bin/sh\nn=$(cat \"$1\" 2>/dev/null || echo 0)\nn=$((n+1))\necho $n > \"$1\"\ncase $n in\n")
	for i, c := range codes[:len(codes)-1] {
		b.WriteString(strconv.Itoa(i+1) + ") exit " + strconv.Itoa(c) + ";;\n")
	}
	b.WriteString("esac\nexit " + strconv.Itoa(codes[len(codes)-1]) + "\n")
	prog := filepath.Join(dir, "prog")
	if err := os.WriteFile(prog, []byte(b.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	runs := func() int {
		b, _ := os.ReadFile(count)
		n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		return n
	}
	return func() *exec.Cmd { return exec.Command(prog, count) }, runs
}

// fakeClock: Sleep advances Now by step (or the asked delay when step is 0).
type fakeClock struct {
	now    time.Time
	step   time.Duration
	sleeps []time.Duration
}

func (c *fakeClock) Now() time.Time { return c.now }
func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) bool {
	c.sleeps = append(c.sleeps, d)
	if c.step > 0 {
		c.now = c.now.Add(c.step)
	} else {
		c.now = c.now.Add(d)
	}
	return ctx.Err() == nil
}

// Spec 4.4b: a non-zero exit is restarted after 2 s, at most 5 starts in
// 300 s, then the supervisor gives up.
func TestSupervisorGivesUpAfterTheBurst(t *testing.T) {
	cmd, runs := script(t, 1)
	c := &fakeClock{now: time.Unix(1000, 0)}
	exits := []int{}
	gaveUp := Supervisor{Command: cmd, Now: c.Now, Sleep: c.Sleep, AfterExit: func(code int) { exits = append(exits, code) }}.Run(context.Background())
	if !gaveUp || runs() != 5 {
		t.Fatalf("gave up %v after %d runs", gaveUp, runs())
	}
	if len(c.sleeps) != 5 || c.sleeps[0] != 2*time.Second { // the burst is judged at the next start's real time
		t.Fatalf("sleeps %v", c.sleeps)
	}
	if len(exits) != 5 || exits[0] != 1 {
		t.Fatalf("AfterExit saw %v", exits)
	}
}

// An exit 0 ends the supervisor: it is final, never restarted.
func TestSupervisorEndsOnExitZero(t *testing.T) {
	cmd, runs := script(t, 1, 1, 0)
	c := &fakeClock{now: time.Unix(1000, 0)}
	if gaveUp := (Supervisor{Command: cmd, Now: c.Now, Sleep: c.Sleep}).Run(context.Background()); gaveUp || runs() != 3 {
		t.Fatalf("gave up %v after %d runs", gaveUp, runs())
	}
}

// Starts older than the window no longer count: failures spaced out more
// than 300 s per 5 starts are restarted for ever (here until an exit 0).
func TestSupervisorWindowSlides(t *testing.T) {
	cmd, runs := script(t, 1, 1, 1, 1, 1, 1, 1, 0)
	c := &fakeClock{now: time.Unix(1000, 0), step: 100 * time.Second}
	if gaveUp := (Supervisor{Command: cmd, Now: c.Now, Sleep: c.Sleep}).Run(context.Background()); gaveUp || runs() != 8 {
		t.Fatalf("gave up %v after %d runs", gaveUp, runs())
	}
}

// A stop (the context, SIGTERM to the supervisor) stops the service with
// SIGTERM and ends without a restart.
func TestSupervisorStopsItsService(t *testing.T) {
	dir := t.TempDir()
	prog := filepath.Join(dir, "prog")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\ntrap 'echo term > \"$1\"; exit 0' TERM\nwhile :; do sleep 0.05; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(dir, "mark")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	started := make(chan struct{})
	go func() {
		done <- Supervisor{Command: func() *exec.Cmd { close(started); return exec.Command(prog, mark) }}.Run(ctx)
	}()
	<-started
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case gaveUp := <-done:
		if gaveUp {
			t.Fatal("a stop counted as giving up")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the supervisor did not stop")
	}
	if b, _ := os.ReadFile(mark); strings.TrimSpace(string(b)) != "term" {
		t.Fatalf("the service got no SIGTERM: %q", b)
	}
}

// StopWait bounds that wait (drain-d1, architect): a service that does not end
// on SIGTERM, a stopped one included, is killed after it, its exit handled as
// any other and nothing started again. One that ends within it is left to; 0
// waits for good.
func TestSupervisorKillsAServiceThatDoesNotStop(t *testing.T) {
	for _, c := range []struct {
		name, body string
		freeze     bool
		wait       time.Duration
		code       int // -1: killed
	}{
		{"ignores SIGTERM", "trap '' TERM\necho $$ > \"$1\"\nwhile :; do sleep 0.05; done", false, 200 * time.Millisecond, -1},
		{"frozen", "echo $$ > \"$1\"\nwhile :; do sleep 0.05; done", true, 200 * time.Millisecond, -1},
		{"ends within the wait", "trap 'sleep 0.3; exit 7' TERM\necho $$ > \"$1\"\nwhile :; do sleep 0.05; done", false, 20 * time.Second, 7},
		{"no bound", "trap 'sleep 0.3; exit 7' TERM\necho $$ > \"$1\"\nwhile :; do sleep 0.05; done", false, 0, 7},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			prog, mark := filepath.Join(dir, "prog"), filepath.Join(dir, "mark")
			// Read by sh, never executed itself: a sibling's fork may still hold
			// the file open for writing, and executing it then is "text file busy".
			if err := os.WriteFile(prog, []byte(c.body+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			runs, codes := 0, []int{}
			var log strings.Builder // read once Run has returned
			done := make(chan bool, 1)
			go func() {
				done <- Supervisor{StopWait: c.wait, Log: &log, AfterExit: func(code int) { codes = append(codes, code) },
					Command: func() *exec.Cmd { runs++; return exec.Command("/bin/sh", prog, mark) }}.Run(ctx)
			}()
			pid := 0 // the program's own word: it may run before Start has returned
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if b, _ := os.ReadFile(mark); strings.HasSuffix(string(b), "\n") {
					var err error
					if pid, err = strconv.Atoi(strings.TrimSpace(string(b))); err != nil {
						t.Fatal(err)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the program did not start")
				}
			}
			if c.freeze {
				if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
					t.Fatal(err)
				}
				for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) { // stopped indeed, or SIGTERM still ends it
					if b, _ := exec.Command("ps", "-o", "state=", "-p", strconv.Itoa(pid)).Output(); strings.HasPrefix(strings.TrimSpace(string(b)), "T") {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("the program did not stop")
					}
				}
			}
			cancel()
			select {
			case gaveUp := <-done:
				if gaveUp || runs != 1 || len(codes) != 1 || codes[0] != c.code {
					t.Fatalf("gave up %v, %d runs, exits %v, want one exit %d; its log:\n%s", gaveUp, runs, codes, c.code, log.String())
				}
			case <-time.After(8 * time.Second):
				_ = syscall.Kill(pid, syscall.SIGKILL)
				t.Fatal("the supervisor did not stop")
			}
		})
	}
}

// The burst is judged when the next start would really happen, not at a
// projected time: a sleep that overruns until the oldest start left the
// window lets the service start again (reviewer-codex).
func TestSupervisorJudgesTheBurstAtTheRealStart(t *testing.T) {
	cmd, runs := script(t, 1, 1, 1, 1, 1, 0)
	c := &fakeClock{now: time.Unix(1000, 0), step: 60 * time.Second} // starts at 0, 60, 120, 180, 240
	sleep := func(ctx context.Context, d time.Duration) bool {
		if len(c.sleeps) == 4 { // the fifth wait overruns to t=300+: the start at 0 has left the window
			c.sleeps = append(c.sleeps, d)
			c.now = time.Unix(1000+301, 0)
			return true
		}
		return c.Sleep(ctx, d)
	}
	if gaveUp := (Supervisor{Command: cmd, Now: c.Now, Sleep: sleep}).Run(context.Background()); gaveUp || runs() != 6 {
		t.Fatalf("gave up %v after %d runs", gaveUp, runs())
	}
}
