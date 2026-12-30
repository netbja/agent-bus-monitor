package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/modelcheck"
	"github.com/netbja/agent-bus-monitor/models"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/usage"
)

const doctorManifest = `schema_version = 2
[defaults]
profile = "main"
[profiles.main]
client = "claude-code"
provider = "anthropic"
model = "claude-opus-5-5"
options = { permission = "manual" }
[profiles.alias]
client = "claude-code"
provider = "anthropic"
model = "opus"
options = { permission = "manual" }
[roles.coder]
tier = "boot"
[roles.foureyes]
tier = "boot"
[roles.master]
tier = "boot"
required = true
profile = "alias"
[roles.deploy]
tier = "pop"
[roles.sentinel]
tier = "boot"
[roles.architect]
tier = "pop"
[roles.docs]
tier = "pop"
`

// v0.15.1 §7, §11.6–7: configured vs launched vs used, with aliases, dated
// ids, the process command line for agents that recorded no model, stale
// transcripts and model errors.
func TestDoctorVerdicts(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(r), b.Project()) })
	path := filepath.Join(t.TempDir(), "roles.toml")
	if err := os.WriteFile(path, []byte(doctorManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	reg := func(agent string, pid int, model, session string) {
		if _, err := b.Status(ctx, agent, "idle", "", bus.AgentIdent{Pane: "p-" + agent, PID: pid, PIDStart: 1, Model: model, Session: session, Client: "claude-code", Provider: "anthropic"}); err != nil {
			t.Fatal(err)
		}
	}
	reg("coder", 11, "claude-opus-5-5", "s-coder")       // ok, and its transcript agrees (dated id)
	reg("foureyes", 12, "claude-opus-4-8", "")           // drift: the manifest moved on
	reg("master", 13, "opus", "s-master")                // alias: whatever it resolves to is fine
	reg("deploy", 14, "", "")                            // no model recorded: the process says
	reg("sentinel", 15, "claude-opus-5-5", "s-sentinel") // its transcript shows another model
	reg("docs", 16, "claude-opus-5-5", "s-docs")         // the API refused the model
	reg("architect", 17, "claude-opus-5-5", "s-old")     // refused two days ago: stale, not a verdict
	now := time.Now()
	d := modelcheck.DoctorDeps{
		Manifest:  func() (*rolecfg.Manifest, error) { return rolecfg.Load(path) },
		ProcStart: func(int) (uint64, error) { return 1, nil },
		Cmdline: func(pid int) ([]string, error) {
			if pid == 14 {
				return []string{"claude", "--model", "claude-sonnet-5", "--name", "x"}, nil
			}
			return nil, errors.New("none")
		},
		Transcript: func(s string) (usage.UsedModel, error) {
			switch s {
			case "s-coder":
				return usage.UsedModel{Model: "claude-opus-5-5-20261001", TS: now.UnixMilli()}, nil
			case "s-master":
				return usage.UsedModel{Model: "claude-opus-5-5", TS: now.UnixMilli()}, nil
			case "s-sentinel":
				return usage.UsedModel{Model: "claude-haiku-4-5", TS: now.UnixMilli()}, nil
			case "s-docs":
				return usage.UsedModel{Model: "claude-opus-5-5", ModelError: "404 not_found_error model", ErrorTS: now.UnixMilli()}, nil
			case "s-old":
				return usage.UsedModel{Model: "claude-opus-5-5", ModelError: "404 not_found_error model", ErrorTS: now.Add(-48 * time.Hour).UnixMilli()}, nil
			}
			return usage.UsedModel{}, errors.New("no transcript")
		},
		Now: func() time.Time { return now },
	}
	rows, err := modelcheck.DoctorRows(ctx, b, d)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"coder": "ok", "foureyes": "drift", "master": "ok", "deploy": "drift", "sentinel": "drift", "docs": "unknown model", "architect": "ok"}
	got := map[string]string{}
	for _, row := range rows {
		got[row.Agent] = row.Verdict
		if row.Agent == "deploy" && (row.Launched != "claude-sonnet-5" || row.LaunchedBy != "process") {
			t.Errorf("deploy launched %+v", row)
		}
	}
	for a, v := range want {
		if got[a] != v {
			t.Errorf("%s: verdict %q, want %q", a, got[a], v)
		}
	}
	var out, errw bytes.Buffer
	if code := runDoctor(ctx, b, d, []string{"--publish"}, &out, &errw); code != 3 {
		t.Fatalf("exit %d, want 3 on drift: %s", code, errw.String())
	}
	v, _ := b.ModelVerdicts(ctx)
	if v["foureyes"].Verdict != "drift" || v["foureyes"].PID != 12 || v["foureyes"].At == 0 {
		t.Fatalf("published %+v", v["foureyes"])
	}
	// Self-repair step 4: the REQ column and --json's required say which roles are required.
	if !regexp.MustCompile(`(?m)^AGENT +REQ +PROFILE`).MatchString(out.String()) ||
		!regexp.MustCompile(`(?m)^master +yes +alias `).MatchString(out.String()) ||
		!regexp.MustCompile(`(?m)^coder +- +main `).MatchString(out.String()) {
		t.Errorf("no REQ column:\n%s", out.String())
	}
	out.Reset()
	runDoctor(ctx, b, d, []string{"--json"}, &out, &errw)
	var js []map[string]any
	if err := json.Unmarshal(out.Bytes(), &js); err != nil {
		t.Fatal(err)
	}
	for _, r := range js {
		if want := r["agent"] == "master"; (r["required"] == true) != want {
			t.Errorf("json %v: required %v", r["agent"], r["required"])
		}
	}
}

