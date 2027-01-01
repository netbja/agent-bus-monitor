package main

import (
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/screen"
)

// barTerm is the person's terminal: what it was sent, what it shows, its size.
type barTerm struct {
	mu         sync.Mutex
	raw        bytes.Buffer
	scr        screen.Screen
	cols, rows int
	winch      chan os.Signal
	keys       *io.PipeWriter
	done       chan error
}

func (b *barTerm) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.raw.Write(p)
	return b.scr.Write(p)
}

func (b *barTerm) size() (int, int) { b.mu.Lock(); defer b.mu.Unlock(); return b.cols, b.rows }

func (b *barTerm) resize(cols, rows int) {
	b.mu.Lock()
	b.cols, b.rows = cols, rows
	b.scr.Resize(cols, rows)
	b.mu.Unlock()
	select {
	case b.winch <- syscall.SIGWINCH:
	default:
	}
}

func (b *barTerm) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Split(b.scr.Snapshot(0).Plain(), "\n")
}

func (b *barTerm) last() string { l := b.lines(); return l[len(l)-1] }

func (b *barTerm) sent() string { b.mu.Lock(); defer b.mu.Unlock(); return b.raw.String() }

func (b *barTerm) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not seen: %s\n%s", what, strings.Join(b.lines(), "\n"))
		}
	}
}

func (b *barTerm) shows(t *testing.T, s string) {
	t.Helper()
	b.until(t, s, func() bool { return strings.Contains(strings.Join(b.lines(), "\n"), s) })
}

func (b *barTerm) left(t *testing.T) {
	t.Helper()
	select {
	case err := <-b.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the attach did not end")
	}
}

// openBar attaches a terminal of that size to a shell that runs as coder.
func openBar(t *testing.T, cols, rows int, change func(*attachSession)) (*barTerm, *holder.Client, holder.TermInfo) {
	t.Helper()
	cl, sock, term := attachWorldOf(t, "PS1='$ ' exec sh -i")
	in, keys := io.Pipe()
	b := &barTerm{scr: screen.New(cols, rows, 100), cols: cols, rows: rows, winch: make(chan os.Signal, 1), keys: keys, done: make(chan error, 1)}
	t.Cleanup(func() { keys.Close() }) // closing the emulator races with its own reader (x/vt)
	s := attachSession{Socket: sock, Term: term, Prefix: "f12", In: in, Out: b, Size: b.size, Resized: b.winch, Bar: true}
	if change != nil {
		change(&s)
	}
	go func() { b.done <- runAttach(s) }()
	return b, cl, term
}

const barWay = "  F12 then d  leave · coder · Ctrl-C goes to the agent"

// A whole attach with the bar: the agent has one row less, the bar follows
// the prefix, D leaves, and nothing of it stays.
func TestAttachBarSession(t *testing.T) {
	b, cl, _ := openBar(t, 100, 30, nil)
	b.until(t, "the bar", func() bool { return b.last() == barWay })
	io.WriteString(b.keys, "stty size\r")
	b.shows(t, "29 100")
	io.WriteString(b.keys, "seq 1 60\r") // it scrolls, the bar does not
	b.shows(t, "60")
	io.WriteString(b.keys, "\x1b[24~")
	b.until(t, "the bar waiting", func() bool { return strings.HasPrefix(b.last(), "  F12 …  d leave · ") })
	io.WriteString(b.keys, "z")
	b.until(t, "the bar again", func() bool { return b.last() == barWay })
	if n := strings.Count(strings.Join(b.lines(), "\n"), "F12"); n != 1 {
		t.Errorf("the bar is on the screen %d times", n)
	}
	io.WriteString(b.keys, "while :; do echo busy; done\r") // output still flowing as the person leaves
	b.shows(t, "busy")
	io.WriteString(b.keys, "\x1b[24~D")
	b.left(t)
	end := b.sent()
	time.Sleep(200 * time.Millisecond)
	if b.sent() != end {
		t.Error("something was written after the terminal was restored")
	}
	if want := attachRestore + "\x1b[30;1H\x1b[2K"; !strings.HasSuffix(end, want) {
		t.Errorf("the attach ends on %q", end[max(0, len(end)-120):])
	}
	if b.last() != "" {
		t.Errorf("the bar stays: %q", b.last())
	}
	if r, err := cl.Call(holder.List{}); err != nil || !r.Terms[0].Alive {
		t.Errorf("the agent did not outlive the attach: %+v %v", r, err)
	}
}

