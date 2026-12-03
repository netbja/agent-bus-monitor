package dispatchsvc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
)

// Quota settings step 2 (§2.2): the dispatch service reads its project's
// thresholds from the files at each refresh: config.toml's [project.<p>]
// table, then the project's env file (the shell at up), then the machine
// keys, then the defaults. Its own process environment, a start-time copy,
// is never read for them.
func TestQuotaThresholdsFromTheFiles(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "agentbus", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(dir, "demo.env")
	write := func(p, s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	getenv := func(k string) string {
		switch k {
		case "XDG_CONFIG_HOME", "HOME":
			return dir
		case config.EnvName("dispatch.quota_warn"): // the process's start-time copy: never read
			return "50"
		}
		return ""
	}
	read := quotaThresholds(getenv, "demo", envFile)
	// Nothing set: the defaults, 80/90/95 (quota-default-thresholds).
	th, err := read()
	if err != nil || th.Warn != 80 || th.Drain != 90 || th.Hold != 95 || th.DrainSet || th.MaxAge == 0 {
		t.Fatalf("defaults: %+v %v", th, err)
	}
	write(cfg, "[dispatch]\nquota_hold = 97\n\n[project.demo.dispatch]\nquota_warn = 80\nquota_drain = 90\n")
	write(envFile, config.EnvName("dispatch.quota_drain")+"=\"70\"\n"+config.EnvName("dispatch.quota_hold")+"=\"96\"\n")
	th, err = read()
	if err != nil || th.Warn != 80 || th.Drain != 90 || th.Hold != 96 {
		t.Fatalf("project table, then env file, then machine: %+v %v", th, err)
	}
	// The project's drain removed (busmon's D): the env file's shows at the
	// next read, though the process still holds its start-time values.
	write(cfg, "[dispatch]\nquota_hold = 97\n\n[project.demo.dispatch]\nquota_warn = 80\n")
	if th, err = read(); err != nil || th.Drain != 70 {
		t.Fatalf("after the removal: %+v %v", th, err)
	}
	// A drain the files never set is the default 90 between the warning and
	// the hold in force, whatever their source (quota-default-thresholds).
	write(envFile, "")
	if th, err = read(); err != nil || th.Drain != 90 || th.DrainSet {
		t.Fatalf("an unset drain: %+v %v", th, err)
	}
	// A config.toml that does not parse is an error: the dispatcher keeps the last.
	write(cfg, "[dispatch\nquota_warn = 80\n")
	if _, err = read(); err == nil {
		t.Fatal("an unparsable config.toml read as the defaults")
	}
	// No env file at all (a project started before one existed) is no error.
	write(cfg, "")
	if _, err = quotaThresholds(getenv, "demo", filepath.Join(dir, "none.env"))(); err != nil {
		t.Fatalf("no env file: %v", err)
	}
}

// reviewer-codex on 0cc1cc2f (spec §2.2): a config.toml that disappears after
// a good read keeps the last thresholds (an error, so the dispatcher keeps
// them); one that never existed reads the defaults.
func TestQuotaThresholdsMissingConfigKeepsTheLast(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "agentbus", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	getenv := func(k string) string {
		if k == "XDG_CONFIG_HOME" || k == "HOME" {
			return dir
		}
		return ""
	}
	read := quotaThresholds(getenv, "demo", filepath.Join(dir, "demo.env"))
	if th, err := read(); err != nil || th.Warn != 80 {
		t.Fatalf("no config.toml at start: %+v %v", th, err)
	}
	// Still none at the next read: no error, the env file still read
	// (foureyes on 07f75a85).
	envFile := filepath.Join(dir, "demo.env")
	if err := os.WriteFile(envFile, []byte(config.EnvName("dispatch.quota_warn")+"=\"75\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if th, err := read(); err != nil || th.Warn != 75 {
		t.Fatalf("no config.toml, read again: %+v %v", th, err)
	}
	if err := os.Remove(envFile); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("[project.demo.dispatch]\nquota_warn = 80\nquota_drain = 90\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if th, err := read(); err != nil || th.Warn != 80 || th.Drain != 90 {
		t.Fatalf("a good read: %+v %v", th, err)
	}
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	if th, err := read(); err == nil {
		t.Fatalf("config.toml removed read as %+v, not an error", th)
	}
}

// quota-per-provider: each provider's own warn, drain and hold read with the
// defaults, the project's table first, then the machine's; 0 or unset is no
// value of its own. Whether a file set the drain is kept (DrainSet), so a
// provider's warning raises an unset drain with it.
func TestQuotaThresholdsPerProvider(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "agentbus", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	getenv := func(k string) string {
		if k == "XDG_CONFIG_HOME" || k == "HOME" {
			return dir
		}
		return ""
	}
	read := quotaThresholds(getenv, "demo", filepath.Join(dir, "demo.env"))
	if th, err := read(); err != nil || len(th.Providers) != 0 || th.DrainSet {
		t.Fatalf("nothing set: %+v %v", th, err)
	}
	text := "[quota.openai]\nhold = 80\nwarn = 70\n\n[quota.xai]\nwarn = 0\n\n[project.demo.quota.openai]\nhold = 75\n\n" +
		"[project.demo.dispatch]\nquota_drain = 88\n"
	if err := os.WriteFile(cfg, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	th, err := read()
	if err != nil {
		t.Fatal(err)
	}
	if want := (dispatch.QuotaLevels{Warn: 70, Hold: 75}); th.Providers["openai"] != want || len(th.Providers) != 1 {
		t.Fatalf("providers %+v, want only openai %+v", th.Providers, want)
	}
	if !th.DrainSet || th.Drain != 88 {
		t.Fatalf("the project's drain: %+v", th)
	}
}

// master's directive: a provider off the five (no built-in reader) is read
// too, from the machine's table or the project's; the dispatcher judges it
// only if a reading for it ever comes.
func TestQuotaThresholdsAnyProvider(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "agentbus", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	getenv := func(k string) string {
		if k == "XDG_CONFIG_HOME" || k == "HOME" {
			return dir
		}
		return ""
	}
	text := "[quota.deepseek]\nhold = 80\n\n[project.demo.quota.mistral]\nwarn = 60\n\n[project.other.quota.groq]\nwarn = 50\n"
	if err := os.WriteFile(cfg, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	th, err := quotaThresholds(getenv, "demo", filepath.Join(dir, "demo.env"))()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]dispatch.QuotaLevels{"deepseek": {Hold: 80}, "mistral": {Warn: 60}}
	if len(th.Providers) != len(want) || th.Providers["deepseek"] != want["deepseek"] || th.Providers["mistral"] != want["mistral"] {
		t.Fatalf("providers %+v, want %+v (another project's groq not read)", th.Providers, want)
	}
}

// ThresholdsFrom is what the dispatcher's refresh builds from a loaded
// config.toml and env file, as a pure function: busmon's Quotas table checks
// a change against it before writing (quota-settings §9.3), so both resolve
// by one rule.
func TestThresholdsFrom(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[dispatch]\nquota_warn = 80\n\n[quota.openai]\nhold = 90\n\n[project.demo]\ndispatch.quota_drain = 88\n\n[project.demo.quota.xai]\nwarn = 70\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := config.Load(path, "config.toml")
	th := ThresholdsFrom(f, map[string]string{"AGENT_BUS_QUOTA_HOLD": "97"}, "demo")
	if th.Warn != 80 || th.Drain != 88 || !th.DrainSet || th.Hold != 97 {
		t.Fatalf("demo %+v", th)
	}
	if th.Providers["openai"] != (dispatch.QuotaLevels{Hold: 90}) || th.Providers["xai"] != (dispatch.QuotaLevels{Warn: 70}) {
		t.Fatalf("providers %+v", th.Providers)
	}
	other := ThresholdsFrom(f, nil, "other")
	if other.Drain != 90 || other.DrainSet || other.Hold != 95 || other.Providers["xai"] != (dispatch.QuotaLevels{}) {
		t.Fatalf("other %+v", other)
	}
	// quota-default-thresholds: a warning set alone above the default drain
	// raises the unset drain to it (in order, never the fallback), and a hold
	// set alone under it lowers the drain to it.
	for text, want := range map[string]dispatch.QuotaLevels{
		"[dispatch]\nquota_warn = 95\n": {Warn: 95, Drain: 95, Hold: 95},
		"[dispatch]\nquota_hold = 85\n": {Warn: 80, Drain: 85, Hold: 85},
		"[dispatch]\nquota_warn = 60\n": {Warn: 60, Drain: 90, Hold: 95},
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		th := ThresholdsFrom(config.Load(path, "config.toml"), nil, "demo")
		if got := (dispatch.QuotaLevels{Warn: th.Warn, Drain: th.Drain, Hold: th.Hold}); got != want || th.DrainSet {
			t.Errorf("%q: %+v", text, th)
		}
		if _, ok := th.For("anthropic"); ok != dispatch.QuotaFromDefault {
			t.Errorf("%q: not in order: %q", text, ok)
		}
	}
}
