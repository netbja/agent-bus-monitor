package service

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/cgroot"
)

func holderPaths(t *testing.T) Paths {
	t.Helper()
	root := t.TempDir()
	return Paths{Home: root, ConfigHome: filepath.Join(root, "cfg"), StateHome: filepath.Join(root, "state"), DataHome: filepath.Join(root, "data")}
}

// fakeExe is a binary to copy.
func fakeExe(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "agentbus")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// One unit per (project, build), its own binary copy, the restart policy
// and the recorded values (spec 4.4a).
func TestSystemdHolderUnit(t *testing.T) {
	p := holderPaths(t)
	f := &fakeRun{}
	m := Systemd{Run: f.run, Paths: p}
	raw := "v1.2.3+abc+dirty"
	key := BuildKey(raw)
	bin, err := InstallHolderBinary(p, raw, fakeExe(t, "A"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(p.DataHome, "agentbus", "holder", key, "agentbus"); bin != want {
		t.Fatalf("binary at %s, want %s", bin, want)
	}
	for _, path := range []string{bin, filepath.Dir(bin)} {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o700 {
			t.Fatalf("%s: %v %v", path, st.Mode(), err)
		}
	}
	env, work := filepath.Join(p.ConfigHome, "agentbus", "demo.env"), "/work/100% demo"
	if _, err := m.InstallHolder(HolderSpec{Project: "demo", Raw: raw, Paths: p, EnvFile: env, WorkDir: work}); err != nil {
		t.Fatal(err)
	}
	name := HolderUnitName("demo", key)
	if name != "agentbus-holder.demo."+key+".service" {
		t.Fatalf("unit name %s", name)
	}
	b, err := os.ReadFile(filepath.Join(p.ConfigHome, "systemd", "user", name))
	if err != nil {
		t.Fatal(err)
	}
	u := string(b)
	for _, want := range []string{
		"X-Agentbus-Project=demo\n", "X-Agentbus-Build=" + key + "\n", "X-Agentbus-Build-Raw=" + raw + "\n",
		"StartLimitIntervalSec=300\n", "StartLimitBurst=5\n",
		`ExecStart="` + bin + `" "--project" "demo" "holder" "--env" "` + env + `"` + "\n",
		"WorkingDirectory=/work/100%% demo\n",
		"Restart=on-failure\n", "RestartSec=2\n", "KillMode=control-group\n",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("unit lacks %q:\n%s", want, u)
		}
	}
	if !f.saw("--user daemon-reload") {
		t.Fatal("no daemon-reload")
	}
	units, err := m.HolderUnits("demo")
	if err != nil || len(units) != 1 || units[0] != (HolderUnit{Project: "demo", Key: key, Raw: raw}) {
		t.Fatalf("units %+v %v", units, err)
	}
	if units, _ := m.List(); len(units) != 0 {
		t.Fatalf("a holder unit listed as a service kind: %+v", units)
	}
}

// Cap A on agentbus.slice (agent-resource-limits §3, §12.3; the person's
// Q1): the slice holds every holder unit and every agent's scope, so its
// memory is capped by the limits given, each line left out when its limit
// is "" (the key's "off"). A percentage is written as is: systemd reads no
// specifier in a memory limit, and "70%%" is refused as invalid.
func TestSystemdSliceMemoryCap(t *testing.T) {
	p := holderPaths(t)
	raw := "v1.2.3"
	if _, err := InstallHolderBinary(p, raw, fakeExe(t, "A")); err != nil {
		t.Fatal(err)
	}
	spec := func(l HolderLimits) HolderSpec {
		return HolderSpec{Project: "demo", Raw: raw, Paths: p, EnvFile: "/cfg/demo.env", WorkDir: "/work", Limits: l}
	}
	for _, c := range []struct {
		limits    HolderLimits
		want, not []string
	}{
		{HolderLimits{MemoryMax: "70%", MemoryHigh: "60%", SwapMax: "4G"},
			[]string{"[Slice]\nCPUWeight=30\nMemoryHigh=60%\nMemoryMax=70%\nMemorySwapMax=4G\n"}, []string{"%%"}},
		{HolderLimits{MemoryMax: "16G", SwapMax: "512M"},
			[]string{"[Slice]\nCPUWeight=30\nMemoryMax=16G\nMemorySwapMax=512M\n"}, []string{"MemoryHigh="}},
		{HolderLimits{},
			[]string{"[Slice]\nCPUWeight=30\n"}, []string{"MemoryMax=", "MemoryHigh=", "MemorySwapMax="}},
	} {
		f := &fakeRun{}
		m := Systemd{Run: f.run, Paths: p}
		if _, err := m.InstallHolder(spec(c.limits)); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(p.ConfigHome, "systemd", "user", "agentbus.slice"))
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range c.want {
			if !strings.Contains(string(b), w) {
				t.Errorf("%+v: slice lacks %q:\n%s", c.limits, w, b)
			}
		}
		for _, n := range c.not {
			if strings.Contains(string(b), n) {
				t.Errorf("%+v: slice has %q:\n%s", c.limits, n, b)
			}
		}
		// The holder unit carries none of cap A (§12.3, foureyes r2: a cap on
		// the unit would also hit the agents in it).
		u := systemdHolderUnit(spec(c.limits))
		for _, n := range []string{"MemoryMax=", "MemoryHigh=", "MemorySwapMax="} {
			if strings.Contains(u, n) {
				t.Errorf("%+v: holder unit has %q:\n%s", c.limits, n, u)
			}
		}
	}
	// A limit is one systemd value: a line break or a space in it would add a
	// directive of its own, so InstallHolder refuses it.
	m := Systemd{Run: (&fakeRun{}).run, Paths: p}
	for _, bad := range []HolderLimits{{MemoryMax: "4G\nExecStartPre=/bin/sh"}, {MemoryHigh: "1 G"}, {SwapMax: "4G\r"}, {MemoryMax: "4\tG"}} {
		if _, err := m.InstallHolder(spec(bad)); err == nil || !strings.Contains(err.Error(), "memory limit") {
			t.Errorf("%+v installed: %v", bad, err)
		}
	}
}