// With no banner before it, a key typed before the person can have read the
// agent's screen is dropped, as the banner drops it; the prefix is not, nor
// a focus report, or a person who looks away would count as there.
func TestAttachBarDropsUnseenKeys(t *testing.T) {
	b, cl, term := openBar(t, 100, 30, func(s *attachSession) { s.Banner = time.Minute })
	io.WriteString(b.keys, "echo too-early\r")
	b.until(t, "the bar at once, no banner", func() bool { return b.last() == barWay })
	io.WriteString(b.keys, "echo too-early\r\x1b[O")
	b.until(t, "the blur", func() bool {
		r, err := cl.Call(holder.ActivityReq{Term: term.ID})
		return err == nil && r.Activity.FocusedViewers == 0
	})
	time.Sleep(attachUnseen + 100*time.Millisecond)
	io.WriteString(b.keys, "echo in-time\r")
	b.shows(t, "\nin-time")
	if got := b.sent(); strings.Contains(got, "too-early") || strings.Contains(got, "To leave") {
		t.Errorf("a key typed too early was sent, or the banner shown: %q", got)
	}
	io.WriteString(b.keys, "\x1b[24~d")
	b.left(t)

	b, _, _ = openBar(t, 100, 30, func(s *attachSession) { s.Banner = time.Minute })
	io.WriteString(b.keys, "\x1b[24~")
	io.WriteString(b.keys, "d")
	b.left(t)
}

// A change of size: the agent gets the new one, the bar is on the new last
// row and nowhere else, keys typed meanwhile arrive in order, and an Esc
// just before it does not give the agent its old size back.
func TestAttachBarResize(t *testing.T) {
	b, cl, term := openBar(t, 100, 30, nil)
	b.until(t, "the bar", func() bool { return b.last() == barWay })
	io.WriteString(b.keys, "\x1b[O") // the person looks away: still so after the new attach
	io.WriteString(b.keys, "stty -echo; PS1=\r")
	time.Sleep(200 * time.Millisecond)
	for _, size := range [][2]int{{100, 50}, {100, 24}, {120, 41}, {100, 8}, {100, 26}} {
		if size[1] == 50 { // five changes, one after the other
			for r := 31; r < 35; r++ {
				b.resize(100, r)
				time.Sleep(20 * time.Millisecond)
			}
		}
		io.WriteString(b.keys, "\x1b")
		time.Sleep(2 * escFlush)
		b.resize(size[0], size[1])
		inner := size[1] - 1
		if size[1] < barMinRows {
			inner = size[1]
		}
		io.WriteString(b.keys, "\x7f\x15") // the shell's line is empty again
		var want strings.Builder
		for i := range 40 { // typed across the switch
			io.WriteString(b.keys, string(rune('a'+i%26)))
			want.WriteByte(byte('a' + i%26))
			time.Sleep(8 * time.Millisecond)
		}
		io.WriteString(b.keys, "\x15echo k-"+want.String()+"\r")
		b.shows(t, "k-"+want.String())
		io.WriteString(b.keys, "stty size\r")
		b.shows(t, strings.Join([]string{strconv.Itoa(inner), strconv.Itoa(size[0])}, " "))
		if size[1] < barMinRows {
			if s := strings.Join(b.lines(), "\n"); strings.Contains(s, "leave") {
				t.Errorf("a bar on %d rows:\n%s", size[1], s)
			}
			continue
		}
		b.until(t, "one bar, on the last row", func() bool {
			return b.last() == barWay && strings.Count(strings.Join(b.lines(), "\n"), "F12") == 1
		})
	}
	r, err := cl.Call(holder.ActivityReq{Term: term.ID})
	if err != nil || r.Activity.FocusedViewers != 0 || r.Activity.Viewers != 1 {
		t.Errorf("after the changes: %+v %v", r.Activity, err)
	}
	io.WriteString(b.keys, "\x1b[24~d")
	b.left(t)
}