// A role on a profile its project's template chose (start's client choice)
// is configured on that profile: no drift for its model (spec, the reader
// table: roles doctor reads relaunch.OwnProfile).
func TestDoctorReadsTheTemplatesProfile(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(r), b.Project()) })
	dir := t.TempDir()
	path := filepath.Join(dir, "roles.toml")
	manifest := doctorManifest + "[profiles.alt]\nclient = \"codex\"\nprovider = \"openai\"\nmodel = \"gpt-x\"\n"
	manifest = strings.Replace(manifest, "[roles.foureyes]\ntier = \"boot\"\n", "[roles.foureyes]\ntier = \"boot\"\nfallback_profiles = [\"alt\"]\n", 1)
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	projects := filepath.Join(dir, "projects")
	if err := os.MkdirAll(projects, 0o755); err != nil {
		t.Fatal(err)
	}
	tpl := "name = \"x\"\nworking_dir = \"/w\"\n\n[[tabs]]\nname = \"foureyes\"\ncommand = \"env ROLES_TOML=" + path + " /r/scripts/agent-launch foureyes " + b.Project() + " --profile alt\"\n"
	if err := os.WriteFile(filepath.Join(projects, b.Project()+".toml"), []byte(tpl), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Status(ctx, "foureyes", "idle", "", bus.AgentIdent{Pane: "p", PID: 12, PIDStart: 1, Model: "gpt-x", Client: "codex", Provider: "openai"}); err != nil {
		t.Fatal(err)
	}
	d := modelcheck.DoctorDeps{
		Manifest:   func() (*rolecfg.Manifest, error) { return rolecfg.Load(path) },
		ProcStart:  func(int) (uint64, error) { return 1, nil },
		Cmdline:    func(int) ([]string, error) { return nil, errors.New("none") },
		Transcript: func(string) (usage.UsedModel, error) { return usage.UsedModel{}, errors.New("none") },
		Now:        time.Now,
		Env:        func(k string) string { return map[string]string{"AGENTBUS_PROJECTS_DIR": projects}[k] },
	}
	rows, err := modelcheck.DoctorRows(ctx, b, d)
	if err != nil || len(rows) != 1 || rows[0].Verdict != "ok" || rows[0].Profile != "alt" {
		t.Fatalf("rows = %+v, %v; want foureyes ok on alt", rows, err)
	}
}

