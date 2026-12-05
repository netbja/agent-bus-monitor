package rolecfg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Auto mode off for the folder ([start] auto = false, onboarding-hardening
// §5.2): every value of every builtin client's options, lowered or left as
// the table says, and no lowered profile holds a value elevated() reports.
func TestLoweredEveryValue(t *testing.T) {
	for _, c := range []struct {
		client, key string
		in, want    map[string]string // value in -> value after ("" = no option)
	}{
		{"claude-code", "permission", nil, map[string]string{
			"": "", "default": "default", "manual": "manual", "plan": "plan",
			"auto": "default", "acceptEdits": "default", "dontAsk": "default", "bypassPermissions": "default"}},
		{"codex", "approval", nil, map[string]string{"": "", "on-request": "on-request", "never": "on-request"}},
		{"codex", "sandbox", nil, map[string]string{"": "", "read-only": "read-only", "workspace-write": "workspace-write", "danger-full-access": "workspace-write"}},
		{"codex", "reviewer", nil, map[string]string{"": "", "user": "user", "auto_review": ""}},
		{"codex", "reviewer_rules", nil, map[string]string{"on": "on", "off": "off"}},
		{"kimi-cli", "permission", nil, map[string]string{"": "", "default": "default", "plan": "plan", "yolo": "", "auto": ""}},
		{"grok", "permission", nil, map[string]string{
			"": "", "default": "default", "plan": "plan",
			"acceptEdits": "default", "auto": "default", "dontAsk": "default", "bypassPermissions": "default"}},
		{"agy", "permission", nil, map[string]string{"": "", "default": "default", "plan": "plan", "accept-edits": "", "auto": "", "skip": ""}},
		{"agy", "sandbox", nil, map[string]string{"true": "true"}},
	} {
		for in, want := range c.want {
			opts := map[string]string{}
			if in != "" {
				opts[c.key] = in
			}
			p := Profile{Client: c.client, Options: opts}
			got := lowered(p)
			if v := got.Options[c.key]; v != want {
				t.Errorf("%s %s=%q lowered to %q, want %q", c.client, c.key, in, v, want)
			}
			if el := elevated(got, ToolRules{}); el != "" {
				t.Errorf("%s %s=%q lowered still reports elevated %s", c.client, c.key, in, el)
			}
			if in != "" && p.Options[c.key] != in {
				t.Errorf("%s %s=%q: lowering changed the manifest's own options", c.client, c.key, in)
			}
		}
	}
	// Every value at once: agy skip without its sandbox, Codex all three.
	for _, p := range []Profile{
		{Client: "codex", Options: map[string]string{"sandbox": "danger-full-access", "approval": "never", "reviewer": "auto_review"}},
		{Client: "agy", Options: map[string]string{"permission": "skip"}},
	} {
		if el := elevated(lowered(p), ToolRules{}); el != "" {
			t.Errorf("%s %v lowered still elevated: %s", p.Client, p.Options, el)
		}
	}
	// An adapter client is left as it is: its options are its own.
	ad := Profile{Client: "my-adapter", Options: map[string]string{"permission": "bypassPermissions"}}
	if lowered(ad).Options["permission"] != "bypassPermissions" {
		t.Error("an adapter's options were rewritten")
	}
}

// StartAuto reads the project template's [start] auto: absent (no template,
// no table, no key) is today's launch, true; a template that does not decode
// or an auto that is not a boolean is an error, never a guess.
func TestStartAuto(t *testing.T) {
	dir := t.TempDir()
	env := func(k string) string {
		if k == "AGENTBUS_PROJECTS_DIR" {
			return dir
		}
		return ""
	}
	if auto, err := StartAuto(env, "demo"); err != nil || !auto {
		t.Fatalf("no template: %v %v", auto, err)
	}
	for body, want := range map[string]bool{
		"name = \"demo\"\n":                        true,
		"name = \"demo\"\n[start]\n":               true,
		"name = \"demo\"\n[start]\nauto = true\n":  true,
		"name = \"demo\"\n[start]\nauto = false\n": false,
	} {
		must(t, os.WriteFile(filepath.Join(dir, "demo.toml"), []byte(body), 0o644))
		if auto, err := StartAuto(env, "demo"); err != nil || auto != want {
			t.Errorf("%q: %v %v, want %v", body, auto, err, want)
		}
	}
	for _, body := range []string{"name = \"demo\"\n[start]\nauto = \"no\"\n", "name = \n"} {
		must(t, os.WriteFile(filepath.Join(dir, "demo.toml"), []byte(body), 0o644))
		if _, err := StartAuto(env, "demo"); err == nil || !strings.Contains(err.Error(), "demo.toml") {
			t.Errorf("%q: %v, want an error naming the template", body, err)
		}
	}
}

// End to end: a launch of a project whose template says auto = false runs
// the client in its ask mode, says so, and announces nothing elevated; the
// same profile with auto absent launches as today.
func TestLaunchLowersUnderAutoOff(t *testing.T) {
	f := newLaunchFixture(t)
	projects := filepath.Join(f.root, "projects")
	must(t, os.MkdirAll(projects, 0o755))
	f.env = append(f.env, "AGENTBUS_PROJECTS_DIR="+projects)
	m := f.config("claude-code", "", "", "[profiles.main.options]\npermission = \"bypassPermissions\"")
	_, errOut, err := f.launch(m, "coder")
	if err != nil || !strings.Contains(strings.Join(f.execed, " "), "--permission-mode bypassPermissions") || !strings.Contains(errOut, "elevated permission=bypassPermissions") {
		t.Fatalf("no template: %v %q %s", err, f.execed, errOut)
	}
	must(t, os.WriteFile(filepath.Join(projects, "demo.toml"), []byte("name = \"demo\"\n[start]\nauto = false\n"), 0o644))
	_, errOut, err = f.launch(m, "coder")
	if err != nil {
		t.Fatal(err, errOut)
	}
	if args := strings.Join(f.execed, " "); strings.Contains(args, "--permission-mode") {
		t.Fatalf("auto off still passes a permission mode: %s", args)
	}
	if strings.Contains(errOut, "elevated") || !strings.Contains(errOut, "auto mode is off for this folder") {
		t.Fatalf("auto off, stderr: %s", errOut)
	}
	m = f.config("codex", "", "", "[profiles.main.options]\nsandbox = \"danger-full-access\"\napproval = \"never\"\nreviewer = \"auto_review\"")
	if _, errOut, err = f.launch(m, "coder"); err != nil {
		t.Fatal(err, errOut)
	}
	args := strings.Join(f.execed, " ")
	if !strings.Contains(args, "--sandbox workspace-write --ask-for-approval on-request") || strings.Contains(args, "auto_review") || strings.Contains(errOut, "elevated") {
		t.Fatalf("codex under auto off: %s\n%s", args, errOut)
	}
	must(t, os.WriteFile(filepath.Join(projects, "demo.toml"), []byte("name = \"demo\"\n[start]\nauto = 0\n"), 0o644))
	if _, _, err = f.launch(m, "coder"); err == nil || !strings.Contains(err.Error(), "demo.toml") {
		t.Fatalf("an unreadable [start]: %v", err)
	}
}
