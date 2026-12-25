package rolecfg

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The shipped manifest moved to schema 2 (specialist roles spec, part C):
// every role launches exactly as it did in schema 1 (testdata/roles.v1.toml
// is the last schema-1 manifest). Only the summary line a schema-2 dry run
// adds ("profile=… client=…") differs, and master's derived rules are equal.
func TestShippedManifestMigrationKeepsEveryLaunch(t *testing.T) {
	// A launch folder that is no repository: no guardrail denies, which read
	// the folder's git (claude-bp §2.4, TestLaunchGuardrailDenies).
	withLaunchDir(t, t.TempDir())
	v1, err := Load(repoPath(t, "rolecfg/testdata/roles.v1.toml"))
	if err != nil {
		t.Fatal(err)
	}
	v2, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if v2.SchemaVersion != 2 {
		t.Fatalf("roles.toml schema %d", v2.SchemaVersion)
	}
	// Roles added since schema 1 come after its own, which keep their order.
	if len(v2.roleOrder) < len(v1.roleOrder) || !reflect.DeepEqual(v1.roleOrder, v2.roleOrder[:len(v1.roleOrder)]) {
		t.Fatalf("roles %v, were %v", v2.roleOrder, v1.roleOrder)
	}
	env := []string{"AGENT_LAUNCH_DRYRUN=1", "AGENTBUS_REPO=" + repoPath(t, "."), "HOME=" + t.TempDir(), "PATH=/usr/bin:/bin"}
	dry := func(m *Manifest, role string) string {
		var out, errw bytes.Buffer
		if err := Launch(m, role, "demo", env, &out, &errw, nil); err != nil {
			t.Fatalf("%s: %v (%s)", role, err, errw.String())
		}
		var keep []string
		for _, l := range strings.Split(out.String(), "\n") {
			if !strings.HasPrefix(l, "profile=") {
				keep = append(keep, strings.ReplaceAll(l, repoPath(t, "rolecfg/testdata/roles.v1.toml"), "<manifest>"))
			}
		}
		return strings.ReplaceAll(strings.Join(keep, "\n"), repoPath(t, "roles.toml"), "<manifest>")
	}
	// master pops every role: one more rule per role added since (an ask for a
	// role popped only through the person, an allow otherwise), plus its own
	// relaunch rules (masterUpRules), nothing else.
	r1, _ := v1.LaunchRules("master")
	r2, _ := v2.LaunchRules("master")
	want := r1
	want.Allow = nil
	for _, rule := range r1.Allow { // the spawn rules; the retire rules follow them all
		if strings.HasPrefix(rule, "Bash(agentbus pop ") {
			want.Allow = append(want.Allow, rule)
		}
	}
	want.Ask = append([]string{}, r1.Ask...)
	for _, role := range v2.roleOrder[len(v1.roleOrder):] {
		p, err := v2.Resolve(role)
		if err != nil {
			t.Fatal(err)
		}
		if p.Approval == "person" {
			want.Ask = append(want.Ask, PopRules(role)...)
		} else {
			want.Allow = append(want.Allow, PopRules(role)...)
		}
	}
	for _, role := range v2.roleOrder { // a pop's end for every pop (pop-auto-retire §6)
		if role != "master" && v2.RoleTier(role) == "pop" {
			want.Allow = append(want.Allow, RetireRule(role))
		}
	}
	want.Allow = append(want.Allow, masterUpRules...)
	want.Deny = append(append(append([]string{}, r1.Deny...), reloadAsDeny...), configDeny...)
	if !reflect.DeepEqual(want, r2) {
		t.Fatalf("master's rules %+v, want %+v", r2, want)
	}
	gate := false // the role at hand's check_gate (claude-bp §1.1): its Stop is turn stop
	settings := func(r ToolRules) string {
		// every Claude Code launch (timon-deny-tools), then the rtk forms (tools-t0)
		r.Deny = append(append(slices.Clone(r.Deny), CrossSessionDenies...), rtkPatternForms(r.Deny)...) // withoutPush drops the any-command forms
		r.Ask = append(slices.Clone(r.Ask), rtkPatternForms(r.Ask)...)
		s, err := settingsJSON(r, gatedHooks(newEnv(env), gate), false)
		if err != nil {
			t.Fatal(err)
		}
		return ShellJoin([]string{s})
	}
	// sentinel gains exactly the reload rule (lifecycle part C), nothing else.
	s1, _ := v1.LaunchRules("sentinel")
	s2, _ := v2.LaunchRules("sentinel")
	wantS := s1
	wantS.Allow = append(append([]string{}, s1.Allow...), "Bash(agentbus reload *)")
	wantS.Deny = append(append(append(append([]string{}, s1.Deny...), reloadAsDeny...), configDeny...), DeliverDeny...)
	if !reflect.DeepEqual(wantS, s2) {
		t.Fatalf("sentinel's rules %+v, want %+v", s2, wantS)
	}
	for _, role := range v1.roleOrder {
		gate = v2.CheckGate(role)
		// The push denies (guardrail-push-deny) follow delivers, which
		// schema 1 has not: pinned in pushdeny_test.go, left out here.
		a, b := withoutPush(dry(v1, role)), withoutPush(dry(v2, role))
		// Every role gains exactly the shared --as deny (busmon-reload-deny)
		// and, but docs, the deliver denies (forge-delivery); docs the deliver
		// allow; master and sentinel also their checked rules above.
		o1, _ := v1.LaunchRules(role)
		o2, _ := v2.ProjectLaunchRules(role, "demo") // what the dry launch in demo carries
		switch role {
		case "master", "sentinel":
		default:
			wantO := o1
			wantO.Deny = append(append(append([]string{}, o1.Deny...), reloadAsDeny...), configDeny...)
			if role == "docs" {
				wantO.Allow = append(append([]string{}, o1.Allow...), "Bash(agentbus deliver *)")
			} else {
				wantO.Deny = append(wantO.Deny, DeliverDeny...)
				if role == "security" { // its own denies (security-denies), pinned in TestSecurityDenies
					wantO.Deny = append(wantO.Deny, "Bash(git push*)", "Bash(git commit*)", "Bash(git reset*)",
						"Bash(redis-cli*)", "Bash(curl*)", "Bash(wget*)")
				}
				wantO.Deny = append(wantO.Deny, DeliverProjectDenies("demo")...)
			}
			wantO.Deny = append(wantO.Deny, NotifyProjectDenies("demo")...)
			wantO.Deny = append(wantO.Deny, CreateDenies("demo")...)
			if role == "security" { // its exact review allows (security-allow-rules), pinned in TestSecurityAllowRules
				own, _ := v2.LaunchRules("security")
				wantO.Allow = append(append([]string{}, o1.Allow...), own.Allow...)
			}
			if role == "foureyes" { // its own status and verdicts, pinned in TestStatusAllowIsOwnStatusOnly and TestVerdictAllowIsOwnVerdictOnly
				wantO.Allow = append(append([]string{}, o1.Allow...), StatusAllow(role), VerdictAllow(role))
			}
			if role == "security" { // its boot reads' --project spelling, added at launch (security-boot-allow)
				for _, read := range BootReads(role) {
					wantO.Allow = append(wantO.Allow, "Bash(agentbus --project demo "+read+")")
				}
			}
			if role == "foureyes" || role == "security" { // and its spelling after --project, added at launch
				wantO.Allow = append(wantO.Allow, StatusProjectAllow(role, "demo"))
			}
			if role == "foureyes" {
				wantO.Allow = append(wantO.Allow, VerdictProjectAllow(role, "demo"))
			}
			if !reflect.DeepEqual(wantO, o2) {
				t.Fatalf("%s's rules %+v, want %+v", role, o2, wantO)
			}
		}
		if !o1.Empty() {
			a = strings.Replace(a, settings(o1), settings(o2), 1)
		}
		// The person: master starts in auto (master-auto-default), and every
		// other Claude Code role but security and infra too (roles-auto-mode).
		for _, from := range []string{"acceptEdits", "bypassPermissions"} {
			a = strings.Replace(a, "--permission-mode "+from, "--permission-mode auto", 1)
		}
		if role == "security" { // and security since security-auto (the person, bus 1797194747240-0)
			a = strings.Replace(a, "--permission-mode manual", "--permission-mode auto", 1)
		}
		// The person: --effort medium on the Opus profiles (opus56-effort-medium,
		// TestShippedOpusProfilesPinMediumEffort).
		if p, err := v2.Resolve(role); err != nil {
			t.Fatal(err)
		} else if p.Model == "opus" {
			a = strings.Replace(a, " --name ", " --effort medium --name ", 1)
		}
		if a != b {
			t.Errorf("%s launches differently:\nschema 1: %s\nschema 2: %s", role, a, b)
		}
	}
}

// withoutPush is a dry launch line without its push denies and their rtk
// forms.
// The forms that run any command go with them, from every list: whether a
// list takes them depends on the push denies there; pinned in
// TestLaunchRTKDenies and TestRTKRunnerOptionsAndNesting.
func withoutPush(s string) string {
	for _, d := range claudePush() {
		s = strings.ReplaceAll(s, `, "`+d+`"`, "")
	}
	return s
}
