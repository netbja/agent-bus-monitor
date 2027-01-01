package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/service"
)

// agentbus attach (herdr exit spec 4.6): puts the person's terminal on an
// agent's terminal in the project's holder. Raw bytes both ways (the holder
// filters what reaches the person, S3); the prefix key (attach.prefix) is the
// way out. --observe never types or resizes.

// attachGate is the prefix rule per client: the key is free for the
// terminal's client → attach; bound → refused, naming the keys free for it;
// unknown (not probed, or no client) → refused unless the person chose the
// key with --prefix, then one warning line. An observer is never gated: it
// sends no input, so the prefix takes nothing from the program. A refusal
// ends on the command that works (attach-agy-prefix: "f12 is not verified
// for agy" left the person without a key to try): the first key free for the
// client, else ctrl+], shell-quoted (rarely bound by a terminal program; the explicit
// prefix's warning says to press it twice to send it).
func attachGate(project, agent, prefix string, explicit, observe bool, p agentstate.Profile) (warn string, err error) {
	if observe {
		return "", nil
	}
	client := p.Client
	if client == "" {
		client = "this program"
	}
	var free []string
	for k, s := range p.Keys {
		if s == "free" {
			free = append(free, k)
		}
	}
	sort.Strings(free)
	choices := "no key is verified free for it yet"
	example := "ctrl+]"
	if len(free) > 0 {
		choices = "free for it: " + strings.Join(free, ", ")
		example = free[0]
	}
	// quoted as a shell reads it (reviewer-codex r1: a bare ctrl+\ ends the
	// pasted line on a continuation)
	try := rolecfg.ShellJoin([]string{"agentbus", "--project", project, "attach", agent, "--prefix", example})
	switch p.KeyStatus(prefix) {
	case "free":
		return "", nil
	case "bound":
		return "", fmt.Errorf("%s is bound by %s (%s); attach with --prefix <key>, e.g. %s", prefix, client, choices, try)
	}
	if !explicit {
		return "", fmt.Errorf("%s is not verified for %s (%s); choose the key yourself with --prefix <key>, e.g. %s", prefix, client, choices, try)
	}
	return fmt.Sprintf("%s is not verified for %s: press it twice to send it to the program", prefix, client), nil
}

// findAgentTerm is agent's live terminal among the project's holders (a
// terminal's role is the agent it runs): the current build's first, then any
// other's, the newest terminal of a build first.
func findAgentTerm(getenv func(string) string, project, agent string) (string, holder.TermInfo, error) {
	dir, err := holder.ProjectDir(getenv, project)
	if err != nil {
		return "", holder.TermInfo{}, err
	}
	byKey, err := holder.ProjectSockets(dir) // both names (P0-2 B)
	if err != nil {
		return "", holder.TermInfo{}, err
	}
	current := service.BuildKey(holder.BuildID())
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	slices.SortStableFunc(keys, func(a, b string) int { // the current build first
		switch {
		case a == current && b != current:
			return -1
		case b == current && a != current:
			return 1
		}
		return strings.Compare(a, b)
	})
	for _, key := range keys {
		sock := byKey[key]
		cl, err := holder.Dial(sock, holder.BuildID())
		if err != nil {
			continue
		}
		r, err := cl.Call(holder.List{})
		cl.Close()
		if err != nil {
			continue
		}
		for i := len(r.Terms) - 1; i >= 0; i-- {
			if t := r.Terms[i]; t.Role == agent && t.Alive {
				return sock, t, nil
			}
		}
	}
	return "", holder.TermInfo{}, fmt.Errorf("no live terminal of %s in project %s's holders", agent, project)
}

// attachSession is one attach: the terminal, the prefix, the person's
// terminal as streams.
type attachSession struct {
	Socket  string
	Term    holder.TermInfo
	Prefix  string
	Observe bool
	Warn    string // the gate's warning line, written first
	In      io.Reader
	Out     io.Writer
	Size    func() (cols, rows int)
	Resized <-chan os.Signal // SIGWINCH (nil: none)
	// Banner is how long the way out is shown on screen before the agent's
	// screen (P1-8); a key ends it at once. 0: no banner (the title still
	// names it).
	Banner time.Duration
	// Bar keeps the terminal's last row for the way out (attach.bar), where
	// it fits and the attach is no observer's: the banner is not shown then.
	Bar bool
}

// attachBanner is how long agentbus attach shows the way out before the
// agent's screen.
const attachBanner = 2 * time.Second

