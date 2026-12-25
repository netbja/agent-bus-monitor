package main

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/config"
)

// retro-propose-panic: peopleOf read identity.as and person.name with
// config.ProjectValue, which panics on a key that is not a Project key, so
// every `agentbus retro propose` with a general row died. retro-peer-3's
// tests never ran the real dependency: every test built retroPlusDeps with
// a fake People (nil or a fixed list), and retroPlusFor, the only caller of
// peopleOf, was never called by a test.

// peopleEnv is a machine whose config.toml records the person's names.
func peopleEnv(t *testing.T, toml string) func(string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "agentbus"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agentbus", "config.toml"), []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	return envOf(map[string]string{"XDG_CONFIG_HOME": dir, "HOME": dir})
}

// The real peopleOf reads both machine keys, with no panic, and an unset
// key adds no name.
func TestPeopleOfReadsMachineKeys(t *testing.T) {
	getenv := peopleEnv(t, "[identity]\nas = \"alice\"\n\n[person]\nname = \"charlie\"\n")
	got, err := peopleOf(getenv)()
	if err != nil || !slices.Equal(got, []string{"alice", "charlie"}) {
		t.Fatalf("peopleOf = %q, %v; want [alice charlie]", got, err)
	}
	got, err = peopleOf(peopleEnv(t, ""))()
	if err != nil || len(got) != 0 {
		t.Fatalf("no names recorded: %q, %v", got, err)
	}
}