// agy-client §4.2, §4.4 (reviewer-codex): roles doctor names an agy role's
// elevated options and the denies agy cannot enforce, in the launch's words;
// a role on another client has none, and the exit code does not change.
func TestDoctorNamesAgyRisks(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(r), b.Project()) })
	path := filepath.Join(t.TempDir(), "roles.toml")
	manifest := doctorManifest + "[profiles.agy]\nclient = \"agy\"\nprovider = \"google\"\nmodel = \"gemini-3.8-flash-high\"\noptions = { permission = \"skip\" }\n"
	manifest = strings.Replace(manifest, "[roles.foureyes]\ntier = \"boot\"\n",
		"[roles.foureyes]\ntier = \"boot\"\nprofile = \"agy\"\n[roles.foureyes.tool_rules]\ndeny = [\"Read(**/.env)\"]\n", 1)
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	for agent, id := range map[string]bus.AgentIdent{
		"foureyes": {Pane: "p1", PID: 12, PIDStart: 1, Model: "gemini-3.8-flash-high", Client: "agy", Provider: "google"},
		"coder":    {Pane: "p2", PID: 11, PIDStart: 1, Model: "claude-opus-5-5", Client: "claude-code", Provider: "anthropic"},
	} {
		if _, err := b.Status(ctx, agent, "idle", "", id); err != nil {
			t.Fatal(err)
		}
	}
	d := modelcheck.DoctorDeps{
		Manifest:   func() (*rolecfg.Manifest, error) { return rolecfg.Load(path) },
		ProcStart:  func(int) (uint64, error) { return 1, nil },
		Cmdline:    func(int) ([]string, error) { return nil, errors.New("none") },
		Transcript: func(string) (usage.UsedModel, error) { return usage.UsedModel{}, errors.New("none") },
		Now:        time.Now,
	}
	want := "elevated permission=skip sandbox=false; 1 tool rule has no agy form and is not enforced: Read(**/.env)"
	rows, err := modelcheck.DoctorRows(ctx, b, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Agent == "foureyes" && (row.Risk != want || row.Verdict != "ok") || row.Agent == "coder" && row.Risk != "" {
			t.Errorf("%s: %+v", row.Agent, row)
		}
	}
	var out, errw bytes.Buffer
	if code := runDoctor(ctx, b, d, nil, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if !strings.Contains(out.String(), "\nnotes:\n") || !strings.Contains(out.String(), "\n  foureyes  risk: "+want+"\n") || strings.Count(out.String(), "risk: ") != 1 {
		t.Fatalf("text:\n%s", out.String())
	}
	// The host's cgroup line (resource-limits §12.7), then the conclusion
	// (roles-doctor-readable) close the text, never the JSON.
	if lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n"); lines[len(lines)-2] != "cgroup mode: test" || !strings.HasPrefix(lines[len(lines)-1], "conclusion: all 2 agents ok") {
		t.Fatalf("no host line then conclusion last:\n%s", out.String())
	}
	out.Reset()
	if runDoctor(ctx, b, d, []string{"--json"}, &out, &errw) != 0 || !strings.Contains(out.String(), `"risk": "`+want+`"`) {
		t.Fatalf("json:\n%s", out.String())
	}
	if strings.Contains(out.String(), "cgroup mode") {
		t.Fatalf("the host line in the JSON:\n%s", out.String())
	}
	// foureyes: a risk that cannot be judged says so, never nothing.
	d.LaunchRisk = func(*rolecfg.Manifest, string, string, string) (string, error) {
		return "", errors.New("rules do not resolve")
	}
	rows, err = modelcheck.DoctorRows(ctx, b, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Risk != "not judged: rules do not resolve" {
			t.Errorf("%s: risk %q", row.Agent, row.Risk)
		}
	}
}

