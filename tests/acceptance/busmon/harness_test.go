// Package busmon holds the acceptance tests of busmon's round 3 (Board, Plan
// and Chat, plan docs/superpowers/specs/2026-12-21-board-plan-chat-r3-plan.md
// §5). They are outside-in: the busmon binary, built from this checkout, runs
// in a pseudo-terminal against a disposable Redis seeded with fixture records;
// the test types keys and mouse events into it and reads the screen a
// terminal emulator draws. Nothing here imports busmon's code.
//
// A coder never edits this package (.agentbus/guardrails holds
// tests/acceptance/**): a test that is wrong goes back to the architect.
package busmon

import (
	"bytes"
	"fmt"
	"image/color"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"
)

// The reference geometry: 1900×1000 px taken as 236×60 cells (plan §5, PR 2).
const (
	refCols = 236
	refRows = 60
)

var (
	buildOnce sync.Once
	busmonBin string
	buildErr  error
)

// repoRoot is the module root, three levels up from this package.
func repoRoot(t testing.TB) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

// TestMain removes what binary built: 55 MB a run, which filled /tmp for every
// agent of the machine (2026-12-22).
func TestMain(m *testing.M) {
	code := m.Run()
	if busmonBin != "" {
		os.RemoveAll(filepath.Dir(busmonBin))
	}
	os.Exit(code)
}

// binary builds cmd/busmon once per test run, into a temporary directory.
func binary(t testing.TB) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "acceptance-busmon-")
		if err != nil {
			buildErr = err
			return
		}
		busmonBin = filepath.Join(dir, "busmon")
		c := exec.Command("go", "build", "-o", busmonBin, "./cmd/busmon")
		c.Dir = repoRoot(t)
		if out, err := c.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("go build ./cmd/busmon: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return busmonBin
}

// Screen is one busmon process in a pseudo-terminal, and the terminal
// emulator that draws what it writes.
type Screen struct {
	t    testing.TB
	pty  *os.File
	cmd  *exec.Cmd
	emu  *vt.SafeEmulator
	mu   sync.Mutex
	raw  bytes.Buffer // every byte busmon wrote, for a failure's log
	done chan struct{}
	cols int
	rows int
}

// Launch starts busmon on the world's project at cols×rows, with args after
// the project flag, and waits until something is drawn.
func Launch(t testing.TB, w *World, cols, rows int, args ...string) *Screen {
	t.Helper()
	bin := binary(t)
	argv := append([]string{"--project", w.Project}, args...)
	c := exec.Command(bin, argv...)
	c.Env = w.Env()
	c.Dir = w.Home
	f, err := pty.StartWithSize(c, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		t.Fatalf("start busmon: %v", err)
	}
	s := &Screen{t: t, pty: f, cmd: c, emu: vt.NewSafeEmulator(cols, rows), done: make(chan struct{}), cols: cols, rows: rows}
	go s.pump()
	go s.replies()
	t.Cleanup(s.close)
	if !s.WaitFor(15*time.Second, func(text string) bool { return strings.TrimSpace(text) != "" }) {
		t.Fatalf("busmon drew nothing in 15 s; output:\n%s", s.rawTail())
	}
	return s
}

// pump feeds busmon's output to the emulator.
func (s *Screen) pump() {
	defer close(s.done)
	buf := make([]byte, 64<<10)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.raw.Write(buf[:n])
			s.mu.Unlock()
			_, _ = s.emu.Write(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// replies forwards the emulator's answers to busmon's terminal queries.
func (s *Screen) replies() {
	_, _ = io.Copy(s.pty, s.emu)
}

func (s *Screen) close() {
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	_ = s.pty.Close()
	_ = s.emu.Close()
	_, _ = s.cmd.Process.Wait()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
	}
	if s.t.Failed() {
		s.t.Logf("last screen:\n%s", s.Text())
	}
}

func (s *Screen) rawTail() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.raw.Bytes()
	if len(b) > 4000 {
		b = b[len(b)-4000:]
	}
	return fmt.Sprintf("%q", b)
}

// Exited reports whether busmon has stopped.
func (s *Screen) Exited(d time.Duration) bool {
	select {
	case <-s.done:
		return true
	case <-time.After(d):
		return false
	}
}

// Text is the screen as plain text, one line per row, trailing blanks cut.
func (s *Screen) Text() string {
	lines := make([]string, s.rows)
	for y := 0; y < s.rows; y++ {
		lines[y] = s.Line(y)
	}
	return strings.Join(lines, "\n")
}