// attachUnseen is how long after the agent's first screen the person's keys
// are still dropped when no banner was shown: an Enter typed before they
// could read it would answer a dialog they have not seen (attach bar §5).
const attachUnseen = 500 * time.Millisecond

// attachSettle is how long the terminal's size must rest before the attach
// is made again at the new one (attach bar §4.4).
const attachSettle = 150 * time.Millisecond

// attachAgain bounds each wait of that second attach on the holder.
const attachAgain = 2 * time.Second

// startsWithPrefix says whether a chunk of the person's keys begins with a
// press of the prefix, judged on a copy of the scanner (nothing is fed).
func startsWithPrefix(scan *keyScanner, b []byte) bool {
	probe := *scan
	probe.buf = append([]byte(nil), scan.buf...)
	evs := probe.Feed(b)
	if len(evs) == 0 {
		evs = probe.Flush() // a prefix that is a lone escape sequence
	}
	return len(evs) > 0 && (evs[0].Kind == keyPending || evs[0].Kind == keyDetach)
}

// keyLabel is a prefix as the person reads it: F12, Ctrl-].
func keyLabel(k string) string { return config.AttachKeyLabel(k) }

// bannerText is the screen an attach starts on: which agent, and the way
// out, on a cleared screen, before the agent's screen replaces it.
func bannerText(agent, prefix string, observe bool) string {
	k := keyLabel(prefix)
	what := "Attached to " + agent + "."
	if observe {
		what = "Observing " + agent + " (read-only)."
	}
	more := "  " + k + " twice sends " + k + " to " + agent + ". Ctrl-C goes to " + agent + ", it does not leave.\r\n"
	if observe {
		more = "" // an observer sends nothing
	}
	return "\x1b[2J\x1b[H\r\n  " + what + "\r\n\r\n  To leave: press " + k + " then d.\r\n" + more +
		"\r\n  Any other key shows " + agent + "'s screen; that key is not sent.\r\n"
}

// attachRestore leaves the outer terminal as a shell expects it, whatever
// the program set through the stream: synchronized output off, kitty key
// flags popped, mouse and focus and paste reports off, the normal screen,
// the whole scroll region, the cursor shown, the colors reset, the title.
const attachRestore = "\x1b[?2026l\x1b[<u\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?1004l\x1b[?2004l" +
	"\x1b[?1l\x1b>\x1b[?1049l\x1b[r\x1b[?25h\x1b[0m\x1b]2;\x07"

// escFlush is how long a lone ESC (or a cut sequence) waits for the rest
// before it goes as it is: the Escape key itself.
const escFlush = 30 * time.Millisecond

// attachView is the person's side of an attach: their terminal, the bar on
// it, and what the program's output does to both. Every write goes through
// mu, and none follows close.
type attachView struct {
	mu     sync.Mutex
	out    io.Writer
	closed bool
	bar    *attachBar // nil: never a bar in this attach
	state  barState
	focus  focusWatch // the program's focus-reporting resets, across frames
	first  chan struct{}
	pixels atomic.Bool // the mouse is told in pixels: no row to read in it
	seen   bool        // the agent's first screen is written: first is closed
}

func (v *attachView) put(b []byte) {
	if !v.closed && len(b) > 0 {
		_, _ = v.out.Write(b)
	}
}

func (v *attachView) write(b string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.put([]byte(b))
}

func (v *attachView) title(t string) { v.write("\x1b]2;" + t + "\x07") }

// output writes one frame of the program's.
func (v *attachView) output(b []byte) {
	v.mu.Lock()
	defer v.mu.Unlock()
	shown := b
	if v.bar != nil {
		shown = v.bar.feed(b)
	}
	v.put(shown)
	if v.bar != nil {
		v.pixels.Store(v.bar.pixels)
	}
	if v.focus.Feed(b) {
		v.put([]byte("\x1b[?1004h"))
	}
	if !v.seen {
		v.seen = true
		close(v.first)
	}
}

// say changes what the bar speaks of, and draws it.
func (v *attachView) say(change func(*barState)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	change(&v.state)
	if v.bar != nil {
		v.bar.set(v.state.text())
		v.put(v.bar.draw())
	}
}

// fit gives the bar the terminal's new size at once, before the agent has
// it: the bar is shown, moved or gone.
func (v *attachView) fit(cols, rows int, want bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case v.bar == nil:
	case want:
		v.bar.show()
		v.bar.resize(cols, rows)
		v.put(v.bar.draw())
	case !v.bar.off:
		v.put(v.bar.hide())
		v.bar.resize(cols, rows)
	default:
		v.bar.resize(cols, rows)
	}
}

