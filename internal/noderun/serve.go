package noderun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/frames"
)

// ServeDeps are agentbus node serve's surroundings.
type ServeDeps struct {
	Build      string
	Cores      string
	Home, Data string // the account's home and data folders
	// Run runs the command in the current folder, with this process's
	// environment, and returns its status: the same caps, slots and words as
	// agentbus run --cap. Once ctx ends, the command's group is killed.
	Run func(ctx context.Context, a Ask, h RunIO) Done
	// State is the node's slots and how many are free, slots being the
	// person's number for this node on the host (0 for none).
	State   func(slots int) (most, free int)
	Report  func(slots int) Report // all but the folder, which Serve knows
	In      io.Reader
	Out     io.Writer
	Now     func() time.Time
	Timeout time.Duration // for the host's first word
}

// RunIO is what a run is given: files, so that a process left behind holds
// no goroutine of ours, and the signals the host passes on.
type RunIO struct {
	Stdout, Stderr *os.File
	Signals        <-chan os.Signal
}

// Done is a run's end: NotRun is why it did not start, "" when it did, and
// Code is then agentbus run's own status for it.
type Done struct {
	Code   int
	NotRun string
	Waited time.Duration
}

// Serve answers one host on In and Out. Its own status says nothing: the
// host reads the exit frame.
func Serve(d ServeDeps) int {
	// A write to a closed link is an error here, not the end of this process
	// while its command goes on. Notify, not Ignore: a command would inherit
	// an ignored signal.
	pipe := make(chan os.Signal, 1)
	signal.Notify(pipe, syscall.SIGPIPE)
	defer signal.Stop(pipe)
	s := &sender{w: d.Out}
	used, st, err := serve(d, s)
	if err != nil {
		_ = s.json(frameExit, exit{Code: NotRun, Refused: err.Error()})
	}
	if st != nil {
		defer st.root.Close()
		if used != "" { // the host has its answer, and does not wait for this
			st.tidy(context.Background(), used, d.Now())
		}
	}
	if err != nil {
		return 1
	}
	return 0
}

// next reads one frame of type typ into v.
func next(r io.Reader, typ byte, v any) error {
	got, b, err := frames.Read(r)
	if err != nil {
		return err
	}
	if got != typ {
		return fmt.Errorf("a frame of type %d, not %d", got, typ)
	}
	return json.Unmarshal(b, v)
}

func serve(d ServeDeps, s *sender) (used string, st *store, err error) {
	var h hello
	first := make(chan error, 1)
	go func() { first <- next(d.In, frameHello, &h) }()
	select {
	case err := <-first:
		if err != nil {
			return "", nil, fmt.Errorf("agentbus node serve is for agentbus, over ssh: %w", err)
		}
	case <-time.After(d.Timeout):
		return "", nil, errors.New("no word from the host")
	}
	for {
		me := hello{Proto: Proto, Build: d.Build, OS: runtime.GOOS, Arch: runtime.GOARCH, Cores: d.Cores, Ready: h.Ready}
		if h.Proto == Proto && h.Probe {
			if err := probed(d, h, &me); err != nil {
				return "", nil, err
			}
		}
		if err := s.json(frameHello, me); err != nil {
			return "", nil, err
		}
		if h.Proto != Proto {
			return "", nil, fmt.Errorf("it speaks protocol %d (build %s), not %d (build %s)", Proto, d.Build, h.Proto, h.Build)
		}
		if !h.Probe {
			break
		}
		h = hello{}
		if err := next(d.In, frameHello, &h); err != nil { // the host chose another node
			return "", nil, err
		}
	}
	if err := h.check(); err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if st, err = openStore(h.Dir, d.Home, d.Data); err != nil {
		return "", nil, err
	}
	r, err := st.openRepo(ctx, h.Repo, h.Format, h.Host)
	if err != nil {
		return "", st, err
	}
	defer r.lock.Close()
	used = h.Repo
	snaps, err := r.held(ctx)
	if err != nil {
		return used, st, err
	}
	if err := s.json(frameHave, have{snaps}); err != nil {
		return used, st, err
	}
	if err := takePack(ctx, r, d.In); err != nil {
		return used, st, err
	}
	if h.Ready {
		if err := s.raw(frameReady, nil); err != nil {
			return used, st, err
		}
	}
	var a Ask
	if err := next(d.In, frameRun, &a); err != nil {
		return used, st, err
	}
	if err := a.check(); err != nil {
		return used, st, err
	}

	// From here the link's end is the run's: a server that reads its input
	// sees it, where ssh alone would leave the command going.
	sigs := make(chan os.Signal, 4)
	go func() {
		defer cancel()
		for {
			var f signalFrame
			if next(d.In, frameSignal, &f) != nil {
				return
			}
			switch sig := syscall.Signal(f.Signal); sig {
			case syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP:
				select {
				case sigs <- sig:
				default: // as the kernel: one already waits
				}
			}
		}
	}()
	e, err := r.run(ctx, d, s, h, a, sigs)
	if err != nil {
		return used, st, err
	}
	return used, st, s.json(frameExit, e)
}