// model-detection §3.8: --agent keeps one agent's row.
func TestDoctorAgentFilter(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(r), b.Project()) })
	path := filepath.Join(t.TempDir(), "roles.toml")
	if err := os.WriteFile(path, []byte(doctorManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"coder", "master"} {
		if _, err := b.Status(ctx, a, "idle", "", bus.AgentIdent{Pane: "p-" + a, PID: 1, PIDStart: 1, Model: "claude-opus-5-5", Client: "claude-code", Provider: "anthropic"}); err != nil {
			t.Fatal(err)
		}
	}
	d := modelcheck.DoctorDeps{
		Manifest:   func() (*rolecfg.Manifest, error) { return rolecfg.Load(path) },
		ProcStart:  func(int) (uint64, error) { return 1, nil },
		Cmdline:    func(int) ([]string, error) { return nil, errors.New("none") },
		Transcript: func(string) (usage.UsedModel, error) { return usage.UsedModel{}, errors.New("none") },
		Now:        time.Now,
	}
	var out, errw bytes.Buffer
	if code := runDoctor(ctx, b, d, []string{"--agent", "master"}, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if !strings.Contains(out.String(), "master") || strings.Contains(out.String(), "coder") {
		t.Fatalf("filtered:\n%s", out.String())
	}
	out.Reset()
	if code := runDoctor(ctx, b, d, []string{"--agent", "master", "--publish"}, &out, &errw); code != 0 {
		t.Fatalf("publish exit %d: %s", code, errw.String())
	}
	if v, _ := b.ModelVerdicts(ctx); len(v) != 2 { // the filter is the display's only: busmon reads every verdict
		t.Fatalf("--agent narrowed what was published: %+v", v)
	}
	out.Reset()
	if code := runDoctor(ctx, b, d, []string{"--agent", "ghost"}, &out, &errw); code != 1 || !strings.Contains(errw.String(), "ghost") {
		t.Fatalf("unknown agent: exit %d %q", code, errw.String())
	}
}

// The person: roles doctor shows, for a role that pops, the agent-spawn rule
// its session starts with for each other role (allow, or ask when the person
// approves it), so a role missing from roles.toml (coder2) shows as not
// covered; nothing for a role that does not pop.
func TestDoctorShowsPopRules(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(r), b.Project()) })
	manifest := strings.Replace(doctorManifest, "required = true\n", "required = true\npops = true\n", 1)
	manifest = strings.Replace(manifest, "[roles.deploy]\ntier = \"pop\"\n", "[roles.deploy]\ntier = \"pop\"\napproval = \"person\"\n", 1)
	path := filepath.Join(t.TempDir(), "roles.toml")
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"coder", "master"} {
		if _, err := b.Status(ctx, a, "idle", "", bus.AgentIdent{Pane: "p-" + a, PID: 1, PIDStart: 1, Model: "claude-opus-5-5", Client: "claude-code", Provider: "anthropic"}); err != nil {
			t.Fatal(err)
		}
	}
	d := modelcheck.DoctorDeps{
		Manifest:   func() (*rolecfg.Manifest, error) { return rolecfg.Load(path) },
		ProcStart:  func(int) (uint64, error) { return 1, nil },
		Cmdline:    func(int) ([]string, error) { return nil, errors.New("none") },
		Transcript: func(string) (usage.UsedModel, error) { return usage.UsedModel{}, errors.New("none") },
		Now:        time.Now,
	}
	var out, errw bytes.Buffer
	runDoctor(ctx, b, d, nil, &out, &errw)
	got := out.String()
	want := "pops: allow coder, foureyes, sentinel, architect, docs; ask deploy (the person approves); any other role is not covered"
	if !strings.Contains(got, want) || strings.Count(got, "pops:") != 1 {
		t.Fatalf("want %q once:\n%s", want, got)
	}
	out.Reset()
	runDoctor(ctx, b, d, []string{"--json"}, &out, &errw)
	var rows []struct {
		Agent string `json:"agent"`
		Pops  *struct {
			Allow []string `json:"allow"`
			Ask   []string `json:"ask"`
		} `json:"pops"`
	}
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		switch {
		case row.Agent == "master" && (row.Pops == nil || len(row.Pops.Allow) != 5 || len(row.Pops.Ask) != 1 || row.Pops.Ask[0] != "deploy"):
			t.Fatalf("master's pops: %+v", row.Pops)
		case row.Agent == "coder" && row.Pops != nil:
			t.Fatalf("coder pops nothing: %+v", row.Pops)
		}
	}
}