// close restores the terminal; nothing is written after it, or a late frame
// would set the scroll region again in the person's shell.
func (v *attachView) close() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.put([]byte(attachRestore))
	if v.bar != nil && !v.bar.off {
		v.put(fmt.Appendf(nil, "\x1b[%d;1H\x1b[2K", v.bar.rows))
	}
	v.closed = true
}

// attachLink is one connection to the agent's terminal. done is closed at
// its end: the program ended, or the holder closed the stream.
type attachLink struct {
	cl   *holder.Client
	done chan struct{}
}

// linkTo attaches cl to the agent's terminal, or closes it.
func linkTo(cl *holder.Client, s attachSession, cols, rows int) (*attachLink, error) {
	if _, err := cl.Call(holder.Attach{Term: s.Term.ID, Observe: s.Observe, Cols: cols, Rows: rows}); err != nil {
		cl.Close()
		return nil, err
	}
	return &attachLink{cl: cl, done: make(chan struct{})}, nil
}

// runAttach runs one attach until the person detaches or the program ends.
func runAttach(s attachSession) error {
	scan, err := newKeyScanner(s.Prefix)
	if err != nil {
		return err
	}
	k := keyLabel(s.Prefix)
	v := &attachView{out: s.Out, first: make(chan struct{}), state: barState{agent: s.Term.Role, prefix: s.Prefix, warn: s.Warn}}
	// The title always names the way out (P1-8); a notice replaces it while
	// it lasts, then it comes back.
	way := "agentbus attach " + s.Term.Role + ": " + k + " then d detaches"
	if s.Warn != "" {
		way += "; " + s.Warn
	}
	idle := func() {
		v.title(way)
		v.say(func(b *barState) { b.pending = false })
	}
	// size is the terminal's, and the program's rows on it.
	size := func() (cols, rows, inner int, bar bool) {
		cols, rows = s.Size()
		if bar = s.Bar && !s.Observe && barFits(cols, rows); bar {
			return cols, rows, rows - 1, true
		}
		return cols, rows, rows, false
	}
	cl, err := holder.Dial(s.Socket, holder.BuildID())
	if err != nil {
		return err
	}
	defer func() { cl.Close() }() // the link's in use

	defer v.close()
	// Focus reports from the outer terminal (attachRestore turns them off):
	// the holder's person-active judgement needs to know when the person
	// looks away (reviewer-codex).
	v.write("\x1b[?1004h")
	v.title(way)

	chunks := make(chan []byte)
	go func() { // the person's keys
		buf := make([]byte, 4096)
		for {
			n, err := s.In.Read(buf)
			if n > 0 {
				chunks <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				close(chunks)
				return
			}
		}
	}()
	cols, rows, inner, bar := size()
	// The banner: the way out on screen before the agent's (P1-8), where no
	// bar says it. A key ends it and is dropped: the person has not seen the
	// agent's screen, and an Enter would answer a dialog they never read
	// (foureyes). Only a chunk that starts with the prefix goes on to the
	// scanner, so <prefix> d works during the banner. A closed input ends the
	// attach.
	var first []byte
	if s.Banner > 0 && !bar {
		v.write(bannerText(s.Term.Role, s.Prefix, s.Observe))
		select {
		case <-time.After(s.Banner):
		case b, ok := <-chunks:
			if !ok {
				return nil
			}
			if startsWithPrefix(scan, b) {
				first = b
			}
		}
		v.write("\x1b[2J\x1b[H")
		cols, rows, inner, bar = size()
	}
	link, err := linkTo(cl, s, cols, inner)
	if err != nil {
		return err
	}
	if s.Bar && !s.Observe {
		v.bar = newAttachBar(cols, rows, v.state.text())
		v.bar.off = !bar
	}
	if bar {
		scan.rows = inner
		v.fit(cols, rows, true)
	}

	var heldMu sync.Mutex
	start := func(l *attachLink) {
		go func() { // the program's output, and the holder's notices
			defer close(l.done)
			for {
				typ, b, err := l.cl.ReadFrame()
				if err != nil {
					return
				}
				if typ == holder.FrameData {
					v.output(b)
					continue
				}
				c, err := holder.DecodeControl(b)
				n, ok := c.(holder.HoldNotice)
				if err != nil || !ok {
					continue
				}
				heldMu.Lock()
				scan.held = n.Active
				heldMu.Unlock()
				v.say(func(b *barState) { b.holding, b.held = n.Active, n.Held })
				if n.Active {
					v.title(fmt.Sprintf("agentbus attach: a %s may be left in the input; %d keys held: %s r sends them, %s x drops them", n.Kind, n.Held, k, k))
				} else {
					v.title(way)
				}
			}
		}()
	}
	start(link)

	// again attaches a second time, at the terminal's new size, and leaves
	// the first attach (attach bar §4.4): only the holder can redraw a screen
	// whose old bar may be anywhere, and it does for a new viewer. The new
	// one is there before the old one goes, so the dispatcher never finds the
	// terminal free; the keys wait in chunks meanwhile.
	blurred := false
	again := func(cols, inner int) {
		// No key is read meanwhile, the way out neither: a holder that does
		// not answer gets attachAgain, no more.
		var next *attachLink
		ctx, cancel := context.WithTimeout(context.Background(), attachAgain)
		defer cancel()
		ncl, err := holder.DialContext(ctx, s.Socket, holder.BuildID())
		if err == nil {
			stop := context.AfterFunc(ctx, func() { ncl.Close() })
			next, err = linkTo(ncl, s, cols, inner)
			if !stop() && err == nil {
				err = ctx.Err()
			}
		}
		if err != nil {
			_ = link.cl.SendControl(holder.Resize{Cols: cols, Rows: inner})
			return
		}
		// The size first: a lone Esc still pending makes the leaving viewer
		// the active one, and its size the agent's.
		_ = link.cl.SendControl(holder.Resize{Cols: cols, Rows: inner})
		_ = link.cl.SendControl(holder.Detach{})
		select { // its last keys are the program's before any new one is sent
		case <-link.done:
		case <-time.After(attachAgain):
			link.cl.Close()
			<-link.done
		}
		link.cl.Close()
		// A hold is told to a new viewer only while there is one.
		heldMu.Lock()
		was := scan.held
		scan.held = false
		heldMu.Unlock()
		v.say(func(b *barState) { b.holding, b.held = false, 0 })
		if was {
			v.title(way)
		}
		if blurred { // a new viewer counts as looking
			_ = next.cl.SendControl(holder.Focus{In: false})
		}
		link, cl = next, next.cl
		start(link)
	}

	// Until attachUnseen after the agent's first screen, with no banner
	// before it, no key goes to the program, as during the banner: the person
	// has not seen what it would answer. The prefix and what follows it work.
	unseen := bar && s.Banner > 0
	// apply runs the scanner's events; true when the attach ends.
	apply := func(evs []keyEvent) (bool, error) {
		for _, e := range evs {
			var err error
			switch e.Kind {
			case keySend:
				if !s.Observe && !unseen {
					err = link.cl.SendData(e.Data)
				}
			case keyPending:
				v.title("agentbus attach: " + k + " … (d detach, " + k + " sends it)")
				v.say(func(b *barState) { b.pending = true })
			case keyDone:
				idle()
			case keyDetach:
				_ = link.cl.SendControl(holder.Detach{})
				return true, nil
			case keyRelease:
				v.say(func(b *barState) { b.pending = false })
				err = link.cl.SendControl(holder.Release{})
			case keyDiscard:
				v.say(func(b *barState) { b.pending = false })
				err = link.cl.SendControl(holder.Discard{})
			case keyBell:
				idle()
				v.write("\a")
			case keyFocusIn, keyFocusOut:
				blurred = e.Kind == keyFocusOut
				err = link.cl.SendControl(holder.Focus{In: e.Kind == keyFocusIn})
			}
			if err != nil {
				return true, err
			}
		}
		return false, nil
	}

	flush := time.NewTimer(time.Hour)
	flush.Stop()
	feed := func(b []byte) (bool, error) {
		heldMu.Lock()
		scan.pixels = v.pixels.Load()
		evs := scan.Feed(b)
		pending := len(scan.buf) > 0
		heldMu.Unlock()
		if done, err := apply(evs); done {
			return true, err
		}
		if pending {
			flush.Reset(escFlush)
		}
		return false, nil
	}
	if first != nil { // the key that ended the banner
		if done, err := feed(first); done {
			return err
		}
	}
	firstPaint := v.first
	if !unseen {
		firstPaint = nil
	}
	var seen <-chan time.Time
	settle := time.NewTimer(time.Hour)
	settle.Stop()
	moved := false // the terminal had another size since the last attach
	for {
		select {
		case <-link.done:
			return nil
		case <-firstPaint:
			firstPaint, seen = nil, time.After(attachUnseen)
		case <-seen:
			seen, unseen = nil, false
		case <-s.Resized:
			if s.Observe {
				continue
			}
			c, r, in, now := size()
			if !bar && !now { // no bar before nor after: the size alone
				cols, inner = c, in
				v.fit(c, r, false)
				_ = link.cl.SendControl(holder.Resize{Cols: c, Rows: r})
				continue
			}
			heldMu.Lock()
			scan.rows = 0
			if now {
				scan.rows = in
			}
			heldMu.Unlock()
			v.fit(c, r, now)
			moved = moved || c != cols || in != inner || now != bar
			settle.Reset(attachSettle)
		case <-settle.C:
			if len(scan.buf) > 0 { // a lone Esc goes first, or it would join the next key
				settle.Reset(2 * escFlush)
				continue
			}
			c, _, in, now := size()
			if moved || c != cols || in != inner || now != bar { // back to the old size too: a bar may stand where it was
				moved = false
				again(c, in)
				cols, inner, bar = c, in, now
			}
		case b, ok := <-chunks:
			if !ok {
				return nil // the person's terminal closed
			}
			if done, err := feed(b); done {
				return err
			}
		case <-flush.C:
			heldMu.Lock()
			evs := scan.Flush()
			heldMu.Unlock()
			if done, err := apply(evs); done {
				return err
			}
		}
	}
}