// probed fills the answer to a probe.
func probed(d ServeDeps, h hello, me *hello) error {
	me.Most, me.Free = d.State(h.Slots)
	if !h.Check && h.Copies == "" {
		return nil
	}
	if h.Host != "" && !keyRE.MatchString(h.Host) {
		return errors.New("not a host's key")
	}
	st, err := openStore(h.Dir, d.Home, d.Data)
	if err != nil {
		return err
	}
	defer st.root.Close()
	if h.Check {
		r := d.Report(h.Slots)
		r.Dir, r.Free, r.Unix = st.path, freeDisk(st.path), d.Now().Unix()
		me.Report = &r
	}
	if h.Copies != "" && h.Host != "" {
		c := st.copiesOf(h.Host, h.Copies == "remove")
		me.Mine = &c
	}
	return nil
}

// takePack reads the pack's frames to the empty one. An index-pack that ends
// early leaves the rest read and thrown away, so that its words reach the
// host.
func takePack(ctx context.Context, r *repo, in io.Reader) error {
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	started := false
	finish := func(err error) error {
		pw.CloseWithError(err)
		if !started {
			return nil
		}
		return <-done
	}
	for {
		typ, b, err := frames.Read(in)
		if err == nil && typ != framePack {
			err = fmt.Errorf("a frame of type %d, not a pack's", typ)
		}
		if err != nil {
			_ = finish(err)
			return err
		}
		if len(b) == 0 {
			return finish(nil)
		}
		if !started {
			started = true
			go func() {
				err := r.receive(ctx, pr)
				pr.CloseWithError(io.ErrClosedPipe)
				done <- err
			}()
		}
		_, _ = pw.Write(b) // an error is receive's, said at the end
	}
}

// run checks the snapshot out and runs the command in it.
func (r *repo) run(ctx context.Context, d ServeDeps, s *sender, h hello, a Ask, sigs <-chan os.Signal) (exit, error) {
	if err := r.checkTree(ctx, a.Snapshot); err != nil {
		return exit{}, err
	}
	dir, lock, err := r.checkout(ctx, h.Tree, a.Snapshot)
	if err != nil {
		return exit{}, err
	}
	defer lock.Close()
	top, err := os.OpenRoot(dir)
	if err != nil {
		return exit{}, err
	}
	in, err := top.Stat(filepath.Join(".", a.Prefix))
	top.Close()
	if err != nil || !in.IsDir() {
		return exit{}, fmt.Errorf("no folder %s in the snapshot: an empty or an ignored folder is not sent", a.Prefix)
	}
	wd := filepath.Join(dir, a.Prefix)
	if err := os.Chdir(wd); err != nil {
		return exit{}, err
	}
	for k, v := range a.Env {
		os.Setenv(k, v)
	}
	os.Setenv("PWD", wd)
	os.Unsetenv("SSH_ORIGINAL_COMMAND")
	// A tool this node lacks is the node's lack, never the command's failure.
	if !strings.Contains(a.Argv[0], "/") {
		if _, err := exec.LookPath(a.Argv[0]); err != nil {
			return exit{}, fmt.Errorf("%s is not on its PATH", a.Argv[0])
		}
	}

	out, closeOut, err := pump(stream{s, frameOut})
	if err != nil {
		return exit{}, err
	}
	errw, closeErr, err := pump(stream{s, frameErr})
	if err != nil {
		closeOut()
		return exit{}, err
	}
	done := d.Run(ctx, a, RunIO{Stdout: out, Stderr: errw, Signals: sigs})
	closeOut()
	closeErr()
	if done.NotRun != "" {
		return exit{Code: done.Code, Refused: done.NotRun}, nil
	}
	return exit{Code: done.Code, Waited: done.Waited.Milliseconds(), Changed: r.changed(ctx, dir, a.Snapshot), Go: goVersion(ctx, dir, a.Argv)}, nil
}

// pump is a pipe read into w. Its close gives w all that the command wrote,
// however slow the link is, and leaves a process that outlived the command:
// it may hold the pipe, or write to it, for ever.
func pump(w io.Writer) (*os.File, func(), error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := io.Copy(w, pr)
		switch {
		case err == nil: // every writer is gone
		case errors.Is(err, os.ErrDeadlineExceeded): // the close below
			rest(w, pr)
		default: // the link is lost: the command must not block on us
			_, _ = io.Copy(io.Discard, pr)
		}
	}()
	return pw, func() {
		pw.Close()
		_ = pr.SetReadDeadline(time.Now()) // ends a read, never a write to the link
		<-done
		pr.Close()
	}, nil
}

// rest copies what the pipe holds now: at most 1 MiB, the most a pipe holds
// (pipe(7)), so that one who writes on is not followed.
func rest(w io.Writer, pr *os.File) {
	if pr.SetReadDeadline(time.Time{}) != nil {
		return
	}
	c, err := pr.SyscallConn()
	if err != nil {
		return
	}
	buf := make([]byte, 64<<10)
	for left := 1 << 20; left > 0; {
		n := 0
		_ = c.Read(func(fd uintptr) bool {
			for {
				n, err = syscall.Read(int(fd), buf) // non-blocking: the runtime polls it
				if !errors.Is(err, syscall.EINTR) {
					return true
				}
			}
		})
		if n <= 0 || err != nil {
			return
		}
		if _, err := w.Write(buf[:n]); err != nil {
			return
		}
		left -= n
	}
}

// goVersion is the Go that a Go command used there ("" for any other): asked
// after the run, which has fetched the toolchain the tree names.
func goVersion(ctx context.Context, dir string, argv []string) string {
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil && argv[0] != "go" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "go", "env", "GOVERSION")
	var out bytes.Buffer
	c.Stdout, c.WaitDelay = &out, time.Second
	if c.Run() != nil {
		return ""
	}
	return strings.TrimSpace(out.String())
}
