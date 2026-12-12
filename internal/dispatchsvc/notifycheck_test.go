package dispatchsvc

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/notify"
)

func TestNotificationsCheckReadsTheHost(t *testing.T) {
	h := newNotifyHome(t, "[notify]\non = true\ntargets = [\"phone\", \"gone\", \"bad\"]\n")
	cfg := filepath.Join(h.home, ".config", "agentbus")
	os.WriteFile(filepath.Join(cfg, "notify.toml"), []byte("[ntfy.phone]\ntopic = \"agentbus-0123456789\"\n[ntfy.bad]\ntopic = \"x\"\n"), 0o600)
	now := time.Now()
	notify.UpdateLast(notify.LastPath(h.state), func(l *notify.Last) error {
		l.Add("phone", notify.Outcome{Project: "demo", At: now.Add(-time.Minute), Err: "phone: 401 unauthorized"}, true)
		l.SetSources("demo", map[string]time.Time{"plan": now.Add(-20 * time.Minute)}, now)
		l.SetSources("other", map[string]time.Time{"asks": now.Add(-20 * time.Minute)}, now)
		return nil
	})
	got, err := notificationsCheck("demo", h.getenv, func() time.Time { return now })(context.Background())
	if err != nil || got.Status != health.Warn {
		t.Fatalf("%+v %v", got, err)
	}
	for _, s := range []string{"gone: not in notify.toml", "bad: refused", "phone: last send failed", "(401 unauthorized)", "plan since"} {
		if !strings.Contains(got.Detail, s) {
			t.Errorf("detail %q lacks %q", got.Detail, s)
		}
	}
	if strings.Contains(got.Detail, "asks") || strings.Contains(got.Detail, "agentbus-0123456789") {
		t.Errorf("detail %q: another project's source, or a topic", got.Detail)
	}
}

func TestNotificationsCheckOffIsUnknown(t *testing.T) {
	h := newNotifyHome(t, "")
	got, _ := notificationsCheck("demo", h.getenv, time.Now)(context.Background())
	if got.Status != health.Unknown {
		t.Fatalf("%+v", got)
	}
}

// notify-last-parse (spec config-closed-sets §2.1): a damaged record is
// Unknown and said (the next pass replaces it), and health never writes it.
func TestNotificationsCheckDamagedRecord(t *testing.T) {
	h := newNotifyHome(t, "[notify]\non = true\ntargets = [\"phone\"]\n")
	path := notify.LastPath(h.state)
	os.MkdirAll(h.state, 0o700)
	os.WriteFile(path, nil, 0o600)
	got, err := notificationsCheck("demo", h.getenv, time.Now)(context.Background())
	if err != nil || got.Status != health.Unknown || got.Detail != notify.DamagedText(true) {
		t.Fatalf("%+v %v", got, err)
	}
	if b, _ := os.ReadFile(path); len(b) != 0 {
		t.Fatal("health wrote the record")
	}
	if _, err := os.Stat(notify.BadPath(path)); !os.IsNotExist(err) {
		t.Fatalf("health set the record aside: %v", err)
	}
}

// A record no pass can read (an unreadable folder) stops every send: Fail
// with notify.on, Unknown with it off.
func TestNotificationsCheckUnreadableRecordFails(t *testing.T) {
	for _, on := range []bool{true, false} {
		h := newNotifyHome(t, "[notify]\non = "+map[bool]string{true: "true", false: "false"}[on]+"\ntargets = [\"phone\"]\n")
		os.MkdirAll(h.state, 0o700)
		os.WriteFile(notify.LastPath(h.state), []byte("{}"), 0o600)
		os.Chmod(h.state, 0)
		got, _ := notificationsCheck("demo", h.getenv, time.Now)(context.Background())
		os.Chmod(h.state, 0o700)
		want := health.Unknown
		if on {
			want = health.Fail
		}
		if got.Status != want || (on && !strings.Contains(got.Detail, "nothing is sent")) {
			t.Fatalf("on=%v: %+v, want %s", on, got, want)
		}
	}
}

// After a reset a target with no outcome since shows the reset line.
func TestNotificationsCheckShowsTheReset(t *testing.T) {
	h := newNotifyHome(t, "[notify]\non = true\ntargets = [\"phone\"]\n")
	path := notify.LastPath(h.state)
	os.MkdirAll(h.state, 0o700)
	os.WriteFile(path, []byte("{"), 0o600)
	if err := notify.UpdateLast(path, func(*notify.Last) error { return nil }); err != nil {
		t.Fatal(err)
	}
	got, _ := notificationsCheck("demo", h.getenv, time.Now)(context.Background())
	if got.Status != health.OK || !strings.Contains(got.Detail, "phone: record reset") {
		t.Fatalf("%+v", got)
	}
}

// foureyes F1 (spec §2.1 item 6): a damaged record the pass cannot set
// aside (a folder it may not write) stops every send: Fail with notify.on,
// never Unknown forever; Unknown with it off.
func TestNotificationsCheckDamagedUnhealableFails(t *testing.T) {
	for _, on := range []bool{true, false} {
		h := newNotifyHome(t, "[notify]\non = "+map[bool]string{true: "true", false: "false"}[on]+"\ntargets = [\"phone\"]\n")
		os.MkdirAll(h.state, 0o700)
		os.WriteFile(notify.LastPath(h.state), nil, 0o600)
		os.Chmod(h.state, 0o500)
		got, _ := notificationsCheck("demo", h.getenv, time.Now)(context.Background())
		os.Chmod(h.state, 0o700)
		want := health.Unknown
		if on {
			want = health.Fail
		}
		if got.Status != want || (on && (!strings.Contains(got.Detail, "nothing is sent") || !strings.Contains(got.Detail, "damaged"))) {
			t.Fatalf("on=%v: %+v, want %s", on, got, want)
		}
	}
}

// reviewer-codex r2: notify-last.json.bad a folder blocks the set-aside in
// a writable folder: Fail with notify.on, as UpdateLast fails every pass.
func TestNotificationsCheckBadFolderFails(t *testing.T) {
	h := newNotifyHome(t, "[notify]\non = true\ntargets = [\"phone\"]\n")
	path := notify.LastPath(h.state)
	os.MkdirAll(notify.BadPath(path), 0o700)
	os.WriteFile(path, nil, 0o600)
	got, _ := notificationsCheck("demo", h.getenv, time.Now)(context.Background())
	if got.Status != health.Fail || !strings.Contains(got.Detail, "nothing is sent") || !strings.Contains(got.Detail, ".bad") {
		t.Fatalf("%+v", got)
	}
	if err := notify.UpdateLast(path, func(*notify.Last) error { return nil }); err == nil {
		t.Fatal("the pass healed it: the check's Fail would be wrong")
	}
}
