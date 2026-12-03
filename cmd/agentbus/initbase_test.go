package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// aheadRepo is initRepo with origin's main at its first commit and each
// branch of ahead that many commits past it.
func aheadRepo(t *testing.T, p string, ahead map[string]int) string {
	t.Helper()
	dir := initRepo(t, p, "", "")
	gitAt(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	for b, n := range ahead {
		gitAt(t, dir, "checkout", "-q", "-b", "work-"+b, "main")
		for i := 0; i < n; i++ {
			gitAt(t, dir, "commit", "-q", "--allow-empty", "-m", b)
		}
		gitAt(t, dir, "update-ref", "refs/remotes/origin/"+b, "HEAD")
		gitAt(t, dir, "checkout", "-q", "main")
	}
	return dir
}

// initBaseRun runs agentbus init with a real template and the base read from
// it, as liveInitDeps reads it.
func initBaseRun(t *testing.T, b *bus.Bus, dir, tplDir string, terminal bool, in string) (int, string, string) {
	t.Helper()
	env := map[string]string{"HOME": t.TempDir(), "AGENTBUS_PROJECTS_DIR": tplDir}
	getenv := func(k string) string { return env[k] }
	var out, errw bytes.Buffer
	d := initDeps{Repo: dir, Getenv: getenv,
		Host:     func() (initHost, error) { return &recHost{Host: fake.New()}, nil },
		Roles:    func() ([]string, error) { return []string{"master", "architect"}, nil },
		Base:     func() (string, error) { b, _, err := forge.ProjectDeliveryBase(getenv, b.Project()); return b, err },
		Terminal: func() bool { return terminal }, In: strings.NewReader(in)}
	code := runInit(context.Background(), b, d, nil, &out, &errw)
	return code, out.String(), errw.String()
}

func writeBaseTemplate(t *testing.T, tplDir, p, dir string) string {
	t.Helper()
	path := filepath.Join(tplDir, p+".toml")
	if err := os.WriteFile(path, []byte("name = \""+p+"\"\nworking_dir = \""+dir+"\"\n\n[[tabs]]\nname = \"master\"\ncommand = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// delivery-base-ui §5: init asks on a terminal when development branches are
// ahead of the base and the template names none; the choice list is built
// from the candidates found, a name outside it asks again, the typed name is
// written, and the onboarding directive names the base it resolves.
func TestInitAsksTheDeliveryBase(t *testing.T) {
	b, _ := bustest.Open(t)
	knownProject(t, b)
	p := b.Project()
	tplDir := t.TempDir()

	// Two ahead, a name outside the list, then develop.
	dir := aheadRepo(t, p, map[string]int{"dev": 3, "develop": 1})
	tpl := writeBaseTemplate(t, tplDir, p, dir)
	code, out, errw := initBaseRun(t, b, dir, tplDir, true, "main\ndevelop\n")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if strings.Count(out, "deliver to which? [dev/develop/no]") != 2 || !strings.Contains(out, "origin/dev is 3 commits ahead of main, origin/develop 1") ||
		!strings.Contains(out, "main is not one of dev, develop") {
		t.Fatalf("the question:\n%s", out)
	}
	if body, _ := os.ReadFile(tpl); !strings.Contains(string(body), "[delivery]\nbase = \"develop\"\n") {
		t.Fatalf("template:\n%s", body)
	}
	if ds := architectDirectives(t, b); len(ds) == 0 || !strings.Contains(ds[len(ds)-1].Message, ", base develop, ") {
		t.Fatalf("directive %+v", ds)
	}
	if es, err := b.AuditLast(context.Background(), 1); err != nil || len(es) != 1 || es[0].Action != "delivery-base" || es[0].Detail != "none → develop" || es[0].Typed != "yes" {
		t.Fatalf("audit %+v %v", es, err)
	}
	// Three ahead: the list names all three; development is written.
	dir = aheadRepo(t, p, map[string]int{"dev": 2, "develop": 2, "development": 5})
	tpl = writeBaseTemplate(t, tplDir, p, dir)
	if code, out, errw = initBaseRun(t, b, dir, tplDir, true, "development\n"); code != 0 || !strings.Contains(out, "deliver to which? [dev/develop/development/no]") {
		t.Fatalf("three: %d %s\n%s", code, errw, out)
	}
	if body, _ := os.ReadFile(tpl); !strings.Contains(string(body), "base = \"development\"") {
		t.Fatalf("template:\n%s", body)
	}
	// One ahead: yes writes it; no (or anything else) keeps the base and says how.
	dir = aheadRepo(t, p, map[string]int{"dev": 4})
	tpl = writeBaseTemplate(t, tplDir, p, dir)
	if code, out, _ = initBaseRun(t, b, dir, tplDir, true, "no\n"); code != 0 || !strings.Contains(out, "origin/dev is 4 commits ahead of main: deliver to dev? [yes/no]") ||
		!strings.Contains(out, "agentbus delivery-base dev") {
		t.Fatalf("no: %d\n%s", code, out)
	}
	if body, _ := os.ReadFile(tpl); strings.Contains(string(body), "[delivery]") {
		t.Fatal("no wrote")
	}
	if ds := architectDirectives(t, b); !strings.Contains(ds[len(ds)-1].Message, ", base main, ") {
		t.Fatalf("kept main: %+v", ds[len(ds)-1])
	}
	if code, _, _ = initBaseRun(t, b, dir, tplDir, true, "yes\n"); code != 0 {
		t.Fatal(code)
	}
	if body, _ := os.ReadFile(tpl); !strings.Contains(string(body), "base = \"dev\"") {
		t.Fatalf("yes:\n%s", body)
	}
	// A base in the template: nothing asked.
	if _, out, _ = initBaseRun(t, b, dir, tplDir, true, ""); strings.Contains(out, "deliver to") {
		t.Fatalf("asked with a base:\n%s", out)
	}
	// Without a terminal: the line, nothing asked, nothing written.
	tpl = writeBaseTemplate(t, tplDir, p, dir)
	if _, out, _ = initBaseRun(t, b, dir, tplDir, false, "yes\n"); strings.Contains(out, "[yes/no]") || !strings.Contains(out, "origin/dev is 4 commits ahead of main: agentbus delivery-base dev, or busmon's For you") {
		t.Fatalf("no terminal:\n%s", out)
	}
	if body, _ := os.ReadFile(tpl); strings.Contains(string(body), "[delivery]") {
		t.Fatal("written without a terminal")
	}
}

// agentbus start's line for a new template (§5): each candidate ahead named,
// nothing asked; none with a base in the template or nothing ahead.
func TestStartBaseLine(t *testing.T) {
	tplDir := t.TempDir()
	env := map[string]string{"HOME": t.TempDir(), "AGENTBUS_PROJECTS_DIR": tplDir}
	getenv := func(k string) string { return env[k] }
	ctx := context.Background()
	dir := aheadRepo(t, "demo", map[string]int{"dev": 2})
	writeBaseTemplate(t, tplDir, "demo", dir)
	if got := startBaseLine(ctx, getenv, "demo", dir); got != "origin/dev is ahead of main: agentbus delivery-base dev, or busmon's For you" {
		t.Errorf("one: %q", got)
	}
	two := aheadRepo(t, "demo", map[string]int{"dev": 2, "develop": 1})
	if got := startBaseLine(ctx, getenv, "demo", two); got != "origin/dev, origin/develop are ahead of main: agentbus delivery-base <branch>, or busmon's For you" {
		t.Errorf("two: %q", got)
	}
	if got := startBaseLine(ctx, getenv, "demo", aheadRepo(t, "demo", nil)); got != "" {
		t.Errorf("none ahead: %q", got)
	}
	if err := os.WriteFile(filepath.Join(tplDir, "demo.toml"), []byte("name = \"demo\"\n[delivery]\nbase = \"main\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := startBaseLine(ctx, getenv, "demo", two); got != "" {
		t.Errorf("a base in the template: %q", got)
	}
}