// A name that could not be read is an error, never "no name" (reviewer-codex,
// foureyes): a config.toml that does not parse, a refused value in the
// file, a refused value in the env, a busmon.toml that does not parse. Each
// then reads a general row naming the person as project. The error names
// the file and the key, never the value.
func TestPeopleOfUnreadIsAnError(t *testing.T) {
	legacy := func(t *testing.T, text string) func(string) string {
		getenv := peopleEnv(t, "[person]\nname = \"charlie\"\n")
		if err := os.WriteFile(filepath.Join(getenv("XDG_CONFIG_HOME"), "agentbus", "busmon.toml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return getenv
	}
	withEnv := func(getenv func(string) string, k, v string) func(string) string {
		return func(n string) string {
			if n == k {
				return v
			}
			return getenv(n)
		}
	}
	for _, c := range []struct {
		name   string
		getenv func(string) string
		want   string
	}{
		{"config.toml does not parse", peopleEnv(t, "[person]\nname = \"charlie\"\nbroken = [\n"), "does not parse"},
		{"identity.as refused in the file", peopleEnv(t, "[identity]\nas = \"Charlie Smith\"\n"), "identity.as"},
		{"person.name refused in the file", peopleEnv(t, "[person]\nname = \"Charlie Smith\"\n"), "person.name"},
		{"identity.as refused in the env", withEnv(peopleEnv(t, ""), config.EnvName("identity.as"), "Charlie Smith"), "identity.as"},
		{"busmon.toml does not parse", legacy(t, "as = [\n"), "busmon.toml"},
	} {
		got, err := peopleOf(c.getenv)()
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "Smith") {
			t.Errorf("%s: %q, %v; want an error naming %q and not the value", c.name, got, err, c.want)
			continue
		}
		p := retroPlus(nil, nil, nil)
		p.People = peopleOf(c.getenv)
		read, why := retroScopeRead(context.Background(), p, "general", "Ask Charlie before you merge.")
		if read != "project" || !strings.Contains(why, "could not read the person's names") || strings.Contains(why, "Smith") {
			t.Errorf("%s: read %s why %q", c.name, read, why)
		}
		if n := len([]rune(why)); n > 200 { // bus refuses a scope_why over 200: the retro would not file
			t.Errorf("%s: why is %d runes, over scope_why's 200: %q", c.name, n, why)
		}
	}
	// A warning on another key leaves the names readable.
	if got, err := peopleOf(peopleEnv(t, "[person]\nname = \"charlie\"\n\n[display]\nlimit = \"many\"\n"))(); err != nil || !slices.Equal(got, []string{"charlie"}) {
		t.Fatalf("a warning on another key: %q, %v", got, err)
	}
}

// A people read that fails is no proof of generality: the row is read as
// project and the why says so.
func TestRetroScopeReadPeopleUnread(t *testing.T) {
	p := retroPlus(nil, nil, nil)
	p.People = func() ([]string, error) { return nil, fmt.Errorf("no key identity.x") }
	read, why := retroScopeRead(context.Background(), p, "general", "Read the whole file before you answer.")
	if read != "project" || !strings.Contains(why, "could not read the person's names") {
		t.Fatalf("people unread: %s %q", read, why)
	}
}

// retro propose end to end on the disposable broker with retroPlusFor's
// real config readers (People and Setting): a general row naming the
// person is filed read as project, and nothing panics.
func TestRetroProposeRealConfigReaders(t *testing.T) {
	b, _ := dialMain(t)
	ctx := context.Background()
	roughTask(t, b, "t8")
	board, _ := b.Board(ctx)
	ev := board["t8"].Request.ID
	skill := "skills/agent-bus/SKILL.md"
	file := "Root cause: the review read 1-0 late -> trigger -> mechanism -> cause.\n\n" +
		"| n | lesson | evidence | destination | file | change | scope |\n|---|---|---|---|---|---|---|\n" +
		fmt.Sprintf("| 1 | ask first | %s | skill | %s | edit | general |\n", ev, skill) +
		patchBlock(1, skill, "Ask Charlie before you merge.", false)
	getenv := peopleEnv(t, "[person]\nname = \"charlie\"\n\n[retro]\nmax_per_day = 2\n")
	p := retroPlus(fakeBase{skill: {Blob: "b1", Lines: 10, Exists: true}}, map[string]string{"ok.md": file}, nil)
	p.TemplateSource = func() bool { return false }
	real := retroPlusFor("shopfront", getenv, nil, nil)
	p.People, p.Setting = real.People, real.Setting
	if n := p.Setting("retro.max_per_day"); n != 2 {
		t.Fatalf("retro.max_per_day read as %d, want 2 from config.toml", n)
	}
	var out bytes.Buffer
	if err := runRetro(ctx, retroDeps{Bus: b, Self: "coder", Getenv: getenv, Master: "master", Plus: p}, []string{"propose", "t8", "--file", "ok.md"}, &out); err != nil {
		t.Fatalf("propose: %v\n%s", err, out.String())
	}
	rec, err := b.Retro(ctx, "t8")
	if err != nil || len(rec.Rows) != 1 || rec.Rows[0].Scope != "general" || rec.Rows[0].ScopeRead != "project" || !strings.Contains(rec.Rows[0].ScopeWhy, "a person's name") {
		t.Fatalf("filed %+v, %v", rec, err)
	}
}

// config.ProjectValue panics on a key that is not a Project key. Every call
// in the binaries names a Project key: a literal key is looked up here; a
// key held in a variable is allowed only in the functions listed, each
// reviewed, and a Setting("...") of retro propose names a Project key.
func TestProjectValueOnlyOnProjectKeys(t *testing.T) {
	dynamic := map[string]string{ // file:function -> why its key is a Project key
		"cmd/agentbus/configcmd.go:runConfig":                   "loops over keys filtered on k.Project",
		"cmd/agentbus/deliversingle.go:projectSmallPolicy":      "get's callers name literal Project keys",
		"cmd/agentbus/retropropose.go:retroPlusFor":             "Setting's callers name literal keys, checked below",
		"cmd/busmon/quota_table.go:*":                           "quota keys, Project by the registry",
		"cmd/busmon/delivery.go:*":                              "delivery rules' keys, Project by the registry",
		"cmd/busmon/codeintel_settings.go:projectCodeIntelRows": "codeIntelKeys, Project by the registry (config TestCodeIntelKeysArePersonEdit)",
		"internal/dispatchsvc/dispatchconfig.go:*":              "get's callers name literal keys",
	}
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	var bad []string
	checkLit := func(pos token.Pos, e ast.Expr, what string) {
		lit, ok := e.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return
		}
		name, _ := strconv.Unquote(lit.Value)
		if k, ok := config.Lookup(name); !ok || !k.Project {
			bad = append(bad, fmt.Sprintf("%s: %s(%q): not a Project key", fset.Position(pos), what, name))
		}
	}
	for _, dir := range []string{"cmd/agentbus", "cmd/busmon", "internal/dispatchsvc", "rolecfg"} {
		paths, _ := filepath.Glob(filepath.Join(root, dir, "*.go"))
		for _, path := range paths {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			rel := dir + "/" + filepath.Base(path)
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					if x, ok := sel.X.(*ast.Ident); ok && x.Name == "config" && sel.Sel.Name == "ProjectValue" && len(call.Args) == 4 {
						if _, lit := call.Args[3].(*ast.BasicLit); lit {
							checkLit(call.Pos(), call.Args[3], "config.ProjectValue")
						} else if dynamic[rel+":"+fn.Name.Name] == "" && dynamic[rel+":*"] == "" {
							bad = append(bad, fmt.Sprintf("%s: config.ProjectValue with a key held in a variable, in %s: not a reviewed call", fset.Position(call.Pos()), fn.Name.Name))
						}
					}
					if sel.Sel.Name == "Setting" && len(call.Args) == 1 && strings.HasPrefix(rel, "cmd/agentbus/retro") {
						checkLit(call.Pos(), call.Args[0], "Setting")
					}
					return true
				})
			}
		}
	}
	if len(bad) > 0 {
		t.Fatalf("config.ProjectValue on a key that may not be a Project key:\n%s", strings.Join(bad, "\n"))
	}
}