// The bar tells of the keys held, and a change of size does not leave it on
// a hold that ended meanwhile: the holder tells a new viewer of a hold only
// while there is one. A relay in front of the holder says the holds.
func TestAttachBarHoldAcrossAResize(t *testing.T) {
	notices := make(chan holder.HoldNotice)
	var conns atomic.Int32
	b, _, _ := openBar(t, 100, 30, func(s *attachSession) {
		sock := filepath.Join(filepath.Dir(s.Socket), "relay.sock")
		l, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		to := s.Socket
		s.Socket = sock
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				conns.Add(1)
				up, err := net.Dial("unix", to)
				if err != nil {
					c.Close()
					return
				}
				go func() { _, _ = io.Copy(up, c); up.Close() }()
				go relayFrames(c, up, notices)
			}
		}()
	})
	hold := func(n int, active bool) {
		t.Helper()
		select {
		case notices <- holder.HoldNotice{Kind: "wake", Held: n, Active: active}:
		case <-time.After(5 * time.Second):
			t.Fatal("no viewer took the notice")
		}
	}
	const held = "  F12 then d  leave · 12 keys held: F12 r sends, F12 x drops"
	b.until(t, "the bar", func() bool { return b.last() == barWay })
	hold(12, true)
	b.until(t, "the hold", func() bool { return b.last() == held })
	hold(0, false)
	b.until(t, "its end", func() bool { return b.last() == barWay })
	hold(12, true)
	b.until(t, "the second hold", func() bool { return b.last() == held })
	b.resize(100, 40) // the new viewer is told of none: it ended
	b.until(t, "no hold on the new attach", func() bool { return conns.Load() == 2 && b.last() == barWay })
	io.WriteString(b.keys, "\x1b[24~r") // nothing to release: the bell
	b.until(t, "the bell", func() bool { return strings.Contains(b.sent(), "\a\x1b") || strings.HasSuffix(b.sent(), "\a") })
	hold(3, true) // and one that stands is shown
	b.until(t, "the hold on the new attach", func() bool { return strings.Contains(b.last(), "3 keys held") })
	io.WriteString(b.keys, "\x1b[24~d")
	b.left(t)
}

// relayFrames copies the holder's frames to the viewer, and the notices
// between two of them.
func relayFrames(c, up net.Conn, notices chan holder.HoldNotice) {
	defer c.Close()
	type frame struct {
		typ byte
		b   []byte
	}
	in := make(chan frame)
	go func() {
		defer close(in)
		for {
			typ, b, err := holder.ReadFrame(up)
			if err != nil {
				return
			}
			in <- frame{typ, b}
		}
	}()
	for seen := false; ; { // no notice before the agent's screen
		n := notices
		if !seen {
			n = nil
		}
		select {
		case f, ok := <-in:
			if !ok {
				return
			}
			seen = seen || f.typ == holder.FrameData
			_ = holder.WriteFrame(c, f.typ, f.b)
		case h := <-n:
			b, _ := holder.EncodeControl(h)
			_ = holder.WriteFrame(c, holder.FrameControl, b)
		}
	}
}

// The program ends: the person is back in their shell, the bar gone.
func TestAttachBarProgramEnds(t *testing.T) {
	b, _, _ := openBar(t, 100, 30, nil)
	b.until(t, "the bar", func() bool { return b.last() == barWay })
	io.WriteString(b.keys, "exit\r")
	b.left(t)
	if b.last() != "" || !strings.HasSuffix(b.sent(), attachRestore+"\x1b[30;1H\x1b[2K") {
		t.Errorf("the bar stays: %q", b.last())
	}
}

