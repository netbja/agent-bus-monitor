package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A node is read whole or not at all, and each problem is said at its line.
func TestNodes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`[nodes.zed]
ssh = "me@zed"
[nodes.box]
ssh = "box"
dir = "~/ab"
[nodes.option]
ssh = "-oProxyCommand=x"
[nodes.space]
ssh = "a b"
[nodes.empty]
ssh = ""
[nodes.none]
dir = "/srv/ab"
[nodes.Bad]
ssh = "x"
[nodes.folder]
ssh = "x"
dir = "relative"
[nodes.extra]
ssh = "x"
password = "hunter2"
[nodes.number]
ssh = 3
[nodes]
flat = "x"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	f := Load(path, "config.toml")
	want := []Node{{Name: "zed", SSH: "me@zed", Line: 1}, {Name: "box", SSH: "box", Dir: "~/ab", Line: 3}}
	if got := f.Nodes(); !reflect.DeepEqual(got, want) {
		t.Errorf("nodes %+v, want %+v", got, want)
	}
	var said []string
	for _, w := range f.Warnings {
		if strings.Contains(w.String(), "hunter2") {
			t.Errorf("a value is said: %s", w)
		}
		said = append(said, w.Key)
	}
	wantSaid := []string{"nodes.option.ssh", "nodes.space.ssh", "nodes.empty.ssh", "nodes.Bad", "nodes.folder.dir", "nodes.extra.password", "nodes.number.ssh", "nodes.flat", "nodes.none"}
	if !reflect.DeepEqual(said, wantSaid) {
		t.Errorf("warnings %q, want %q\n%v", said, wantSaid, f.Warnings)
	}
	if got := (Resolver{Files: []*File{nil, f}}).Nodes(); len(got) != 2 {
		t.Errorf("the resolver's nodes: %+v", got)
	}
}