// Line is row y as plain text, trailing blanks cut.
func (s *Screen) Line(y int) string {
	var b strings.Builder
	for x := 0; x < s.cols; x++ {
		c := s.emu.CellAt(x, y)
		if c == nil || c.Content == "" {
			if c != nil && c.Width == 0 && c.Content == "" {
				continue // the tail of a wide character
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteString(c.Content)
	}
	return strings.TrimRight(b.String(), " ")
}

// Cell is the emulator's cell at (x, y), or nil off screen.
func (s *Screen) Cell(x, y int) *uv.Cell { return s.emu.CellAt(x, y) }

// Fg and Bg are a cell's colours (nil: the terminal's default).
func (s *Screen) Fg(x, y int) color.Color {
	if c := s.emu.CellAt(x, y); c != nil {
		return c.Style.Fg
	}
	return nil
}

func (s *Screen) Bg(x, y int) color.Color {
	if c := s.emu.CellAt(x, y); c != nil {
		return c.Style.Bg
	}
	return nil
}

// Find is the first (x, y) where needle starts on screen, by rows; ok false
// when it is not drawn.
func (s *Screen) Find(needle string) (x, y int, ok bool) {
	for y := 0; y < s.rows; y++ {
		if i := strings.Index(s.Line(y), needle); i >= 0 {
			return cellCol(s.Line(y), i), y, true
		}
	}
	return 0, 0, false
}

// FindAll is every row where needle is drawn, with its column.
func (s *Screen) FindAll(needle string) [][2]int {
	var out [][2]int
	for y := 0; y < s.rows; y++ {
		l := s.Line(y)
		off := 0
		for {
			i := strings.Index(l[off:], needle)
			if i < 0 {
				break
			}
			out = append(out, [2]int{cellCol(l, off+i), y})
			off += i + len(needle)
		}
	}
	return out
}

// cellCol is the screen column of byte offset i of a drawn line: one column
// per rune (the wide characters busmon draws are not in the needles).
func cellCol(line string, i int) int { return len([]rune(line[:i])) }

// WaitFor polls the screen until cond holds or d passes.
func (s *Screen) WaitFor(d time.Duration, cond func(text string) bool) bool {
	end := time.Now().Add(d)
	for {
		if cond(s.Text()) {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// Until waits until cond holds, failing the test with what was awaited and
// the screen after d. A step whose effect the next lines read waits for that
// effect: the settle after a key (Type) ends early on a loaded host.
func (s *Screen) Until(d time.Duration, what string, cond func() bool) {
	s.t.Helper()
	if !s.WaitFor(d, func(string) bool { return cond() }) {
		s.t.Fatalf("not within %v: %s\n%s", d, what, s.Text())
	}
}

// WaitText waits until needle is drawn, failing the test after d.
func (s *Screen) WaitText(d time.Duration, needle string) {
	s.t.Helper()
	if !s.WaitFor(d, func(text string) bool { return strings.Contains(text, needle) }) {
		s.t.Fatalf("%q not drawn within %v", needle, d)
	}
}

// Settle waits until the screen stops changing for quiet, at most d.
func (s *Screen) Settle(quiet, d time.Duration) string {
	end := time.Now().Add(d)
	last, since := s.Text(), time.Now()
	for time.Now().Before(end) {
		time.Sleep(20 * time.Millisecond)
		cur := s.Text()
		if cur != last {
			last, since = cur, time.Now()
			continue
		}
		if time.Since(since) >= quiet {
			return cur
		}
	}
	return last
}

// Type sends raw bytes as typed, then lets busmon redraw.
func (s *Screen) Type(b string) {
	s.t.Helper()
	if _, err := s.pty.Write([]byte(b)); err != nil {
		s.t.Fatalf("type %q: %v", b, err)
	}
	s.Settle(150*time.Millisecond, 3*time.Second)
}

// Keys a test types (legacy encodings every terminal sends).
const (
	KeyEnter    = "\r"
	KeyEsc      = "\x1b"
	KeyTab      = "\t"
	KeyShiftTab = "\x1b[Z"
	KeyUp       = "\x1b[A"
	KeyDown     = "\x1b[B"
	KeyRight    = "\x1b[C"
	KeyLeft     = "\x1b[D"
	KeyPgDn     = "\x1b[6~"
	KeyPgUp     = "\x1b[5~"
	KeySpace    = " "
)

// Press types one key. An Esc is followed by a pause so it is not read as
// the start of a sequence.
func (s *Screen) Press(keys ...string) {
	s.t.Helper()
	for _, k := range keys {
		if k == KeyEsc {
			_, _ = s.pty.Write([]byte(k))
			time.Sleep(120 * time.Millisecond)
			s.Settle(150*time.Millisecond, 3*time.Second)
			continue
		}
		s.Type(k)
	}
}

// Click is a left click at screen cell (x, y), zero-based (SGR mouse).
func (s *Screen) Click(x, y int) {
	s.t.Helper()
	s.Type(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", x+1, y+1, x+1, y+1))
}

// ClickText clicks the first cell of needle, failing when it is not drawn.
func (s *Screen) ClickText(needle string) {
	s.t.Helper()
	x, y, ok := s.Find(needle)
	if !ok {
		s.t.Fatalf("click: %q not drawn", needle)
	}
	s.Click(x, y)
}

// Hover moves the mouse to (x, y) with no button held.
func (s *Screen) Hover(x, y int) {
	s.t.Helper()
	s.Type(fmt.Sprintf("\x1b[<35;%d;%dM", x+1, y+1))
}

// Wheel scrolls once at (x, y): down when down, else up.
func (s *Screen) Wheel(x, y int, down bool) {
	s.t.Helper()
	b := 64
	if down {
		b = 65
	}
	s.Type(fmt.Sprintf("\x1b[<%d;%d;%dM", b, x+1, y+1))
}

// Frames samples the screen every step for d and returns how many distinct
// consecutive drawings it saw change, with the time of the last change.
func (s *Screen) Frames(d, step time.Duration) (changes int, last time.Duration) {
	start := time.Now()
	prev := s.emu.Render()
	for time.Since(start) < d {
		time.Sleep(step)
		cur := s.emu.Render()
		if cur != prev {
			changes++
			last = time.Since(start)
			prev = cur
		}
	}
	return changes, last
}

// Mark is how many bytes busmon has written so far, for RawSince.
func (s *Screen) Mark() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.raw.Len()
}

// RawSince is what busmon wrote after mark.
func (s *Screen) RawSince(mark int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.raw.Bytes()[mark:])
}