// A limit changed alone rewrites the slice, not the unit, and reloads:
// systemd applies a slice's memory limits at the reload, live (§3).
func TestSystemdSliceChangeReloads(t *testing.T) {
	p := holderPaths(t)
	raw := "v1.2.3"
	if _, err := InstallHolderBinary(p, raw, fakeExe(t, "A")); err != nil {
		t.Fatal(err)
	}
	spec := HolderSpec{Project: "demo", Raw: raw, Paths: p, EnvFile: "/cfg/demo.env", WorkDir: "/work", Limits: HolderLimits{MemoryMax: "70%"}}
	m := Systemd{Run: (&fakeRun{}).run, Paths: p}
	if _, err := m.InstallHolder(spec); err != nil {
		t.Fatal(err)
	}
	f := &fakeRun{answers: map[string]string{"--user is-active": "active\n"}}
	m.Run = f.run
	if changed, err := m.InstallHolder(spec); err != nil || changed || f.saw("--user daemon-reload") {
		t.Fatalf("same text: changed %v, %v, calls %q", changed, err, f.calls)
	}
	spec.Limits.MemoryMax = "50%"
	changed, err := m.InstallHolder(spec)
	if err != nil || !changed || !f.saw("--user daemon-reload") {
		t.Fatalf("a new limit: changed %v, %v, calls %q", changed, err, f.calls)
	}
	if b, _ := os.ReadFile(filepath.Join(p.ConfigHome, "systemd", "user", "agentbus.slice")); !strings.Contains(string(b), "MemoryMax=50%\n") {
		t.Fatalf("slice:\n%s", b)
	}
}

// The delegated holder (§12.6): the unit sits in agentbus.slice, delegates
// its cgroup (Delegate=yes) and says so to the holder (cgroot.DelegatedEnv),
// keeps OOMPolicy=continue and its control-group kill.
func TestSystemdHolderUnitDelegated(t *testing.T) {
	p := holderPaths(t)
	raw := "v1.2.3"
	if _, err := InstallHolderBinary(p, raw, fakeExe(t, "A")); err != nil {
		t.Fatal(err)
	}
	u := systemdHolderUnit(HolderSpec{Project: "demo", Raw: raw, Paths: p, EnvFile: "/cfg/demo.env", WorkDir: "/work"})
	svc := u[strings.Index(u, "[Service]\n"):]
	for _, want := range []string{"Slice=agentbus.slice\n", "Delegate=yes\n", "Environment=" + cgroot.DelegatedEnv + "=1\n", "KillMode=control-group\n", "OOMPolicy=continue\n"} {
		if !strings.Contains(svc, want) {
			t.Errorf("[Service] lacks %q:\n%s", want, u)
		}
	}
}