// A role that pops with no other role in roles.toml: "pops: none", and
// empty lists in JSON, never the silence of a role that does not pop
// (reviewer-codex).
func TestDoctorPopsNone(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(r), b.Project()) })
	path := filepath.Join(t.TempDir(), "roles.toml")
	if err := os.WriteFile(path, []byte("schema_version = 2\n[profiles.main]\nclient = \"claude-code\"\nprovider = \"anthropic\"\nmodel = \"claude-opus-5-5\"\noptions = { permission = \"manual\" }\n[roles.master]\nprofile = \"main\"\ntier = \"boot\"\npops = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Status(ctx, "master", "idle", "", bus.AgentIdent{Pane: "p-master", PID: 1, PIDStart: 1, Model: "claude-opus-5-5", Client: "claude-code", Provider: "anthropic"}); err != nil {
		t.Fatal(err)
	}
	d := modelcheck.DoctorDeps{
		Manifest:   func() (*rolecfg.Manifest, error) { return rolecfg.Load(path) },
		ProcStart:  func(int) (uint64, error) { return 1, nil },
		Cmdline:    func(int) ([]string, error) { return nil, errors.New("none") },
		Transcript: func(string) (usage.UsedModel, error) { return usage.UsedModel{}, errors.New("none") },
		Now:        time.Now,
	}
	var out, errw bytes.Buffer
	runDoctor(ctx, b, d, nil, &out, &errw)
	if !strings.Contains(out.String(), "pops: none; any other role is not covered") {
		t.Fatalf("text:\n%s%s", out.String(), errw.String())
	}
	out.Reset()
	runDoctor(ctx, b, d, []string{"--json"}, &out, &errw)
	var rows []struct {
		Pops *struct {
			Allow []string `json:"allow"`
			Ask   []string `json:"ask"`
		} `json:"pops"`
	}
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0].Pops == nil || rows[0].Pops.Allow == nil || rows[0].Pops.Ask == nil {
		t.Fatalf("json rows %+v %v: %s", rows, err, out.String())
	}
}

// foureyes r1 F1 (model-follow): doctor's configured model is the one the
// launch runs: a tier within its family (never the Claude row agy serves),
// a follow profile's followed id, a fallback launch's fallback model; none
// is drift.
func TestDoctorConfiguredAsTheLaunch(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(r), b.Project()) })
	path := filepath.Join(t.TempDir(), "roles.toml")
	manifest := "schema_version = 2\n[defaults]\nprofile = \"fam\"\n" +
		"[profiles.fam]\nclient = \"kimi-cli\"\nprovider = \"google\"\ntier = \"frontier\"\nfamily = \"gemini\"\n" +
		"[profiles.fol]\nclient = \"kimi-cli\"\nprovider = \"google\"\nmodel = \"gemini-4-hydrogen-high\"\nfollow = \"generation\"\n" +
		"[profiles.gone]\nclient = \"kimi-cli\"\nprovider = \"google\"\nmodel = \"gemini-4-helium-high\"\nfollow = \"generation\"\n" +
		"[profiles.fb]\nclient = \"kimi-cli\"\nprovider = \"other\"\nmodel = \"fb-model\"\n" +
		"[roles.coder]\ntier = \"boot\"\n[roles.foureyes]\ntier = \"boot\"\nprofile = \"fol\"\n" +
		"[roles.sentinel]\ntier = \"boot\"\nprofile = \"gone\"\nfallback_profiles = [\"fb\"]\n"
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	for agent, model := range map[string]string{"coder": "gemini-4-hydrogen-high", "foureyes": "gemini-4.1-hydrogen-high", "sentinel": "fb-model"} {
		if _, err := b.Status(ctx, agent, "idle", "", bus.AgentIdent{Pane: "p-" + agent, PID: 1, PIDStart: 1, Model: model, Client: "kimi-cli", Provider: "google"}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	tbl := &models.Table{Providers: map[string]*models.Provider{"google": {OK: true, ReadAt: now.UnixMilli(), Rows: []models.Row{
		{Provider: "google", ID: "claude-opus-5-5", Family: "anthropic", Tier: models.Frontier, Default: true},
		{Provider: "google", ID: "gemini-4-hydrogen-high", Tier: models.Frontier},
		{Provider: "google", ID: "gemini-4.1-hydrogen-high", Tier: models.Frontier},
	}}}}
	d := modelcheck.DoctorDeps{
		Manifest:   func() (*rolecfg.Manifest, error) { return rolecfg.Load(path) },
		ProcStart:  func(int) (uint64, error) { return 1, nil },
		Cmdline:    func(int) ([]string, error) { return nil, errors.New("none") },
		Transcript: func(string) (usage.UsedModel, error) { return usage.UsedModel{}, errors.New("none") },
		Now:        func() time.Time { return now },
		Table:      tbl,
		LaunchRisk: func(*rolecfg.Manifest, string, string, string) (string, error) { return "", nil },
	}
	rows, err := modelcheck.DoctorRows(ctx, b, d)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"coder": "gemini-4-hydrogen-high", "foureyes": "gemini-4.1-hydrogen-high", "sentinel": "fb-model"}
	if len(rows) != len(want) {
		t.Fatalf("%d rows: %+v", len(rows), rows)
	}
	for _, row := range rows {
		if row.Configured != want[row.Agent] || row.Verdict == "drift" || modelcheck.DoctorFails(row.Verdict) {
			t.Errorf("%s: configured %q verdict %q (%s), want %q and no drift or failure", row.Agent, row.Configured, row.Verdict, row.Why, want[row.Agent])
		}
	}
}

