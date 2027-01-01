package config

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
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
	// Slots is how many runs go at once there, 0 for what the node computes
	// from its own size (auto, the default).
	Slots int
	Line  int // its [nodes.<name>] header
}

// LocalNode is this machine, for run --cap --on: no node has its name.
const LocalNode = "local"

// ValidNodeName is a project's name rule, without LocalNode.
func ValidNodeName(name string) bool { return validName(name) && name != LocalNode }

// ValidSSH is what ssh may be given as a host: one word, never an option.
func ValidSSH(v string) bool {
	return v != "" && !strings.HasPrefix(v, "-") && !strings.ContainsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// ValidNodeDir is a folder on a node: absolute, or under its home.
func ValidNodeDir(v string) bool {
	return !strings.ContainsFunc(v, unicode.IsControl) && (filepath.IsAbs(v) || v == "~" || strings.HasPrefix(v, "~/"))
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
			if !ValidNodeName(name) {
				warn("nodes."+name, n.Line, "not a valid node name")
				bad[name] = true
			}
		}
		v, isText := leaves[leaf].(string)
		refuse := func(why string) { warn(leaf, lines[leaf], why); bad[name] = true }
		switch {
		case key == "slots":
			s, why := fileSlots(leaves[leaf])
			if why != "" || s == "off" {
				refuse("want \"auto\" or a whole number above 0")
			} else if s != Auto {
				n.Slots, _ = strconv.Atoi(s.(string))
			}
		case key != "ssh" && key != "dir":
			refuse("unknown key")
		case !isText:
			refuse("want a string")
		case key == "ssh":
			if !ValidSSH(v) {
				refuse("want what ssh is given, such as \"user@box\" or a name of ~/.ssh/config")
			}
			n.SSH = v
		default:
			if !ValidNodeDir(v) {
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

// AddNode adds n's table to the config.toml at path, by the person: agentbus
// node add alone calls it, which refuses an agent. It must read back as n.
func AddNode(path string, n Node) error {
	unlock, err := lockFile(path)
	if err != nil {
		return err
	}
	defer unlock()
	text, old, err := readForEdit(path)
	if err != nil {
		return err
	}
	at := "nodes." + n.Name
	for k := range old {
		if k == at || strings.HasPrefix(k, at+".") {
			return fmt.Errorf("[%s] is already in config.toml", at)
		}
	}
	str := func(v string) string { l, _ := literal(&Key{Kind: String}, v); return l }
	edited := setLine(text, at+".ssh", str(n.SSH))
	if n.Dir != "" {
		edited = setLine(edited, at+".dir", str(n.Dir))
	}
	if n.Slots > 0 {
		edited = setLine(edited, at+".slots", strconv.Itoa(n.Slots))
	}
	got, err := leavesOf(edited)
	if err != nil {
		return errNotReadBack
	}
	for k := range got {
		if strings.HasPrefix(k, at+".") {
			delete(got, k)
		}
	}
	i := slices.IndexFunc(parseText(path, "config.toml", edited).nodes, func(m Node) bool { m.Line = n.Line; return m == n })
	if i < 0 || !reflect.DeepEqual(old, got) {
		return errNotReadBack
	}
	return writeAtomic(path, edited)
}

// RemoveNode removes [nodes.<name>] from the config.toml at path, by the
// person (agentbus node remove); every other byte is kept.
func RemoveNode(path, name string) error {
	if !validName(name) {
		return fmt.Errorf("invalid node name %q", name)
	}
	return removeTable(path, "nodes."+name)
}