// The same build key is never re-upped across Slice=/Delegate= (§12.3,
// foureyes r2): a running holder's unit written without them is kept, and
// nothing is written, the slice included; one stopped is rewritten; a
// manager that cannot say, or says unknown, counts as running.
func TestSystemdHolderRefusesRunningUndelegated(t *testing.T) {
	old := "# Written by `agentbus up`\n[Unit]\nX-Agentbus-Project=demo\nX-Agentbus-Build=%s\nX-Agentbus-Build-Raw=v1.2.3\n\n[Service]\nType=simple\nKillMode=control-group\nOOMPolicy=continue\nMemoryMax=70%%\n"
	running := func() *fakeRun { return &fakeRun{answers: map[string]string{"--user is-active": "active\n"}} }
	for _, c := range []struct {
		name    string
		run     *fakeRun
		extra   string // lines the old unit already has
		refused bool
	}{
		{"running", running(), "", true},
		{"running, Delegate only", running(), "Delegate=yes\n", true},
		{"running, Slice only", running(), "Slice=agentbus.slice\n", true},
		{"running, already delegated", running(), "Slice=agentbus.slice\nDelegate=yes\n", false},
		{"cannot say", &fakeRun{out: map[string]fakeOut{"--user is-active": {"Failed to connect to bus\n", true}}}, "", true},
		{"unknown", &fakeRun{out: map[string]fakeOut{"--user is-active": {"unknown\n", true}}}, "", true}, // reviewer-codex: not proven stopped
		{"failed", &fakeRun{out: map[string]fakeOut{"--user is-active": {"failed\n", true}}}, "", false},
		{"stopped", &fakeRun{out: map[string]fakeOut{"--user is-active": {"inactive\n", true}}}, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := holderPaths(t)
			raw := "v1.2.3"
			key := BuildKey(raw)
			if _, err := InstallHolderBinary(p, raw, fakeExe(t, "A")); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(p.ConfigHome, "systemd", "user")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			unit := filepath.Join(dir, HolderUnitName("demo", key))
			before := fmt.Sprintf(old, key) + c.extra
			if err := os.WriteFile(unit, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			m := Systemd{Run: c.run.run, Paths: p}
			_, err := m.InstallHolder(HolderSpec{Project: "demo", Raw: raw, Paths: p, EnvFile: "/cfg/demo.env", WorkDir: "/work", Limits: HolderLimits{MemoryMax: "70%"}})
			b, _ := os.ReadFile(unit)
			_, slice := os.Stat(filepath.Join(dir, "agentbus.slice"))
			if !c.refused {
				if err != nil || string(b) != systemdHolderUnit(HolderSpec{Project: "demo", Raw: raw, Paths: p, EnvFile: "/cfg/demo.env", WorkDir: "/work"}) || slice != nil {
					t.Fatalf("%s: %v, slice %v, unit:\n%s", c.name, err, slice, b)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "drain") || string(b) != before || !os.IsNotExist(slice) || c.run.saw("--user daemon-reload") {
				t.Fatalf("%s: err %v, slice %v, calls %q, unit:\n%s", c.name, err, slice, c.run.calls, b)
			}
		})
	}
}

// launchd: one job per build, label com.agentbus.holder.<project>.<key>,
// KeepAlive on failure only, ThrottleInterval 10, the three values recorded.
func TestLaunchdHolderJob(t *testing.T) {
	p := holderPaths(t)
	f := &fakeRun{}
	m := Launchd{Run: f.run, Paths: p, UID: 501}
	raw := "v1.2.3+abc"
	key := BuildKey(raw)
	bin, err := InstallHolderBinary(p, raw, fakeExe(t, "A"))
	if err != nil {
		t.Fatal(err)
	}
	env, work := filepath.Join(p.ConfigHome, "agentbus", "demo.env"), "/work/a&b"
	if _, err := m.InstallHolder(HolderSpec{Project: "demo", Raw: raw, Paths: p, EnvFile: env, WorkDir: work}); err != nil {
		t.Fatal(err)
	}
	label := HolderLabel("demo", key)
	b, err := os.ReadFile(filepath.Join(p.DataHome, "agentbus", "launchd", label+".plist"))
	if err != nil {
		t.Fatal(err)
	}
	pl := string(b)
	for _, want := range []string{
		"<key>Label</key><string>com.agentbus.holder.demo." + key + "</string>",
		"<string>" + bin + "</string><string>--project</string><string>demo</string><string>holder</string><string>--env</string><string>" + env + "</string></array>",
		"<key>WorkingDirectory</key><string>/work/a&amp;b</string>",
		"<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>",
		"<key>ThrottleInterval</key><integer>10</integer>",
		"<key>XAgentbusProject</key><string>demo</string>",
		"<key>XAgentbusBuild</key><string>" + key + "</string>",
		"<key>XAgentbusBuildRaw</key><string>" + raw + "</string>",
	} {
		if !strings.Contains(pl, want) {
			t.Errorf("plist lacks %q:\n%s", want, pl)
		}
	}
	units, err := m.HolderUnits("demo")
	if err != nil || len(units) != 1 || units[0] != (HolderUnit{Project: "demo", Key: key, Raw: raw}) {
		t.Fatalf("units %+v %v", units, err)
	}
}

// Security S7: an install whose key is recorded with another raw id is
// refused (unit and binary alike).
func TestHolderInstallRefusesAnotherRaw(t *testing.T) {
	p := holderPaths(t)
	m := Systemd{Run: (&fakeRun{}).run, Paths: p}
	raw := "v1+abc"
	key := BuildKey(raw)
	if _, err := InstallHolderBinary(p, raw, fakeExe(t, "A")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallHolder(HolderSpec{Project: "demo", Raw: raw, Paths: p, EnvFile: "/e/demo.env", WorkDir: "/w"}); err != nil {
		t.Fatal(err)
	}
	// A raw id that reduces alike but differs: forge one with the same key
	// by rewriting what is recorded (a real collision needs the hash's).
	unit := filepath.Join(p.ConfigHome, "systemd", "user", HolderUnitName("demo", key))
	b, _ := os.ReadFile(unit)
	os.WriteFile(unit, []byte(strings.Replace(string(b), "X-Agentbus-Build-Raw="+raw, "X-Agentbus-Build-Raw=v1+ABC", 1)), 0o644)
	if _, err := m.InstallHolder(HolderSpec{Project: "demo", Raw: raw, Paths: p, EnvFile: "/e/demo.env", WorkDir: "/w"}); err == nil || !strings.Contains(err.Error(), "recorded") {
		t.Fatalf("unit: %v", err)
	}
	os.WriteFile(filepath.Join(HolderBinDir(p, key), "build-raw"), []byte("v1+ABC\n"), 0o600)
	if _, err := InstallHolderBinary(p, raw, fakeExe(t, "A")); err == nil || !strings.Contains(err.Error(), "recorded") {
		t.Fatalf("binary: %v", err)
	}
}

// fakeSystemd answers is-active per unit from active.
func fakeSystemd(active map[string]bool) *fakeRun {
	f := &fakeRun{answers: map[string]string{}}
	for unit, on := range active {
		if on {
			f.answers["--user is-active "+unit] = "active"
		} else {
			f.answers["--user is-active "+unit] = "inactive"
		}
	}
	return f
}

func install(t *testing.T, m HolderManager, p Paths, project, raw string) string {
	t.Helper()
	if _, err := InstallHolderBinary(p, raw, fakeExe(t, raw)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallHolder(HolderSpec{Project: project, Raw: raw, Paths: p, EnvFile: "/e/demo.env", WorkDir: "/w"}); err != nil {
		t.Fatal(err)
	}
	return BuildKey(raw)
}

func keysOf(t *testing.T, m HolderManager, project string) []string {
	t.Helper()
	units, err := m.HolderUnits(project)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, u := range units {
		out = append(out, u.Key)
	}
	slices.Sort(out)
	return out
}

func binExists(p Paths, key string) bool {
	_, err := os.Stat(filepath.Join(HolderBinDir(p, key), "agentbus"))
	return err == nil
}

// Spec 4.4a's gc test: install A, upgrade to B, upgrade to C. With B still
// active, B's unit and binary are kept; once A's and B's holders exited,
// only C's remain. A gc never stops a unit, never touches the current build.
func TestHolderGC(t *testing.T) {
	p := holderPaths(t)
	active := map[string]bool{}
	f := fakeSystemd(active)
	m := Systemd{Run: f.run, Paths: p}
	a := install(t, m, p, "demo", "v1+aaa")
	b := install(t, m, p, "demo", "v2+bbb")
	c := install(t, m, p, "demo", "v3+ccc")
	f.answers["--user is-active "+HolderUnitName("demo", a)] = "inactive"
	f.answers["--user is-active "+HolderUnitName("demo", b)] = "active"
	f.answers["--user is-active "+HolderUnitName("demo", c)] = "active"
	none := func(string) bool { return false }
	removed, err := GCHolders(m, p, "demo", c, none)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(removed, []string{a}) || !slices.Equal(keysOf(t, m, "demo"), sorted(b, c)) || binExists(p, a) || !binExists(p, b) || !binExists(p, c) {
		t.Fatalf("B active: removed %v, units %v", removed, keysOf(t, m, "demo"))
	}
	if !f.saw("--user disable " + HolderUnitName("demo", a)) {
		t.Fatal("A's unit not disabled before its file went")
	}
	// B's holder exits: the next gc takes it.
	f.answers["--user is-active "+HolderUnitName("demo", b)] = "inactive"
	if removed, err = GCHolders(m, p, "demo", c, none); err != nil || !slices.Equal(removed, []string{b}) {
		t.Fatalf("B exited: removed %v %v", removed, err)
	}
	if !slices.Equal(keysOf(t, m, "demo"), []string{c}) || binExists(p, b) || !binExists(p, c) {
		t.Fatalf("after: units %v", keysOf(t, m, "demo"))
	}
	for _, call := range f.calls {
		if strings.Contains(call, " stop ") || strings.Contains(call, " restart ") || strings.HasPrefix(call, "--user stop") {
			t.Fatalf("a gc stopped a unit: %s", call)
		}
	}
}

// An inactive build whose holder socket still answers is kept; an
// unreachable manager keeps everything (an error is never "inactive").
func TestHolderGCKeepsWhatMayRun(t *testing.T) {
	p := holderPaths(t)
	f := fakeSystemd(nil)
	m := Systemd{Run: f.run, Paths: p}
	a := install(t, m, p, "demo", "v1+aaa")
	c := install(t, m, p, "demo", "v3+ccc")
	f.answers["--user is-active "+HolderUnitName("demo", a)] = "inactive"
	if removed, err := GCHolders(m, p, "demo", c, func(k string) bool { return k == a }); err != nil || len(removed) != 0 || !binExists(p, a) {
		t.Fatalf("an answering socket: removed %v %v", removed, err)
	}
	f.answers["--user is-active "+HolderUnitName("demo", a)] = "Failed to connect to bus: No medium found"
	if removed, _ := GCHolders(m, p, "demo", c, func(string) bool { return false }); len(removed) != 0 || !binExists(p, a) {
		t.Fatalf("an unreachable manager: removed %v", removed)
	}
}

// Recorded values, never a name prefix (spec 4.4a, S7): projects a and a-b;
// gc a leaves every a-b unit, and a binary another project's unit records
// stays.
func TestHolderGCMatchesTheRecordedProject(t *testing.T) {
	p := holderPaths(t)
	f := fakeSystemd(nil)
	m := Systemd{Run: f.run, Paths: p}
	old := install(t, m, p, "a", "v1+aaa")
	install(t, m, p, "a-b", "v1+aaa") // the same build in another project
	cur := install(t, m, p, "a", "v2+bbb")
	for _, proj := range []string{"a", "a-b"} {
		f.answers["--user is-active "+HolderUnitName(proj, old)] = "inactive"
	}
	removed, err := GCHolders(m, p, "a", cur, func(string) bool { return false })
	if err != nil || !slices.Equal(removed, []string{old}) {
		t.Fatalf("removed %v %v", removed, err)
	}
	if !slices.Equal(keysOf(t, m, "a-b"), []string{old}) {
		t.Fatalf("a-b's units %v", keysOf(t, m, "a-b"))
	}
	if !binExists(p, old) {
		t.Fatal("a binary a-b's unit records was removed")
	}
}

// launchd's gc: bootout, then the plist; a loaded job is kept.
func TestLaunchdHolderGC(t *testing.T) {
	p := holderPaths(t)
	f := &fakeRun{answers: map[string]string{}, fails: map[string]bool{}}
	m := Launchd{Run: f.run, Paths: p, UID: 501}
	a := install(t, m, p, "demo", "v1+aaa")
	b := install(t, m, p, "demo", "v2+bbb")
	c := install(t, m, p, "demo", "v3+ccc")
	f.out = map[string]fakeOut{"print gui/501/" + HolderLabel("demo", a): {"Could not find service", true}} // not loaded
	f.answers["print gui/501/"+HolderLabel("demo", b)] = "state = running"
	removed, err := GCHolders(m, p, "demo", c, func(string) bool { return false })
	if err != nil || !slices.Equal(removed, []string{a}) || !slices.Equal(keysOf(t, m, "demo"), sorted(b, c)) || binExists(p, a) {
		t.Fatalf("removed %v %v, units %v", removed, err, keysOf(t, m, "demo"))
	}
}

func sorted(s ...string) []string { slices.Sort(s); return s }

// The current build is never removed, even inactive and silent (spec 4.4a:
// a gc never touches the current build).
func TestHolderGCKeepsTheCurrentBuild(t *testing.T) {
	p := holderPaths(t)
	f := fakeSystemd(nil)
	m := Systemd{Run: f.run, Paths: p}
	c := install(t, m, p, "demo", "v3+ccc")
	f.answers["--user is-active "+HolderUnitName("demo", c)] = "inactive"
	if removed, err := GCHolders(m, p, "demo", c, func(string) bool { return false }); err != nil || len(removed) != 0 || !binExists(p, c) {
		t.Fatalf("the current build: removed %v %v", removed, err)
	}
}

// launchd's RemoveHolder never removes a loaded job (a gc never stops one).
func TestLaunchdRemoveHolderKeepsALoadedJob(t *testing.T) {
	p := holderPaths(t)
	f := &fakeRun{answers: map[string]string{}}
	m := Launchd{Run: f.run, Paths: p, UID: 501}
	a := install(t, m, p, "demo", "v1+aaa")
	f.answers["print gui/501/"+HolderLabel("demo", a)] = "state = running"
	if err := m.RemoveHolder("demo", a); err == nil || !slices.Equal(keysOf(t, m, "demo"), []string{a}) || f.saw("bootout") {
		t.Fatalf("a loaded job: %v, units %v", err, keysOf(t, m, "demo"))
	}
}

// StartHolder starts its build's unit and nothing else: systemd start (never
// restart, never reset-failed of another), launchd bootstrap only when the
// job is not loaded (a loaded one is left running).
func TestStartHolder(t *testing.T) {
	p := holderPaths(t)
	f := &fakeRun{}
	sd := Systemd{Run: f.run, Paths: p}
	if err := sd.StartHolder("demo", "v1.aaa.0123456789"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.calls, []string{"--user start " + HolderUnitName("demo", "v1.aaa.0123456789")}) {
		t.Fatalf("systemd calls %v", f.calls)
	}
	g := &fakeRun{answers: map[string]string{}, fails: map[string]bool{}}
	ld := Launchd{Run: g.run, Paths: p, UID: 501}
	g.answers["print gui/501/"+HolderLabel("demo", "k1")] = "state = running"
	if err := ld.StartHolder("demo", "k1"); err != nil || g.saw("bootstrap") || g.saw("kickstart") {
		t.Fatalf("a loaded job: %v %v", err, g.calls)
	}
	g.out = map[string]fakeOut{"print gui/501/" + HolderLabel("demo", "k2"): {"Could not find service", true}}
	if err := ld.StartHolder("demo", "k2"); err != nil || !g.saw("bootstrap gui/501 ") {
		t.Fatalf("not loaded: %v %v", err, g.calls)
	}
}

// launchd's "not loaded" is its own answer (Could not find service); any
// other print failure is a manager that cannot say: gc keeps the job and its
// binary, and StartHolder bootstraps nothing (reviewer-codex).
func TestLaunchdHolderUncertainManager(t *testing.T) {
	p := holderPaths(t)
	f := &fakeRun{answers: map[string]string{}}
	m := Launchd{Run: f.run, Paths: p, UID: 501}
	a := install(t, m, p, "demo", "v1+aaa")
	c := install(t, m, p, "demo", "v3+ccc")
	f.out = map[string]fakeOut{"print gui/501/" + HolderLabel("demo", a): {"Unhandled error: permission denied", true}}
	if removed, err := GCHolders(m, p, "demo", c, func(string) bool { return false }); err == nil || len(removed) != 0 || !binExists(p, a) {
		t.Fatalf("an uncertain manager: removed %v, err %v", removed, err)
	}
	if err := m.StartHolder("demo", a); err == nil || f.saw("bootstrap") {
		t.Fatalf("start on an uncertain manager: %v %v", err, f.calls)
	}
	f.out["print gui/501/"+HolderLabel("demo", a)] = fakeOut{`Could not find service "` + HolderLabel("demo", a) + `" in domain for port`, true}
	if removed, err := GCHolders(m, p, "demo", c, func(string) bool { return false }); err != nil || !slices.Equal(removed, []string{a}) {
		t.Fatalf("not loaded: removed %v %v", removed, err)
	}
}

// A recorded value is trusted only when it is a build key and a project
// (foureyes): a unit recording "..", "../x", "/" or nothing is ignored, so
// gc never removes outside the per-build directory.
func TestHolderGCIgnoresAForeignRecord(t *testing.T) {
	for _, bad := range []string{"..", "../x", "/", "", "v1.aaa.0123456789/../.."} {
		p := holderPaths(t)
		f := fakeSystemd(nil)
		m := Systemd{Run: f.run, Paths: p}
		cur := install(t, m, p, "demo", "v3+ccc")
		precious := filepath.Join(p.DataHome, "agentbus", "precious")
		os.MkdirAll(precious, 0o700)
		unit := "[Unit]\nX-Agentbus-Project=demo\nX-Agentbus-Build=" + bad + "\nX-Agentbus-Build-Raw=x\n"
		os.WriteFile(filepath.Join(p.ConfigHome, "systemd", "user", HolderUnitName("demo", bad)), []byte(unit), 0o644)
		f.answers["--user is-active "+HolderUnitName("demo", bad)] = "inactive"
		removed, _ := GCHolders(m, p, "demo", cur, func(string) bool { return false })
		if _, err := os.Stat(precious); err != nil || len(removed) != 0 {
			t.Fatalf("key %q: removed %v, precious %v", bad, removed, err)
		}
		if keys := keysOf(t, m, "demo"); !slices.Equal(keys, []string{cur}) {
			t.Fatalf("key %q listed: %v", bad, keys)
		}
	}
	// a project outside ValidName is ignored too
	p := holderPaths(t)
	m := Systemd{Run: fakeSystemd(nil).run, Paths: p}
	key := BuildKey("v1+aaa")
	os.MkdirAll(filepath.Join(p.ConfigHome, "systemd", "user"), 0o755)
	os.WriteFile(filepath.Join(p.ConfigHome, "systemd", "user", HolderUnitName("Demo", key)), []byte("[Unit]\nX-Agentbus-Project=Demo\nX-Agentbus-Build="+key+"\n"), 0o644)
	if units, _ := m.HolderUnits(""); len(units) != 0 {
		t.Fatalf("an invalid project listed: %+v", units)
	}
}

// A unit whose file name says another key than its record is not ours to
// judge: never listed, never removed (foureyes P3).
func TestHolderUnitsIgnoreANameRecordMismatch(t *testing.T) {
	p := holderPaths(t)
	f := fakeSystemd(nil)
	m := Systemd{Run: f.run, Paths: p}
	a := install(t, m, p, "demo", "v1+aaa")
	cur := install(t, m, p, "demo", "v3+ccc")
	dir := filepath.Join(p.ConfigHome, "systemd", "user")
	b, _ := os.ReadFile(filepath.Join(dir, HolderUnitName("demo", a)))
	other := BuildKey("v2+bbb")
	os.WriteFile(filepath.Join(dir, HolderUnitName("demo", other)), b, 0o644) // named other, records a
	os.Remove(filepath.Join(dir, HolderUnitName("demo", a)))
	if keys := keysOf(t, m, "demo"); !slices.Equal(keys, []string{cur}) {
		t.Fatalf("a mismatched unit listed: %v", keys)
	}
	f.answers["--user is-active "+HolderUnitName("demo", a)] = "inactive"
	if removed, _ := GCHolders(m, p, "demo", cur, func(string) bool { return false }); len(removed) != 0 || !binExists(p, a) {
		t.Fatalf("a mismatched unit removed: %v", removed)
	}
}

// gc never follows a symlink (reviewer-codex): <datadir>/agentbus/holder, or
// a build's own directory, pointing elsewhere keeps what is behind it.
func TestHolderGCNeverFollowsASymlink(t *testing.T) {
	for _, level := range []string{"holder", "key"} {
		p := holderPaths(t)
		f := fakeSystemd(nil)
		m := Systemd{Run: f.run, Paths: p}
		a := install(t, m, p, "demo", "v1+aaa")
		cur := install(t, m, p, "demo", "v3+ccc")
		f.answers["--user is-active "+HolderUnitName("demo", a)] = "inactive"
		outside := t.TempDir()
		var link, target string
		if level == "holder" {
			link, target = filepath.Join(p.DataHome, "agentbus", "holder"), outside
			os.MkdirAll(filepath.Join(outside, a), 0o700)
			os.WriteFile(filepath.Join(outside, a, "sentinel"), []byte("x"), 0o600)
			os.MkdirAll(filepath.Join(outside, cur), 0o700)
		} else {
			link, target = HolderBinDir(p, a), outside
			os.WriteFile(filepath.Join(outside, "sentinel"), []byte("x"), 0o600)
		}
		os.RemoveAll(link)
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		_, err := GCHolders(m, p, "demo", cur, func(string) bool { return false })
		sentinel := filepath.Join(outside, "sentinel")
		if level == "holder" {
			sentinel = filepath.Join(outside, a, "sentinel")
		}
		if _, serr := os.Stat(sentinel); serr != nil || err == nil {
			t.Fatalf("%s symlink: sentinel %v, gc error %v", level, serr, err)
		}
	}
}

// The binary copy is never written through a symlinked holder directory.
func TestInstallHolderBinaryRefusesASymlink(t *testing.T) {
	p := holderPaths(t)
	outside := t.TempDir()
	os.MkdirAll(filepath.Join(p.DataHome, "agentbus"), 0o700)
	os.Symlink(outside, filepath.Join(p.DataHome, "agentbus", "holder"))
	if _, err := InstallHolderBinary(p, "v1+aaa", fakeExe(t, "A")); err == nil {
		t.Fatal("installed through a symlink")
	}
	if _, err := os.Lstat(filepath.Join(outside, BuildKey("v1+aaa"))); err == nil {
		t.Fatal("a directory was made outside")
	}
}

// A build whose binary directory is already gone is no gc error (foureyes):
// its unit goes, there is nothing below to remove.
func TestHolderGCWithTheBinaryGone(t *testing.T) {
	p := holderPaths(t)
	f := fakeSystemd(nil)
	m := Systemd{Run: f.run, Paths: p}
	a := install(t, m, p, "demo", "v1+aaa")
	cur := install(t, m, p, "demo", "v3+ccc")
	f.answers["--user is-active "+HolderUnitName("demo", a)] = "inactive"
	os.RemoveAll(HolderBinDir(p, a))
	if removed, err := GCHolders(m, p, "demo", cur, func(string) bool { return false }); err != nil || !slices.Equal(removed, []string{a}) {
		t.Fatalf("removed %v, err %v", removed, err)
	}
}

// The holder starts every agent: a unit without the project's environment
// file or working directory could not launch one, so either missing (or
// relative) is refused before anything is written.
func TestHolderInstallNeedsEnvAndWorkDir(t *testing.T) {
	p := holderPaths(t)
	m := Systemd{Run: (&fakeRun{}).run, Paths: p}
	raw := "v1"
	if _, err := InstallHolderBinary(p, raw, fakeExe(t, "A")); err != nil {
		t.Fatal(err)
	}
	for _, s := range []HolderSpec{
		{Project: "demo", Raw: raw, Paths: p, WorkDir: "/w"},
		{Project: "demo", Raw: raw, Paths: p, EnvFile: "/e", WorkDir: "w"},
		{Project: "demo", Raw: raw, Paths: p, EnvFile: "/e\n[Service]", WorkDir: "/w"},
	} {
		if _, err := m.InstallHolder(s); err == nil {
			t.Errorf("installed %+v", s)
		}
	}
	if units, _ := m.HolderUnits("demo"); len(units) != 0 {
		t.Fatalf("a refused spec wrote %+v", units)
	}
}

// RestartHolder restarts exactly its build's instance (the caller has the
// person's --kill-agents): systemd restart of that unit, launchd kickstart -k
// of that job.
func TestRestartHolder(t *testing.T) {
	p := holderPaths(t)
	f := &fakeRun{}
	if err := (Systemd{Run: f.run, Paths: p}).RestartHolder("demo", "v1.aaa.0123456789"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.calls, []string{"--user restart " + HolderUnitName("demo", "v1.aaa.0123456789")}) {
		t.Fatalf("systemd calls %v", f.calls)
	}
	g := &fakeRun{}
	if err := (Launchd{Run: g.run, Paths: p, UID: 501}).RestartHolder("demo", "k1"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(g.calls, []string{"kickstart -k gui/501/" + HolderLabel("demo", "k1")}) {
		t.Fatalf("launchd calls %v", g.calls)
	}
}

// StopHolder stops exactly its build's instance (down, remove): systemd stop
// of that unit; launchd bootout of a loaded job, nothing for one not loaded.
func TestStopHolder(t *testing.T) {
	p := holderPaths(t)
	f := &fakeRun{}
	if err := (Systemd{Run: f.run, Paths: p}).StopHolder("demo", "v1.aaa.0123456789"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.calls, []string{"--user stop " + HolderUnitName("demo", "v1.aaa.0123456789")}) {
		t.Fatalf("systemd calls %v", f.calls)
	}
	g := &fakeRun{answers: map[string]string{}, fails: map[string]bool{}}
	ld := Launchd{Run: g.run, Paths: p, UID: 501}
	g.answers["print gui/501/"+HolderLabel("demo", "k1")] = "state = running"
	if err := ld.StopHolder("demo", "k1"); err != nil || !g.saw("bootout gui/501/"+HolderLabel("demo", "k1")) {
		t.Fatalf("a loaded job: %v %v", err, g.calls)
	}
	g.out = map[string]fakeOut{"print gui/501/" + HolderLabel("demo", "k2"): {"Could not find service", true}}
	if err := ld.StopHolder("demo", "k2"); err != nil || g.saw("bootout gui/501/"+HolderLabel("demo", "k2")) {
		t.Fatalf("not loaded: %v %v", err, g.calls)
	}
}

// GCHolderBinaries removes the binary copies no unit records (any project),
// never the current build's and never one whose holder answers.
func TestGCHolderBinaries(t *testing.T) {
	p := holderPaths(t)
	m := Systemd{Run: (&fakeRun{}).run, Paths: p}
	for _, raw := range []string{"cur", "used", "live", "orphan"} {
		if _, err := InstallHolderBinary(p, raw, fakeExe(t, raw)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.InstallHolder(HolderSpec{Project: "other", Raw: "used", Paths: p, EnvFile: "/e", WorkDir: "/w"}); err != nil {
		t.Fatal(err)
	}
	live := BuildKey("live")
	removed, err := GCHolderBinaries(m, p, BuildKey("cur"), func(key string) bool { return key == live })
	if err != nil || len(removed) != 1 || removed[0] != BuildKey("orphan") {
		t.Fatalf("removed %v, %v", removed, err)
	}
	for raw, want := range map[string]bool{"cur": true, "used": true, "live": true, "orphan": false} {
		if _, err := os.Stat(HolderBinDir(p, BuildKey(raw))); (err == nil) != want {
			t.Errorf("%s: present %v, want %v", raw, err == nil, want)
		}
	}
}

// HolderUnitsStrict (quiet-update-auto §4.3 step 4, reviewer-codex on 4a):
// a holder unit file it cannot read as a record, or whose name disagrees
// with its record, fails the listing; HolderUnits leaves both out.
func TestHolderUnitsStrict(t *testing.T) {
	p := holderPaths(t)
	m := Systemd{Run: fakeSystemd(nil).run, Paths: p}
	dir := filepath.Join(p.ConfigHome, "systemd", "user")
	os.MkdirAll(dir, 0o755)
	key := BuildKey("v1+aaa")
	good := "[Unit]\nX-Agentbus-Project=demo\nX-Agentbus-Build=" + key + "\n"
	os.WriteFile(filepath.Join(dir, HolderUnitName("demo", key)), []byte(good), 0o644)
	if units, err := m.HolderUnitsStrict(""); err != nil || len(units) != 1 {
		t.Fatalf("a good unit: %+v %v", units, err)
	}
	other := BuildKey("v2+bbb")
	for name, body := range map[string]string{
		HolderUnitName("demo", other):       "[Unit]\nno record\n",                                               // unreadable as a record
		HolderUnitName("demo", other) + "x": "",                                                                  // not a .service: ignored by both
		HolderUnitName("alpha", other):      "[Unit]\nX-Agentbus-Project=demo\nX-Agentbus-Build=" + other + "\n", // name and record disagree
	} {
		path := filepath.Join(dir, name)
		os.WriteFile(path, []byte(body), 0o644)
		units, err := m.HolderUnitsStrict("")
		ignored := !strings.HasSuffix(name, ".service")
		if ignored && (err != nil || len(units) != 1) || !ignored && err == nil {
			t.Errorf("%s: strict %+v %v", name, units, err)
		}
		if units, err := m.HolderUnits(""); err != nil || len(units) != 1 {
			t.Errorf("%s: lenient %+v %v", name, units, err)
		}
		os.Remove(path)
	}
}
