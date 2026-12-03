package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

type dbFixture struct {
	env    map[string]string
	tpl    string
	audits []bus.AuditEntry
	tty    bool
	anc    string
}

func newDBFixture(t *testing.T) *dbFixture {
	t.Helper()
	xdg := t.TempDir()
	dir := filepath.Join(xdg, "agentbus", "projects")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f := &dbFixture{env: map[string]string{"XDG_CONFIG_HOME": xdg, "HOME": t.TempDir()}, tpl: filepath.Join(dir, "demo.toml"), tty: true}
	if err := os.WriteFile(f.tpl, []byte("name = \"demo\"\nworking_dir = \"/w\"\n\n[[tabs]]\nname = \"coder\"\ncommand = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *dbFixture) run(t *testing.T, in string, args ...string) (string, string, int) {
	t.Helper()
	var out, errw bytes.Buffer
	d := deliveryBaseDeps{Getenv: func(k string) string { return f.env[k] },
		Ancestor: func(context.Context) (string, error) {
			if f.anc != "" {
				return f.anc, nil
			}
			return "", nil
		},
		IsTTY: func() bool { return f.tty }, In: strings.NewReader(in),
		Audit: func(e bus.AuditEntry) { f.audits = append(f.audits, e) }}
	code := runDeliveryBase(context.Background(), d, "demo", args, &out, &errw)
	return out.String(), errw.String(), code
}

func (f *dbFixture) body(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.tpl)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// delivery-base-ui §3: with no argument it prints the effective base and its
// source; a change shows the diff and writes only on a typed yes, then the
// audit line follows.
func TestDeliveryBaseCommand(t *testing.T) {
	f := newDBFixture(t)
	out, _, code := f.run(t, "")
	if code != 0 || out != "demo delivers to main (default)\n" {
		t.Fatalf("show: %d %q", code, out)
	}
	before := f.body(t)
	out, _, code = f.run(t, "no\n", "dev")
	if code != 1 || !strings.Contains(out, "+[delivery]") || !strings.Contains(out, "+base = \"dev\"") || !strings.Contains(out, "nothing changed") || f.body(t) != before || len(f.audits) != 0 {
		t.Fatalf("no: %d\n%s", code, out)
	}
	out, errw, code := f.run(t, "yes\n", "dev")
	if code != 0 || !strings.Contains(f.body(t), "[delivery]\nbase = \"dev\"\n") {
		t.Fatalf("yes: %d %s\n%s", code, errw, out)
	}
	if len(f.audits) != 1 || f.audits[0].Action != "delivery-base" || f.audits[0].Target != "demo" || f.audits[0].Detail != "none → dev" ||
		f.audits[0].Outcome != bus.AuditOK || f.audits[0].Typed != "yes" || f.audits[0].Actor != "person" {
		t.Fatalf("audit %+v", f.audits)
	}
	if out, _, _ = f.run(t, ""); out != "demo delivers to dev (template "+f.tpl+")\n" {
		t.Fatalf("show after: %q", out)
	}
	if out, _, code = f.run(t, "", "dev"); code != 0 || !strings.Contains(out, "already") || len(f.audits) != 1 {
		t.Fatalf("the same base: %d %q", code, out)
	}
	if err := os.WriteFile(filepath.Join(f.env["XDG_CONFIG_HOME"], "agentbus", "config.toml"), []byte("[identity]\nas = \"charlie\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, code = f.run(t, "yes\n", "--unset"); code != 0 || strings.Contains(f.body(t), "[delivery]") || len(f.audits) != 2 ||
		f.audits[1].Detail != "dev → none" || f.audits[1].Actor != "charlie" {
		t.Fatalf("unset: %d %+v\n%s", code, f.audits, f.body(t))
	}
}

// The guard: refused from an agent (its env, or its ancestry) and without a
// terminal, writing nothing; bad arguments are a usage error.
func TestDeliveryBaseCommandRefusals(t *testing.T) {
	f := newDBFixture(t)
	before := f.body(t)
	f.env["AGENT_BUS_AGENT"] = "coder"
	if _, errw, code := f.run(t, "yes\n", "dev"); code != 1 || !strings.Contains(errw, "agent") {
		t.Errorf("from an agent's env: %d %q", code, errw)
	}
	delete(f.env, "AGENT_BUS_AGENT")
	f.anc = "coder"
	if _, errw, code := f.run(t, "yes\n", "dev"); code != 1 || !strings.Contains(errw, "coder") {
		t.Errorf("under an agent: %d %q", code, errw)
	}
	f.anc = ""
	f.tty = false
	if _, errw, code := f.run(t, "yes\n", "dev"); code != 1 || !strings.Contains(errw, "terminal") {
		t.Errorf("no terminal: %d %q", code, errw)
	}
	f.tty = true
	for _, args := range [][]string{{"a..b"}, {"dev", "main"}, {"--unset", "dev"}, {"--yes", "dev"}} {
		if _, _, code := f.run(t, "yes\n", args...); code == 0 {
			t.Errorf("%v accepted", args)
		}
	}
	if f.body(t) != before || len(f.audits) != 0 {
		t.Fatal("a refusal wrote")
	}
	// Showing is anyone's.
	f.env["AGENT_BUS_AGENT"] = "coder"
	if _, _, code := f.run(t, ""); code != 0 {
		t.Errorf("show from an agent: %d", code)
	}
}
