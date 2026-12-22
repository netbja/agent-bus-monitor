package holder

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// dev-review D.6, the strict look: every holder socket of the project is
// judged. Refused or absent is no holder; anything else that gives no answer
// is unknown and named, never "no terminal".

func lookHost(t *testing.T, build string, getenv func(string) string) *Host {
	t.Helper()
	h, err := NewHost("demo", build, getenv)
	if err != nil {
		t.Fatal(err)
	}
	h.lookWait = 400 * time.Millisecond
	return h
}

// sockOf is build's socket path in rundir's project directory.
func sockOf(t *testing.T, build string, getenv func(string) string) string {
	t.Helper()
	p, err := SocketPath(getenv, "demo", service.BuildKey(build))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func keyOf(sock string) string { return strings.TrimSuffix(sock, ".sock") + ".key" }

// listenAt is a listener at path whose file stays after its close; serve
// takes each connection (nil: accepted by the kernel, never answered).
func listenAt(t *testing.T, path string, serve func(net.Conn)) *net.UnixListener {
	t.Helper()
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	t.Cleanup(func() { ln.Close() })
	if serve != nil {
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go serve(c)
			}
		}()
	}
	return ln
}

func mustLook(t *testing.T, h *Host) termhost.Look {
	t.Helper()
	l, err := h.Look(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestLookSeesEveryBuild(t *testing.T) {
	ctx := context.Background()
	rundir, getenv := shortRundir(t)
	serveIn(t, rundir, "old", testRoles(t))
	serveIn(t, rundir, "new", testRoles(t))
	old, h := lookHost(t, "old", getenv), lookHost(t, "new", getenv)
	h.lookWait = 5 * time.Second
	a, err := old.Start(ctx, termhost.Spec{Project: "demo", Name: "talker"})
	if err != nil {
		t.Fatal(err)
	}
	l := mustLook(t, h)
	if live, ok := l.Live("talker"); !ok || live.ID != a.ID || l.Answered != 2 || l.Unknown() != nil {
		t.Fatalf("look %+v", l)
	}
	// Live on the old build: the new one's holder alone would let it start.
	if _, err := termhost.StartSole(ctx, h, termhost.Spec{Project: "demo", Name: "talker"}); !errors.Is(err, termhost.ErrRoleLive) {
		t.Fatalf("a second copy on another build: %v", err)
	}
	if n := len(mustLook(t, h).Terms); n != 1 {
		t.Fatalf("%d terminals", n)
	}
}

// No directory, and the files a dead holder leaves (its key file there or
// gone, a legacy name): no holder, nothing unknown.
func TestLookDeadHolders(t *testing.T) {
	_, getenv := shortRundir(t)
	h := lookHost(t, "new", getenv)
	if l := mustLook(t, h); l.Answered != 0 || len(l.Terms) != 0 || l.Unknown() != nil {
		t.Fatalf("no holder ever: %+v", l)
	}
	keyed := sockOf(t, "dead", getenv)
	if err := WriteKeyFile(keyOf(keyed), service.BuildKey("dead")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(keyed)
	for _, p := range []string{keyed, sockOf(t, "dead-keyless", getenv), filepath.Join(dir, legacySocketName(service.BuildKey("older")))} {
		listenAt(t, p, nil).Close()
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("the leftover is gone: %v", err)
		}
	}
	if l := mustLook(t, h); l.Answered != 0 || l.Unknown() != nil {
		t.Fatalf("a dead holder's files: %+v", l)
	}
	// A holder that ended between the listing and the look took its file along.
	for _, f := range []socketFile{{path: filepath.Join(dir, "h-gone.sock"), key: service.BuildKey("gone")}, {path: filepath.Join(dir, "h-gone.sock")}} {
		if _, answered, why := h.lookAt(context.Background(), f); answered || why != "" {
			t.Fatalf("a file gone since the listing: %v %q", answered, why)
		}
	}
}

// One path into "unknown" each: hung, hung under a legacy name, closing at
// once, refusing the protocol, a socket no key names.
func TestLookSilentHolders(t *testing.T) {
	bye := func(c net.Conn) { c.Close() }
	refuse := func(c net.Conn) {
		_, _, _ = ReadFrame(c)
		_ = WriteFrame(c, FrameControl, errReply(CodeBadFrame, "protocol 1 is not served").encode())
	}
	noList := func(c net.Conn) {
		_, _, _ = ReadFrame(c)
		w, _ := EncodeControl(Welcome{Proto: Proto, Build: "b"})
		_ = WriteFrame(c, FrameControl, w)
		_, _, _ = ReadFrame(c)
		_ = WriteFrame(c, FrameControl, errReply(CodeFailed, "no list").encode())
	}
	key := service.BuildKey("b")
	for _, c := range []struct {
		name, key string // key: what the key file holds, "" none
		legacy    bool
		serve     func(net.Conn)
		wantKey   string
	}{
		{"hung", key, false, nil, key},
		{"hung, a legacy name", "", true, nil, key},
		{"it closes at once", key, false, bye, key},
		{"it refuses the protocol", key, false, refuse, key},
		{"its list fails", key, false, noList, key},
		{"no key file", "", false, nil, ""},
		{"a key file of another build", service.BuildKey("other"), false, nil, ""},
		{"a key file that is no key", "../x\n", false, nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, getenv := shortRundir(t)
			h := lookHost(t, "new", getenv)
			sock := sockOf(t, "b", getenv)
			if c.legacy {
				sock = filepath.Join(filepath.Dir(sock), legacySocketName(key))
			}
			if c.key != "" {
				if err := os.WriteFile(keyOf(sock), []byte(c.key), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			listenAt(t, sock, c.serve)
			from := time.Now()
			l := mustLook(t, h)
			if took := time.Since(from); took > 5*time.Second {
				t.Errorf("the look took %v", took)
			}
			if len(l.Silent) != 1 || l.Silent[0].Socket != sock || l.Silent[0].Key != c.wantKey || l.Silent[0].Why == "" || l.Answered != 0 {
				t.Fatalf("look %+v, want %s silent (key %q)", l, sock, c.wantKey)
			}
			if err := l.Unknown(); !errors.Is(err, termhost.ErrHoldersUnknown) || !strings.Contains(err.Error(), sock) {
				t.Fatalf("unknown: %v", err)
			}
		})
	}
}

// Security N1 (1797953980956-0): a live holder whose .key file is gone still
// hosts its role. The lister that skips it must never make the look say
// "none".
func TestLookKeylessLiveHolder(t *testing.T) {
	ctx := context.Background()
	rundir, getenv := shortRundir(t)
	serveIn(t, rundir, "old", testRoles(t))
	serveIn(t, rundir, "new", testRoles(t))
	old, h := lookHost(t, "old", getenv), lookHost(t, "new", getenv)
	h.lookWait = 5 * time.Second
	if _, err := old.Start(ctx, termhost.Spec{Project: "demo", Name: "talker"}); err != nil {
		t.Fatal(err)
	}
	sock := sockOf(t, "old", getenv)
	if err := os.Remove(keyOf(sock)); err != nil {
		t.Fatal(err)
	}
	_, err := termhost.StartSole(ctx, h, termhost.Spec{Project: "demo", Name: "talker"})
	if !errors.Is(err, termhost.ErrHoldersUnknown) || !strings.Contains(err.Error(), sock) {
		t.Fatalf("started beside a live copy, or refused without its path: %v", err)
	}
	if files, err := h.SocketFiles(); err != nil || len(files) != 2 {
		t.Fatalf("the drain's inventory misses the keyless socket: %v %v", files, err)
	}
}

// A caller's own end of time is an error, never an empty look.
func TestLookCancelled(t *testing.T) {
	rundir, getenv := shortRundir(t)
	serveIn(t, rundir, "new", testRoles(t))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if l, err := lookHost(t, "new", getenv).Look(ctx); err == nil {
		t.Fatalf("a cancelled look answered %+v", l)
	}
}

// A socket names its build key only one way: a key, asked of the service
// manager's units, is tried against it (a socket whose key file is gone).
func TestSocketIsOf(t *testing.T) {
	const key, other = "v1.2.3.0123456789", "v1.2.4.0123456789"
	for path, want := range map[string]bool{
		"/run/p/" + socketName(key): true, "/run/p/" + legacySocketName(key): true,
		"/run/p/" + socketName(other): false, "/run/p/h-.sock": false, "": false,
	} {
		if got := SocketIsOf(path, key); got != want {
			t.Errorf("%q: %v", path, got)
		}
	}
	if SocketIsOf("/run/p/"+socketName(""), "") {
		t.Error("no key names a socket")
	}
}
