package service

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBrokerProjects(t *testing.T) {
	p := holderPaths(t)
	if got, err := p.BrokerProjects(); err != nil || got != nil {
		t.Fatalf("no directory: %v %v", got, err)
	}
	if err := os.MkdirAll(filepath.Join(p.BrokerDir(), "dir.db"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"demo.db", "demo.db-wal", "demo.db-shm", "broker.lock", "other.db", "old.db.replaced", "demo (copy).db", ".db"} {
		if err := os.WriteFile(filepath.Join(p.BrokerDir(), n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := p.BrokerProjects(); err != nil || !slices.Equal(got, []string{"demo", "other"}) {
		t.Fatalf("%v %v", got, err)
	}
}

func TestSystemdBroker(t *testing.T) {
	p := holderPaths(t)
	f := &fakeRun{}
	m := Systemd{Run: f.run, Paths: p}
	if err := m.StopBroker(); err != nil || len(f.calls) != 0 {
		t.Errorf("stopping none: %v %v", err, f.calls)
	}
	s := BrokerSpec{Exe: "/bin/100%/agentbus", Paths: p}
	if err := m.StartBroker(s); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(p.ConfigHome, "systemd", "user", "agentbus-broker.service")
	b, err := os.ReadFile(unit)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`ExecStart="/bin/100%%/agentbus" "broker" "run" "--dir" "` + p.BrokerDir() + `"` + "\n",
		"Restart=on-failure\n", "TimeoutStopSec=60\n", "StartLimitBurst=5\n", "[Install]\nWantedBy=default.target\n",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("the unit lacks %q:\n%s", want, b)
		}
	}
	want := []string{"--user daemon-reload", "--user enable " + BrokerUnitName, "--user reset-failed " + BrokerUnitName, "--user start " + BrokerUnitName}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls %q, want %q", f.calls, want)
	}
	f.calls = nil
	if err := m.StartBroker(s); err != nil || slices.Contains(f.calls, "--user daemon-reload") {
		t.Errorf("an unchanged unit: %v %v", err, f.calls)
	}
	if units, _ := m.List(); len(units) != 0 {
		t.Errorf("listed as a project's service: %v", units)
	}
	if hs, err := m.HolderUnitsStrict(""); err != nil || len(hs) != 0 {
		t.Errorf("seen as a holder: %v %v", hs, err)
	}
	// One that does not stop keeps its unit.
	f.fails = map[string]bool{"--user stop " + BrokerUnitName: true}
	if err := m.RemoveBroker(); err == nil {
		t.Error("removed while it runs")
	}
	if _, err := os.Stat(unit); err != nil {
		t.Error(err)
	}
	f.fails, f.calls = nil, nil
	if err := m.RemoveBroker(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unit); !os.IsNotExist(err) {
		t.Errorf("the unit is left: %v", err)
	}
	if !slices.Contains(f.calls, "--user disable "+BrokerUnitName) {
		t.Errorf("still enabled at login: %v", f.calls)
	}
	if err := m.RemoveBroker(); err != nil {
		t.Errorf("a missing one: %v", err)
	}
}

func TestLaunchdBroker(t *testing.T) {
	p := holderPaths(t)
	f := &fakeRun{fails: map[string]bool{"print gui/501/" + BrokerLabel: true}} // not loaded
	m := Launchd{Run: f.run, Paths: p, UID: 501}
	s := BrokerSpec{Exe: "/bin/a&b/agentbus", Paths: p}
	if err := m.StartBroker(s); err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(p.Home, "Library", "LaunchAgents", "dev.agentbus.broker.plist") // loaded at login
	b, err := os.ReadFile(plist)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<string>/bin/a&amp;b/agentbus</string><string>broker</string><string>run</string><string>--dir</string><string>" + p.BrokerDir() + "</string>",
		"<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>", "<key>RunAtLoad</key><true/>",
		"<key>StandardErrorPath</key><string>" + p.BrokerLog() + "</string>",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("the plist lacks %q:\n%s", want, b)
		}
	}
	if !slices.Contains(f.calls, "bootstrap gui/501 "+plist) {
		t.Errorf("calls %v", f.calls)
	}
	if units, _ := m.List(); len(units) != 0 {
		t.Errorf("listed as a project's service: %v", units)
	}
	if err := m.RemoveBroker(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plist); !os.IsNotExist(err) {
		t.Errorf("the plist is left: %v", err)
	}
	// Another program's file of that name is neither replaced nor removed.
	if err := os.WriteFile(plist, []byte("<plist/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if m.StartBroker(s) == nil || m.RemoveBroker() == nil {
		t.Error("a file that is not ours was taken")
	}
	if b, _ := os.ReadFile(plist); string(b) != "<plist/>" {
		t.Errorf("it holds %q", b)
	}
}

// fakeJob is launchd with the broker's job, which stays loaded for some prints
// after its bootout.
type fakeJob struct {
	loaded, running bool
	ending          int // prints left before it is gone, after a bootout
	calls           []string
}

func (f *fakeJob) run(args ...string) ([]byte, error) {
	if args[0] != "print" {
		f.calls = append(f.calls, args[0])
	}
	switch args[0] {
	case "print":
		if f.ending > 0 {
			if f.ending--; f.ending == 0 {
				f.loaded = false
			}
		}
		if !f.loaded {
			return nil, os.ErrNotExist
		}
		if f.running {
			return []byte("state = running\npid = 7\n"), nil
		}
		return []byte("state = not running\n"), nil
	case "bootout":
		f.ending = 4
	case "bootstrap":
		f.loaded, f.running = true, true
	}
	return nil, nil
}

func TestLaunchdBrokerStartAndStop(t *testing.T) {
	p := holderPaths(t)
	f := &fakeJob{}
	m := Launchd{Run: f.run, Paths: p, UID: 501}
	s := BrokerSpec{Exe: "/old/agentbus", Paths: p}
	step := func(name string, err error, want ...string) {
		t.Helper()
		if err != nil || !slices.Equal(f.calls, want) {
			t.Errorf("%s: %v, calls %v, want %v", name, err, f.calls, want)
		}
		f.calls = nil
	}
	step("start", m.StartBroker(s), "bootstrap")
	s.Exe = "/new/agentbus"
	step("one that runs is left as it is", m.StartBroker(s))
	step("stop", m.StopBroker(), "bootout")
	if f.loaded {
		t.Error("stop returned while the job was still ending")
	}
	step("start again", m.StartBroker(s), "bootstrap")
	f.running, s.Exe = false, "/newer/agentbus"
	step("loaded from another plist", m.StartBroker(s), "bootout", "bootstrap")
	f.running = false
	step("loaded from this one", m.StartBroker(s), "kickstart")

	defer func(d time.Duration) { brokerUnloadIn = d }(brokerUnloadIn)
	brokerUnloadIn = time.Millisecond
	f.ending = 0
	stuck := Launchd{Paths: p, UID: 501, Run: func(args ...string) ([]byte, error) { return nil, nil }}
	if err := stuck.StopBroker(); err == nil {
		t.Error("a job that stays loaded is said stopped")
	}
}
