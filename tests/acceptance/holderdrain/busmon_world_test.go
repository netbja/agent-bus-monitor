package holderdrain

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"
)

// What busmon's action (D3) adds to a world: the person's busmon, built from
// this tree as the new build, in a terminal the test types in and reads.

const panelCols, panelRows = 160, 48

// Panel is one busmon on the world's project.
type Panel struct {
	w    *World
	cmd  *exec.Cmd
	pty  *os.File
	emu  *vt.SafeEmulator
	mu   sync.Mutex
	raw  bytes.Buffer // what it wrote
	done chan struct{}
}

// Busmon starts one, beside the installed agentbus, as the person. more
// replaces entries of its environment.
func (w *World) Busmon(more ...string) *Panel {
	w.t.Helper()
	if _, err := os.Stat(w.path("panel/busmon")); err != nil {
		if err := os.MkdirAll(w.path("panel"), 0o700); err != nil {
			w.t.Fatal(err)
		}
		busmonOnce.Do(func() { busmonErr = build(repoRoot(w.t), newBuild, "busmon") })
		if busmonErr != nil {
			w.t.Fatal(busmonErr)
		}
		w.copy(built.dir+"/busmon", "panel/busmon")
		if _, err := os.Lstat(w.path("panel/agentbus")); err != nil {
			if err := os.Symlink(w.path("checkout/agentbus"), w.path("panel/agentbus")); err != nil {
				w.t.Fatal(err)
			}
		}
	}
	w.write("cache/agentbus/busmon/_tour.json", `{"seen":99}`, 0o600) // the tour would cover the first screen
	p := &Panel{w: w, emu: vt.NewSafeEmulator(panelCols, panelRows), done: make(chan struct{})}
	p.cmd = exec.Command(w.path("panel/busmon"), "--project", w.Project, "--as", person)
	p.cmd.Dir, p.cmd.Env = w.path("work"), append(w.env("AGENT_BUS_HUMAN="+person), append([]string{"COLORTERM=truecolor"}, more...)...)
	var err error
	if p.pty, err = pty.StartWithSize(p.cmd, &pty.Winsize{Cols: panelCols, Rows: panelRows}); err != nil {
		w.t.Fatal(err)
	}
	go func() {
		defer close(p.done)
		buf := make([]byte, 64<<10)
		for {
			n, err := p.pty.Read(buf)
			p.mu.Lock()
			p.raw.Write(buf[:n])
			p.mu.Unlock()
			_, _ = p.emu.Write(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	go func() { // the terminal's answers to busmon's questions
		buf := make([]byte, 4096)
		for {
			n, err := p.emu.Read(buf)
			if err != nil {
				return
			}
			_, _ = p.pty.Write(buf[:n])
		}
	}()
	w.t.Cleanup(p.Close)
	// The Agents line counts them: a free agent's name may not be drawn at the
	// first start (busmon redesign, uxR1), and "0 working 0 free" is not read yet.
	p.Until("busmon has read the team", `Agents\b.*\b[1-9]\d* (agents|working|free|held)\b`)
	return p
}

var (
	busmonOnce sync.Once
	busmonErr  error
)

// Close ends busmon as a closed terminal window does.
func (p *Panel) Close() {
	if p.w.t.Failed() && p.cmd.ProcessState == nil {
		p.w.t.Logf("busmon's last screen:\n%s", p.Text())
	}
	_ = p.pty.Close()
	if p.cmd.ProcessState == nil {
		_ = p.cmd.Process.Signal(syscall.SIGHUP)
		ended := make(chan struct{})
		go func() { _ = p.cmd.Wait(); close(ended) }()
		select {
		case <-ended:
		case <-time.After(3 * time.Second):
			_ = p.cmd.Process.Kill()
			<-ended
		}
	}
	_ = p.emu.Close()
}

// Text is the screen, one line per row.
func (p *Panel) Text() string {
	var b strings.Builder
	for y := range panelRows {
		for x := range panelCols {
			switch c := p.emu.CellAt(x, y); {
			case c == nil || c.Content == "" && c.Width != 0:
				b.WriteByte(' ')
			case c.Content != "":
				b.WriteString(c.Content)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// Raw is every byte busmon wrote.
func (p *Panel) Raw() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.raw.String()
}

// Until waits until the screen matches re, per line.
func (p *Panel) Until(what, re string) {
	p.w.t.Helper()
	m := regexp.MustCompile(`(?m)` + re)
	for end := time.Now().Add(drainTime); !m.MatchString(p.Text()); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			p.w.t.Fatalf("not within %v: %s (%s)\n%s", drainTime, what, re, p.Text())
		}
	}
}

// Type types s, then lets busmon draw.
func (p *Panel) Type(s string) {
	p.w.t.Helper()
	if _, err := p.pty.WriteString(s); err != nil {
		p.w.t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
}

// Click clicks the first cell of text, which must be drawn.
func (p *Panel) Click(text string) {
	p.w.t.Helper()
	for y, l := range strings.Split(p.Text(), "\n") {
		if i := strings.Index(l, text); i >= 0 {
			x := len([]rune(l[:i]))
			p.Type(fmt.Sprintf("\x1b[<0;%[1]d;%[2]dM\x1b[<0;%[1]d;%[2]dm", x+1, y+1))
			return
		}
	}
	p.w.t.Fatalf("click: %q is not drawn\n%s", text, p.Text())
}

// Palette runs /cmd, as the person types it.
func (p *Panel) Palette(cmd string) {
	p.w.t.Helper()
	p.Type("/")
	p.Type(cmd)
	p.Type("\r")
}

// Dialog is the text inside busmon's open yes/no dialog, "" with none: the box
// round its hint line, on a screen that shows other boxes.
func (p *Panel) Dialog() string {
	var rows [][]rune
	for _, l := range strings.Split(p.Text(), "\n") {
		rows = append(rows, []rune(l))
	}
	at := func(x, y int) rune {
		if y < 0 || y >= len(rows) || x < 0 || x >= len(rows[y]) {
			return 0
		}
		return rows[y][x]
	}
	for y, l := range rows {
		i := strings.Index(string(l), "y / n ")
		if i < 0 {
			continue
		}
		left := len([]rune(string(l)[:i]))
		right := left
		for ; left >= 0 && at(left, y) != '│'; left-- {
		}
		for ; right < len(l) && at(right, y) != '│'; right++ {
		}
		top, bottom := y, y
		for ; top >= 0 && at(left, top) == '│'; top-- {
		}
		for ; bottom < len(rows) && at(left, bottom) == '│'; bottom++ {
		}
		var b strings.Builder
		for _, r := range rows[top+1 : bottom] {
			b.WriteString(strings.TrimSpace(string(r[left+1:min(right, len(r))])) + "\n")
		}
		return b.String()
	}
	return ""
}

// Asks waits for a dialog and returns its text.
func (p *Panel) Asks() string {
	p.w.t.Helper()
	p.w.Until(drainTime, "busmon asks", func() bool { return p.Dialog() != "" })
	time.Sleep(200 * time.Millisecond) // drawn whole
	return p.Dialog()
}

// AsksNothing fails the test when a dialog opens within d.
func (p *Panel) AsksNothing(d time.Duration) {
	p.w.t.Helper()
	p.w.Never(d, "busmon opened a dialog", func() bool { return p.Dialog() != "" })
}

// Drains are the argv of the drains running in the world, whoever started them.
func (w *World) Drains() []string {
	var out []string
	for _, pid := range w.procs() {
		if argv := argvOf(pid); strings.Contains(argv, "agentbus") && strings.Contains(argv, " holder drain ") {
			out = append(out, strings.TrimSpace(argv))
		}
	}
	slices.Sort(out)
	return out
}

// Drained waits until no drain runs.
func (w *World) Drained() {
	w.t.Helper()
	w.Until(drainTime, "the drain ends", func() bool { return len(w.Drains()) == 0 })
}