// model-follow step 3: doctor reads the records the launch reads: the
// person's yes to a new generation is the base, so the agent launched on it
// is configured, not drift.
func TestDoctorReadsTheModelYes(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(r), b.Project()) })
	path := filepath.Join(t.TempDir(), "roles.toml")
	manifest := "schema_version = 2\n[defaults]\nprofile = \"fol\"\n" +
		"[profiles.fol]\nclient = \"kimi-cli\"\nprovider = \"google\"\nmodel = \"gemini-4-hydrogen-high\"\nfollow = \"generation\"\n" +
		"[roles.foureyes]\ntier = \"boot\"\n"
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Status(ctx, "foureyes", "idle", "", bus.AgentIdent{Pane: "p-foureyes", PID: 1, PIDStart: 1, Model: "gemini-5-helium-high", Client: "kimi-cli", Provider: "google"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tbl := &models.Table{Providers: map[string]*models.Provider{"google": {OK: true, ReadAt: now.UnixMilli(), Rows: []models.Row{
		{Provider: "google", ID: "gemini-4-hydrogen-high", Tier: models.Frontier},
		{Provider: "google", ID: "gemini-5-helium-high", Tier: models.Frontier},
	}}}}
	d := modelcheck.DoctorDeps{
		Manifest:   func() (*rolecfg.Manifest, error) { return rolecfg.Load(path) },
		ProcStart:  func(int) (uint64, error) { return 1, nil },
		Cmdline:    func(int) ([]string, error) { return nil, errors.New("none") },
		Transcript: func(string) (usage.UsedModel, error) { return usage.UsedModel{}, errors.New("none") },
		Now:        func() time.Time { return now },
		Table:      tbl,
		LaunchRisk: func(*rolecfg.Manifest, string, string, string) (string, error) { return "", nil },
	}
	configured := func() string {
		t.Helper()
		rows, err := modelcheck.DoctorRows(ctx, b, d)
		if err != nil || len(rows) != 1 {
			t.Fatalf("rows %+v %v", rows, err)
		}
		return rows[0].Configured
	}
	if got := configured(); got != "gemini-4-hydrogen-high" {
		t.Fatalf("no yes: configured %q, want the floor held", got)
	}
	// The person's yes, as busmon's dialog writes it (step 4).
	if err := r.HSet(ctx, bus.ModelYesKey(b.Project(), "fol"), "id", "gemini-5-helium-high", "floor", "gemini-4-hydrogen-high", "by", "charlie").Err(); err != nil {
		t.Fatal(err)
	}
	if got := configured(); got != "gemini-5-helium-high" {
		t.Fatalf("with the yes: configured %q", got)
	}
}
