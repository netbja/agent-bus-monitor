package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/notify"
)

// notifyWorld is a home with config.toml, notify.toml and a state folder,
// and a loopback ntfy server: no test reaches a real host.
type notifyWorld struct {
	home, cfg, state string
	srv              *httptest.Server
	mu               sync.Mutex
	got              []string // the titles the server received
	status           int
	desktop          [][3]string
}

func newNotifyWorld(t *testing.T) *notifyWorld {
	t.Helper()
	w := &notifyWorld{home: t.TempDir(), status: 200}
	w.cfg = filepath.Join(w.home, ".config", "agentbus")
	w.state = filepath.Join(w.home, ".local", "state")
	if err := os.MkdirAll(w.cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	w.srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.mu.Lock()
		w.got = append(w.got, r.Header.Get("Title"))
		status := w.status
		w.mu.Unlock()
		rw.WriteHeader(status)
	}))
	t.Cleanup(w.srv.Close)
	return w
}

func (w *notifyWorld) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(w.cfg, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// notifyToml has a self-hosted ntfy target on the loopback server, a
// desktop target and a Discord one (never reached by these tests).
func (w *notifyWorld) notifyToml() string {
	return `[ntfy.phone]
topic = "agentbus-secret-topic"
server = "` + w.srv.URL + `"
insecure = true
self_hosted = true
token = "tk_never_shown"

[desktop.here]

[discord.team]
webhook = "https://discord.com/api/webhooks/1/hook-secret"
`
}

func (w *notifyWorld) deps() notificationsDeps {
	env := map[string]string{"HOME": w.home, "XDG_STATE_HOME": w.state}
	return notificationsDeps{
		Getenv:   func(k string) string { return env[k] },
		Now:      func() time.Time { return time.Date(2026, 11, 3, 14, 2, 0, 0, time.Local) },
		Hostname: func() (string, error) { return "box", nil },
		Desktop: func(_ context.Context, title, body, urgency string) error {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.desktop = append(w.desktop, [3]string{title, body, urgency})
			return nil
		},
	}
}

func (w *notifyWorld) run(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var out, errw bytes.Buffer
	code := runNotifications(context.Background(), args, w.deps(), &out, &errw)
	return out.String(), errw.String(), code
}

func noLeak(t *testing.T, s string) {
	t.Helper()
	for _, leak := range []string{"agentbus-secret-topic", "tk_never_shown", "hook-secret", "127.0.0.1", "http://", "https://"} {
		if strings.Contains(s, leak) {
			t.Fatalf("output leaks %q:\n%s", leak, s)
		}
	}
}

func TestNotificationsTestSendsAndRecords(t *testing.T) {
	w := newNotifyWorld(t)
	w.write(t, "notify.toml", w.notifyToml())
	out, errw, code := w.run(t, "test", "phone")
	if code != 0 || !strings.Contains(out, "phone: ok") {
		t.Fatalf("exit %d\n%s%s", code, out, errw)
	}
	noLeak(t, out+errw)
	if len(w.got) != 1 || w.got[0] != "agentbus: a test message from box" {
		t.Fatalf("server got %q", w.got)
	}
	l, err := notify.ReadLast(notify.LastPath(filepath.Join(w.state, "agentbus")))
	if err != nil {
		t.Fatal(err)
	}
	o, ok := l.Latest("phone")
	if !ok || !o.OK || !o.Test || o.Project != "" {
		t.Fatalf("recorded %+v %v", o, ok)
	}
	if l.SentInHour("phone", time.Date(2026, 11, 3, 14, 3, 0, 0, time.Local)) != 0 {
		t.Fatal("a test send is not counted in the hour's limit")
	}
}

func TestNotificationsTestFailureSaysTheShortError(t *testing.T) {
	w := newNotifyWorld(t)
	w.status = 401
	w.write(t, "notify.toml", w.notifyToml())
	out, errw, code := w.run(t, "test", "phone")
	if code != 1 || !strings.Contains(out, "phone: 401 unauthorized") {
		t.Fatalf("exit %d\n%s%s", code, out, errw)
	}
	noLeak(t, out+errw)
	l, _ := notify.ReadLast(notify.LastPath(filepath.Join(w.state, "agentbus")))
	if o, _ := l.Latest("phone"); o.OK || o.Err != "phone: 401 unauthorized" {
		t.Fatalf("recorded %+v", o)
	}
}

func TestNotificationsTestEveryListedTarget(t *testing.T) {
	w := newNotifyWorld(t)
	w.write(t, "notify.toml", w.notifyToml())
	w.write(t, "config.toml", "[notify]\ntargets = [\"phone\", \"here\"]\n")
	out, errw, code := w.run(t, "test")
	if code != 0 || !strings.Contains(out, "phone: ok") || !strings.Contains(out, "here: ok") || strings.Contains(out, "team") {
		t.Fatalf("exit %d\n%s%s", code, out, errw)
	}
	if len(w.got) != 1 || len(w.desktop) != 1 || w.desktop[0][0] != "agentbus: a test message from box" {
		t.Fatalf("ntfy %q desktop %q", w.got, w.desktop)
	}
}

func TestNotificationsTestWithNoTargetListed(t *testing.T) {
	w := newNotifyWorld(t)
	w.write(t, "notify.toml", w.notifyToml())
	_, errw, code := w.run(t, "test")
	if code != 1 || !strings.Contains(errw, "notify.targets") {
		t.Fatalf("exit %d %q", code, errw)
	}
}

func TestNotificationsTestUnknownTarget(t *testing.T) {
	w := newNotifyWorld(t)
	w.write(t, "notify.toml", w.notifyToml())
	_, errw, code := w.run(t, "test", "nope")
	if code != 1 || !strings.Contains(errw, "nope") {
		t.Fatalf("exit %d %q", code, errw)
	}
}

func TestNotificationsTestRefusedFile(t *testing.T) {
	w := newNotifyWorld(t)
	w.write(t, "notify.toml", w.notifyToml())
	os.Chmod(filepath.Join(w.cfg, "notify.toml"), 0o644)
	_, errw, code := w.run(t, "test", "phone")
	if code != 1 || !strings.Contains(errw, "chmod 600") || len(w.got) != 0 {
		t.Fatalf("exit %d %q, sent %d", code, errw, len(w.got))
	}
	noLeak(t, errw)
}

func TestNotificationsStatus(t *testing.T) {
	w := newNotifyWorld(t)
	w.write(t, "notify.toml", w.notifyToml()+"\n[ntfy.bad]\ntopic = \"short\"\n")
	w.write(t, "config.toml", "[notify]\non = true\ntargets = [\"phone\", \"gone\"]\n")
	if _, _, code := w.run(t, "test", "phone"); code != 0 {
		t.Fatal("test send")
	}
	out, errw, code := w.run(t, "status")
	if code != 0 {
		t.Fatalf("exit %d %s", code, errw)
	}
	noLeak(t, out+errw)
	for _, want := range []string{
		"notifications: on",
		"phone", "ntfy, self-hosted", "listed", "last sent", "ok (test)",
		"here", "desktop", "not listed",
		"team", "discord",
		"gone", "listed in notify.targets but not in notify.toml",
		"ntfy.bad.topic",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "short") {
		t.Errorf("status echoes a value:\n%s", out)
	}
}

func TestNotificationsStatusOffAndMissing(t *testing.T) {
	w := newNotifyWorld(t)
	out, _, code := w.run(t, "status")
	if code != 0 || !strings.Contains(out, "notifications: off") || !strings.Contains(out, "notify.toml: none") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestNotificationsUsage(t *testing.T) {
	w := newNotifyWorld(t)
	for _, args := range [][]string{nil, {"bogus"}, {"status", "x"}, {"test", "a", "b"}} {
		if _, _, code := w.run(t, args...); code != 1 { // nothing ran; 2 means written, test failed (§6)
			t.Errorf("%q: exit %d", args, code)
		}
	}
}

// notifications test is the person's act (foureyes, master): an agent caller,
// AGENT_BUS_AGENT set, is refused by the command itself whatever the spelling
// of its command line, and nothing is sent.
func TestNotificationsTestRefusesAnAgent(t *testing.T) {
	w := newNotifyWorld(t)
	w.write(t, "notify.toml", w.notifyToml())
	d := w.deps()
	get := d.Getenv
	d.Getenv = func(k string) string {
		if k == "AGENT_BUS_AGENT" {
			return "coder"
		}
		return get(k)
	}
	var out, errw bytes.Buffer
	code := runNotifications(context.Background(), []string{"test", "phone"}, d, &out, &errw)
	if code != 1 || !strings.Contains(errw.String(), "the person's") || len(w.got) != 0 {
		t.Fatalf("exit %d %q, sent %d", code, errw.String(), len(w.got))
	}
	// status only reads: an agent may run it.
	out.Reset()
	if code := runNotifications(context.Background(), []string{"status"}, d, &out, &errw); code != 0 {
		t.Fatalf("status exit %d", code)
	}
}

// reviewer-codex, master: env -u AGENT_BUS_AGENT is no way out. A caller
// whose process descends from a registered agent's verified pid is refused;
// a check that cannot be made refuses too; the person's shell is allowed.
func TestNotificationsTestRefusesAnAgentsChild(t *testing.T) {
	for name, c := range map[string]struct {
		caller string
		err    error
		code   int
	}{
		"agent's child": {caller: "coder", code: 1},
		"unchecked":     {err: errors.New("dial unix: no such file"), code: 1},
		"no /proc":      {err: errNoAncestry, code: 0}, // off Linux: the env rule alone
		"person":        {code: 0},
	} {
		w := newNotifyWorld(t)
		w.write(t, "notify.toml", w.notifyToml())
		d := w.deps()
		d.AgentCaller = func(context.Context) (string, error) { return c.caller, c.err }
		var out, errw bytes.Buffer
		code := runNotifications(context.Background(), []string{"test", "phone"}, d, &out, &errw)
		if code != c.code || (c.code == 1 && len(w.got) != 0) || (c.code == 0 && len(w.got) != 1) {
			t.Errorf("%s: exit %d %q, sent %d", name, code, errw.String(), len(w.got))
		}
	}
}

// The real check: this test process is the child of a process registered
// as an agent with its verified pid and start, so it is refused; with that
// registration gone it is the person's.
func TestAgentAncestorFindsARegisteredParent(t *testing.T) {
	b := bustest.Leased(t)
	ctx := context.Background()
	ppid := os.Getppid()
	start, err := dispatch.ProcStart(ppid)
	if err != nil {
		t.Skip("no /proc: ancestry is Linux only")
	}
	if got, err := agentAncestor(ctx); err != nil || got != "" {
		t.Fatalf("before any registration: %q %v", got, err)
	}
	if _, err := b.Status(ctx, "coder", "working", "x", bus.AgentIdent{PID: ppid, PIDStart: start}); err != nil {
		t.Fatal(err)
	}
	if got, err := agentAncestor(ctx); err != nil || got != b.Project()+"/coder" {
		t.Fatalf("an agent's child: %q %v", got, err)
	}
	if _, err := b.Status(ctx, "coder", "working", "x", bus.AgentIdent{PID: ppid, PIDStart: start + 1}); err != nil {
		t.Fatal(err)
	}
	if got, err := agentAncestor(ctx); err != nil || got != "" { // another start: a recycled pid is not the agent
		t.Fatalf("another start matched: %q %v", got, err)
	}
}

// master: with the broker unreadable on Linux the test is refused, and the
// message says why (the agent check reads the broker's agents) and how to fix
// it; status needs no broker.
func TestNotificationsTestSaysTheBrokerIsNeeded(t *testing.T) {
	w := newNotifyWorld(t)
	w.write(t, "notify.toml", w.notifyToml())
	d := w.deps()
	d.AgentCaller = func(context.Context) (string, error) { return "", errors.New("dial: refused") }
	var out, errw bytes.Buffer
	if code := runNotifications(context.Background(), []string{"test", "phone"}, d, &out, &errw); code != 1 || len(w.got) != 0 {
		t.Fatalf("exit %d, sent %d", code, len(w.got))
	}
	for _, s := range []string{"needs the broker", "dial: refused", "docker compose up -d", "REDIS_URL"} {
		if !strings.Contains(errw.String(), s) {
			t.Errorf("message %q lacks %q", errw.String(), s)
		}
	}
	errw.Reset()
	if code := runNotifications(context.Background(), []string{"status"}, d, &out, &errw); code != 0 {
		t.Fatalf("status needs the broker: %d %q", code, errw.String())
	}
}

// notify-last-parse: the person's test reached their phone, then printed "the
// outcome was not recorded: notify-last.json does not parse" (the file was
// empty). The test now sets the bad record aside and records its outcome.
func TestNotificationsTestRecordsOverACorruptRecord(t *testing.T) {
	w := newNotifyWorld(t)
	w.write(t, "notify.toml", w.notifyToml())
	path := notify.LastPath(filepath.Join(w.state, "agentbus"))
	os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out, errw, code := w.run(t, "test", "phone")
	if code != 0 || strings.Contains(errw, "not recorded") {
		t.Fatalf("exit %d\n%s%s", code, out, errw)
	}
	l, err := notify.ReadLast(path)
	if o, ok := l.Latest("phone"); err != nil || !ok || !o.OK || !o.Test {
		t.Fatalf("recorded %+v %v %v", o, ok, err)
	}
	if _, err := os.Stat(notify.BadPath(path)); err != nil {
		t.Fatalf("not set aside: %v", err)
	}
}

// A record status cannot read is unknown, never "never sent".
func TestNotificationsStatusUnreadableRecordIsUnknown(t *testing.T) {
	w := newNotifyWorld(t)
	w.write(t, "notify.toml", w.notifyToml())
	w.write(t, "config.toml", "[notify]\non = true\ntargets = [\"phone\"]\n")
	path := notify.LastPath(filepath.Join(w.state, "agentbus"))
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, nil, 0o600)
	out, errw, code := w.run(t, "status")
	if code != 0 || strings.Contains(out, "never sent") || !strings.Contains(out, "last send unknown") || !strings.Contains(errw, notify.DamagedText(true)) {
		t.Fatalf("exit %d\n%s%s", code, out, errw)
	}
	// notify-last-parse: once healed, the target shows the reset until its
	// next outcome.
	if err := notify.UpdateLast(path, func(*notify.Last) error { return nil }); err != nil {
		t.Fatal(err)
	}
	out, errw, _ = w.run(t, "status")
	if !strings.Contains(out, "record reset") || strings.Contains(out, "never sent") || errw != "" {
		t.Fatalf("after the heal:\n%s%s", out, errw)
	}
}