// attachBarSetting is attach.bar.
func attachBarSetting(getenv func(string) string) bool {
	r := config.Resolver{Getenv: getenv, Files: []*config.File{config.Load(config.Path(getenv), "config.toml")}}
	on, _ := r.Get("attach.bar").Value.(bool)
	return on
}

// runAttachCmd is `agentbus --project <p> attach <agent> [--observe]
// [--prefix <key>]`.
func runAttachCmd(project string, args []string, stdout, stderr io.Writer) int {
	var agent, prefix string
	observe := false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--observe":
			observe = true
		case a == "--prefix" && i+1 < len(args):
			prefix, i = args[i+1], i+1
		case !strings.HasPrefix(a, "-") && agent == "":
			agent = a
		default:
			fmt.Fprintln(stderr, "usage: agentbus --project <p> attach <agent> [--observe] [--prefix <key>]")
			return 2
		}
	}
	if agent == "" {
		fmt.Fprintln(stderr, "usage: agentbus --project <p> attach <agent> [--observe] [--prefix <key>]")
		return 2
	}
	explicit := prefix != ""
	if !explicit {
		r := config.Resolver{Getenv: os.Getenv, Files: []*config.File{config.Load(config.Path(os.Getenv), "config.toml")}}
		got := r.Get("attach.prefix")
		if got.Invalid {
			fmt.Fprintf(stderr, "agentbus attach: %s is not an attach prefix\n", config.EnvName("attach.prefix"))
			return 2
		}
		prefix = got.Value.(string)
	}
	if !config.AttachPrefixAllowed(prefix) {
		fmt.Fprintf(stderr, "agentbus attach: %q is not an attach prefix (f1-f12, ctrl+<letter>, ctrl+\\, ctrl+]; not ctrl+c/d/h/i/j/m/q/s/z)\n", prefix)
		return 2
	}
	sock, t, err := findAgentTerm(os.Getenv, project, agent)
	if err != nil {
		fmt.Fprintf(stderr, "agentbus attach: %v\n", err)
		return 1
	}
	warn, err := attachGate(project, agent, prefix, explicit, observe, agentstate.Profiles()[t.Profile])
	if err != nil {
		fmt.Fprintf(stderr, "agentbus attach: refused: %v\n", err)
		return 1
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		fmt.Fprintln(stderr, "agentbus attach: the standard input is not a terminal")
		return 1
	}
	old, err := term.MakeRaw(fd)
	if err != nil {
		fmt.Fprintf(stderr, "agentbus attach: %v\n", err)
		return 1
	}
	defer term.Restore(fd, old)
	size := func() (int, int) {
		c, r, err := term.GetSize(int(os.Stdout.Fd()))
		if err != nil || c <= 0 || r <= 0 {
			return 0, 0 // the holder keeps its size
		}
		return c, r
	}
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)
	err = runAttach(attachSession{Socket: sock, Term: t, Prefix: prefix, Observe: observe, Warn: warn,
		In: os.Stdin, Out: os.Stdout, Size: size, Resized: winch, Banner: attachBanner, Bar: attachBarSetting(os.Getenv)})
	term.Restore(fd, old)
	var re *holder.RemoteError
	switch {
	case errors.As(err, &re):
		fmt.Fprintf(stderr, "agentbus attach: %v\n", err)
		return 1
	case err != nil:
		fmt.Fprintf(stderr, "agentbus attach: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "detached from %s\n", agent)
	return 0
}
