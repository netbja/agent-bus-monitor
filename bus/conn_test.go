package bus

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Who asks for the Redis client itself, or makes a Conn over its own, outside the
// tests: the snapshot of the broker, setup's users and passwords, and the
// tests' helpers. A rule on a project's data goes through the broker interface. And
// no signature that bus exports has the client but these two (broker-interface §8, step 4).
func TestWhoHoldsTheRedisClient(t *testing.T) {
	var asks, exported []string
	err := filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != ".." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || filepath.ToSlash(p) == "../scripts/redis-to-sqlite") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("..", p)
		rel = filepath.ToSlash(rel)
		if filepath.Dir(rel) == "bus" {
			exported = append(exported, exportsRedisClient(f)...)
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if s, ok := call.Fun.(*ast.SelectorExpr); ok && (s.Sel.Name == "Redis" && len(call.Args) == 0 || s.Sel.Name == "OnRedis") {
				asks = append(asks, rel+" "+s.Sel.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(asks)
	slices.Sort(exported)
	if want := []string{
		"backup/host.go Redis",
		"cmd/agentbus/setupcmd.go OnRedis",
		"internal/bustest/bustest.go OnRedis",
		"internal/bustest/bustest.go Redis",
		"internal/cmdtest/backupworld.go OnRedis",
		"internal/cmdtest/reusedproject.go OnRedis",
		"setup/rotateusers.go OnRedis",
	}; !reflect.DeepEqual(slices.Compact(asks), want) {
		t.Errorf("the client is asked for in\n%s\nwant\n%s", strings.Join(slices.Compact(asks), "\n"), strings.Join(want, "\n"))
	}
	if want := []string{"OnRedis", "Redis"}; !reflect.DeepEqual(exported, want) {
		t.Errorf("exported with *redis.Client: %v, want %v", exported, want)
	}
}

// exportsRedisClient is the exported functions, methods, variables and fields of f
// whose type has redis.Client.
func exportsRedisClient(f *ast.File) []string {
	has := func(n ast.Node) (found bool) {
		ast.Inspect(n, func(n ast.Node) bool {
			if s, ok := n.(*ast.SelectorExpr); ok && s.Sel.Name == "Client" {
				if x, ok := s.X.(*ast.Ident); ok && x.Name == "redis" {
					found = true
				}
			}
			return !found
		})
		return found
	}
	var out []string
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Name.IsExported() && has(d.Type) {
				out = append(out, d.Name.Name)
			}
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.ValueSpec:
					if s.Type != nil && s.Names[0].IsExported() && has(s.Type) {
						out = append(out, s.Names[0].Name)
					}
				case *ast.TypeSpec:
					st, ok := s.Type.(*ast.StructType)
					if !ok {
						if s.Name.IsExported() && has(s.Type) {
							out = append(out, s.Name.Name)
						}
						continue
					}
					for _, field := range st.Fields.List {
						if has(field.Type) && (len(field.Names) == 0 || slices.ContainsFunc(field.Names, (*ast.Ident).IsExported)) {
							out = append(out, s.Name.Name+"'s field")
						}
					}
				}
			}
		}
	}
	return out
}

// A broker has one name however it was given, and it never says who logs in.
func TestBrokerOf(t *testing.T) {
	for _, c := range []struct{ url, host, want string }{
		{"", "vdr", "tcp vdr:6380 db0"},
		{"redis://vdr:6380", "", "tcp vdr:6380 db0"},
		{"redis://vdr:6380", "other", "tcp vdr:6380 db0"},
		{"", "redis://pat:s3cret@vdr:6380/2", "tcp vdr:6380 db2"},
		{"rediss://vdr:6380", "", "tcp vdr:6380 db0 tls"},
		{"unix:///run/redis.sock", "", "unix /run/redis.sock db0"},
	} {
		got, err := BrokerOf(func(k string) string { return map[string]string{"REDIS_URL": c.url, "REDIS_PASSWORD": "pw"}[k] }, c.host)
		if err != nil || got != c.want {
			t.Errorf("%q %q: %q %v, want %q", c.url, c.host, got, err, c.want)
		}
	}
	if got, err := BrokerOf(func(string) string { return "" }, "http://x"); err == nil {
		t.Errorf("not a Redis URL: %q", got)
	}
}

// A connection says who it logs in as and which broker it reaches; one made over
// a client of the caller's says the same, but for the address it reached.
func TestConnSaysWhereItGoes(t *testing.T) {
	b := dialTest(t)
	over := OnRedis(b.r)
	if over.Broker() != b.conn.Broker() || over.Username() != "" || over.PeerAddr() != "" || over.Redis() != b.r {
		t.Errorf("%q %q %q", over.Broker(), over.Username(), over.PeerAddr())
	}
	c, err := Connect("")
	if err != nil {
		t.Fatal(err)
	}
	other, err := Open(c, b.project)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Agents(t.Context()); err == nil {
		t.Error("a bus of a closed connection still reads")
	}
}