// Where there is no bar, the terminal gets what it always got: the setting
// off, an observer, a small terminal.
func TestAttachNoBar(t *testing.T) {
	for name, c := range map[string]struct {
		rows   int
		change func(*attachSession)
	}{
		"off":      {30, func(s *attachSession) { s.Bar = false }},
		"observer": {30, func(s *attachSession) { s.Observe = true }},
		"small":    {barMinRows - 1, nil},
	} {
		b, _, _ := openBar(t, 100, c.rows, c.change)
		b.shows(t, "$")
		io.WriteString(b.keys, "\x1b[24~d")
		b.left(t)
		if got := b.sent(); strings.Contains(got, "leave") || strings.Contains(got, "\x1b7") || !strings.HasSuffix(got, attachRestore) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func (b *barTerm) bars() int { return strings.Count(strings.Join(b.lines(), "\n"), "F12") }

// Smaller and back before the attach is made again: the size is the old one,
// the bar drawn in between is still wiped.
func TestAttachBarResizeAndBack(t *testing.T) {
	b, _, _ := openBar(t, 100, 30, nil)
	b.until(t, "the bar", func() bool { return b.last() == barWay })
	b.resize(100, 20)
	b.until(t, "the bar on 20 rows", func() bool { return strings.Contains(b.sent(), "\x1b[20;1H") })
	b.resize(100, 30)
	b.until(t, "one bar", func() bool { return b.last() == barWay && b.bars() == 1 })
	io.WriteString(b.keys, "\x1b[24~d")
	b.left(t)
}

// A change of size on the alternate screen: the normal one comes back without
// the bar it had.
func TestAttachBarResizeOnTheAlternateScreen(t *testing.T) {
	b, _, _ := openBar(t, 100, 20, nil)
	b.until(t, "the bar", func() bool { return b.last() == barWay })
	io.WriteString(b.keys, "printf '\\033[?1049h\\033[H'; echo in-''alt; read x; printf '\\033[?1049l'; echo out-''alt\r")
	b.shows(t, "in-alt")
	b.resize(100, 30)
	time.Sleep(3 * attachSettle)
	io.WriteString(b.keys, "\r")
	b.shows(t, "out-alt")
	b.until(t, "one bar", func() bool { return b.last() == barWay && b.bars() == 1 })
	io.WriteString(b.keys, "\x1b[24~d")
	b.left(t)
}

// slowSecond is a relay to the holder that keeps the second attach's answer
// for d.
func slowSecond(t *testing.T, s *attachSession, d time.Duration) {
	sock := filepath.Join(filepath.Dir(s.Socket), "slow.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	to := s.Socket
	s.Socket = sock
	go func() {
		for n := 1; ; n++ {
			c, err := l.Accept()
			if err != nil {
				return
			}
			up, err := net.Dial("unix", to)
			if err != nil {
				c.Close()
				return
			}
			go func() { _, _ = io.Copy(up, c); up.Close() }()
			go func(second bool) {
				defer c.Close()
				for i := 0; ; i++ {
					typ, f, err := holder.ReadFrame(up)
					if err != nil {
						return
					}
					if second && i == 1 { // after the welcome
						time.Sleep(d)
					}
					if holder.WriteFrame(c, typ, f) != nil {
						return
					}
				}
			}(n == 2)
		}
	}()
}

// A holder that does not answer the second attach does not take the way out
// away: the first attach goes on.
func TestAttachBarLeavesAStuckHolder(t *testing.T) {
	b, _, _ := openBar(t, 100, 30, func(s *attachSession) { slowSecond(t, s, time.Minute) })
	b.until(t, "the bar", func() bool { return b.last() == barWay })
	b.resize(100, 40)
	time.Sleep(2 * attachSettle)
	io.WriteString(b.keys, "\x1b[24~d")
	b.left(t)
}

// An Esc just before the second attach does not join the key typed during it.
func TestAttachBarEscBeforeAResize(t *testing.T) {
	for range 6 {
		b, _, _ := openBar(t, 100, 30, func(s *attachSession) { slowSecond(t, s, 120*time.Millisecond) })
		b.until(t, "the bar", func() bool { return b.last() == barWay })
		b.resize(100, 40)
		time.Sleep(attachSettle - 15*time.Millisecond)
		io.WriteString(b.keys, "\x1b")
		time.Sleep(60 * time.Millisecond)
		io.WriteString(b.keys, "\x1b[24~d")
		b.left(t)
	}
}

// No key of the first half second reaches the program, in the same read as
// the prefix neither.
func TestAttachBarUnseenKeysAfterThePrefix(t *testing.T) {
	b, _, _ := openBar(t, 100, 30, func(s *attachSession) { s.Banner = time.Minute })
	b.until(t, "the bar", func() bool { return b.last() == barWay })
	io.WriteString(b.keys, "\x1b[24~zecho too-early\r")
	time.Sleep(attachUnseen + 100*time.Millisecond)
	io.WriteString(b.keys, "echo in-time\r")
	b.shows(t, "\nin-time")
	if strings.Contains(b.sent(), "too-early") {
		t.Error("an unseen Enter was sent")
	}
	io.WriteString(b.keys, "\x1b[24~d")
	b.left(t)
}

// The attach that leaves after a change of size says the new size, then that
// it leaves: without the first, an Esc typed just before would give the agent
// the old size back (§4.4).
func TestAttachBarResizeThenDetach(t *testing.T) {
	said := make(chan any, 16)
	b, _, _ := openBar(t, 100, 30, func(s *attachSession) {
		sock := filepath.Join(filepath.Dir(s.Socket), "said.sock")
		l, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		to := s.Socket
		s.Socket = sock
		go func() {
			for n := 1; ; n++ {
				c, err := l.Accept()
				if err != nil {
					return
				}
				up, err := net.Dial("unix", to)
				if err != nil {
					c.Close()
					return
				}
				go func() { _, _ = io.Copy(c, up); c.Close() }()
				go func(first bool) {
					defer up.Close()
					for {
						typ, f, err := holder.ReadFrame(c)
						if err != nil {
							return
						}
						if first && typ == holder.FrameControl {
							switch m, _ := holder.DecodeControl(f); m.(type) {
							case holder.Resize, holder.Detach:
								said <- m
							}
						}
						if holder.WriteFrame(up, typ, f) != nil {
							return
						}
					}
				}(n == 1)
			}
		}()
	})
	b.until(t, "the bar", func() bool { return b.last() == barWay })
	b.resize(100, 40)
	for _, want := range []any{holder.Resize{Cols: 100, Rows: 39}, holder.Detach{}} {
		select {
		case got := <-said:
			if got != want {
				t.Fatalf("the leaving attach said %#v, want %#v", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("not said: %#v", want)
		}
	}
	io.WriteString(b.keys, "\x1b[24~d")
	b.left(t)
}
