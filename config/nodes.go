package config

import (
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// The machines a capped command may run on (spec
// docs/superpowers/specs/2026-12-31-remote-nodes-design.md §8): one
// [nodes.<name>] table each in config.toml, the person's. As an [llm.<name>]
// endpoint, a node is read whole or not at all.

// Node is one [nodes.<name>] table that passed every rule.
type Node struct {
	Name string
	SSH  string // what ssh is given: user@host, or a name of ~/.ssh/config
	Dir  string // agentbus's folder on the node, "" its default
	Line int    // its [nodes.<name>] header
}

// Nodes is the file's valid nodes, in the file's order.
func (f *File) Nodes() []Node {
	if f == nil {
		return nil
	}
	return append([]Node(nil), f.nodes...)
}

// Nodes is config.toml's valid nodes.
func (r Resolver) Nodes() []Node {
	var out []Node
	for _, f := range r.Files {
		out = append(out, f.Nodes()...)
	}
	return out
}

// loadNodes reads the nodes.* leaves of config.toml into f: each node whole,
// or dropped with a warning per problem at its line.
func (f *File) loadNodes(leaves map[string]any, lines map[string]int, headers map[string]int) {
	warn := func(key string, line int, why string) {
		f.Warnings = append(f.Warnings, Warning{File: f.Label, Line: line, Key: key, Msg: why + "; node ignored"})
	}
	var keys []string
	for leaf := range leaves {
		if strings.HasPrefix(leaf, "nodes.") {
			keys = append(keys, leaf)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if lines[keys[i]] != lines[keys[j]] {
			return lines[keys[i]] < lines[keys[j]]
		}
		return keys[i] < keys[j]
	})
	nodes, bad := map[string]*Node{}, map[string]bool{}
	var names []string
	for _, leaf := range keys {
		name, key, ok := strings.Cut(strings.TrimPrefix(leaf, "nodes."), ".")
		if !ok {
			warn(leaf, lines[leaf], "a node is a table: [nodes.<name>]")
			continue
		}
		n := nodes[name]
		if n == nil {
			n = &Node{Name: name, Line: headers["nodes."+name]}
			nodes[name] = n
			names = append(names, name)
			if !validName(name) {
				warn("nodes."+name, n.Line, "not a valid node name")
				bad[name] = true
			}
		}
		v, isText := leaves[leaf].(string)
		refuse := func(why string) { warn(leaf, lines[leaf], why); bad[name] = true }
		switch {
		case key != "ssh" && key != "dir":
			refuse("unknown key")
		case !isText:
			refuse("want a string")
		case key == "ssh":
			if v == "" || strings.HasPrefix(v, "-") || strings.ContainsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
				refuse("want what ssh is given, such as \"user@box\" or a name of ~/.ssh/config")
			}
			n.SSH = v
		default:
			if strings.ContainsFunc(v, unicode.IsControl) || !filepath.IsAbs(v) && v != "~" && !strings.HasPrefix(v, "~/") {
				refuse("want an absolute folder on the node, or one under ~/")
			}
			n.Dir = v
		}
	}
	for _, name := range names {
		n := nodes[name]
		if n.SSH == "" && !bad[name] {
			warn("nodes."+name, n.Line, "no ssh")
			continue
		}
		if !bad[name] {
			f.nodes = append(f.nodes, *n)
		}
	}
}
