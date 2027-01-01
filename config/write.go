package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/netbja/agent-bus-monitor/internal/files"
)

// busmon's settings page writes config.toml (spec
// docs/superpowers/specs/2026-11-01-busmon-config-page-mockups.md, "Where and
// how a change is written"): one key at a time, the smallest edit, checked by
// the key's own file rule and read back before anything reaches the disk.

// RefusedError is a value the key's own file rule refuses: a reader would
// ignore it, so it is never written. Why is the rule's words.
type RefusedError struct {
	Key, Why string
}

func (e *RefusedError) Error() string { return e.Key + ": " + e.Why }

// NotParsingError is a config.toml that does not parse (a hand edit in
// progress): nothing is written to it. Line is 0 when unknown; the parser's
// message is never kept, it can quote the file.
type NotParsingError struct {
	Line int
}

func (e *NotParsingError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("config.toml does not parse (line %d): fix it by hand first", e.Line)
	}
	return "config.toml does not parse: fix it by hand first"
}

// errNotReadBack: the edit would not read back as exactly that change (a
// form the line edit cannot reach, such as an inline table).
var errNotReadBack = errors.New("this change cannot be made safely here: config.toml writes the key in a form the page cannot edit; edit the file by hand")

// Set writes key = v in the config.toml at path: the key's own line replaced,
// or the key added under its [table] (the table appended when missing), every
// other byte kept. v is the key's kind's Go value (a time.Duration for a
// duration). The value must pass the key's file rule, and the edited text
// must read back with that one change before it is written (a temporary file
// renamed over the old one, 0600 in a 0700 directory).
func Set(path, name string, v any) error { return set(path, name, v, false, nil) }

// SetAsPerson is Set by the person: it also writes a PersonEdit key
// (board.wip_limit). busmon's settings page alone calls it
// (TestOnlyBusmonWritesAsThePerson); a PersonOnly key stays refused.
func SetAsPerson(path, name string, v any) error { return set(path, name, v, true, nil) }

// Guard judges a write of config.toml under its lock: before is the file as
// it is then, after as the edit makes it; an error refuses the write.
type Guard func(before, after *File) error

// SetAsPersonGuarded is SetAsPerson with guard run under the file's lock, on
// the file as read there: a check that holds through the write, whatever
// another writer did since the caller last read it (reviewer-codex on
// quota-table-build: busmon's quota order).
func SetAsPersonGuarded(path, name string, v any, guard Guard) error {
	return set(path, name, v, true, guard)
}

// UnsetAsPersonGuarded is UnsetAsPerson with guard run as SetAsPersonGuarded
// runs it.
func UnsetAsPersonGuarded(path, name string, guard Guard) error {
	return unset(path, name, true, guard)
}

// lockFile takes config.toml's write lock, an exclusive flock on its
// directory (no file of its own: the directory holds only what it did):
// every writer here holds it from its read to its write, so a guarded
// write's check sees the file it replaces.
func lockFile(path string) (func(), error) {
	path, err := target(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, errors.New("the config directory cannot be created")
	}
	f, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil, errors.New("config.toml's lock cannot be opened")
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, errors.New("config.toml's lock cannot be taken")
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// personEditRefusal is Set's and Unset's refusal of a PersonEdit key.
func personEditRefusal(name string) error {
	return fmt.Errorf("%s: the person's own setting: set it in busmon (Shift+C) or config.toml", name)
}

// SetProjectAsPerson is SetAsPerson of project's own value of a Project key,
// its [project.<project>] line, the one ProjectValue reads for that project
// alone (code-intel-busmon-toggle). busmon's settings page alone calls it
// (TestOnlyBusmonWritesAsThePerson).
func SetProjectAsPerson(path, project, name string, v any) error {
	k, line, err := projectLeaf(project, name)
	if err != nil {
		return err
	}
	return setLeaf(path, k, name, line, v, true, nil)
}

// UnsetProjectAsPerson removes project's own value of a Project key: the
// machine's applies again for it (SetProjectAsPerson's pair).
func UnsetProjectAsPerson(path, project, name string) error {
	k, line, err := projectLeaf(project, name)
	if err != nil {
		return err
	}
	return unsetLeaf(path, k, name, line, true, nil)
}

// projectLeaf is name's key and its line's name in project's table, or why
// neither can be written: a project name the file's rule refuses, an
// unknown key, a key with no per-project value.
func projectLeaf(project, name string) (*Key, string, error) {
	if !validName(project) {
		return nil, "", fmt.Errorf("%q: not a project name", project)
	}
	k, ok := Lookup(name)
	switch {
	case !ok:
		return nil, "", fmt.Errorf("%s: not a setting", name)
	case !k.Project:
		return nil, "", fmt.Errorf("%s: has no per-project value", name)
	}
	return k, "project." + project + "." + name, nil
}

func set(path, name string, v any, asPerson bool, guard Guard) error {
	k, ok := Lookup(name)
	if !ok {
		return fmt.Errorf("%s: not a setting", name)
	}
	return setLeaf(path, k, name, name, v, asPerson, guard)
}

// setLeaf writes v as k's value on the line named line (name itself, or its
// [project.<p>] line), under name's refusals.
func setLeaf(path string, k *Key, name, line string, v any, asPerson bool, guard Guard) error {
	if k.PersonOnly {
		return fmt.Errorf("%s: the person's own setting: edit config.toml yourself", name)
	}
	if k.PersonEdit && !asPerson {
		return personEditRefusal(name)
	}
	if s, ok := v.(string); ok && k.canon != nil {
		v = k.canon(s) // the one form, written as every reader compares it
	}
	lit, err := literal(k, v)
	if err != nil {
		return err
	}
	want, why := k.file(decodeLiteral(lit))
	if why != "" {
		return &RefusedError{Key: name, Why: why}
	}
	if path == "" {
		return errors.New("no config directory: neither XDG_CONFIG_HOME nor HOME is set")
	}
	unlock, err := lockFile(path)
	if err != nil {
		return err
	}
	defer unlock()
	text, old, err := readForEdit(path)
	if err != nil {
		return err
	}
	edited := setLine(text, line, lit)
	got, err := leavesOf(edited)
	if err != nil {
		return errNotReadBack
	}
	expect := cloneLeaves(old)
	expect[line] = nil // compared through the rule below
	if !sameExcept(expect, got, line) {
		return errNotReadBack
	}
	if v2, why := k.file(got[line]); why != "" || !reflect.DeepEqual(v2, want) {
		return errNotReadBack
	}
	if guard != nil {
		if err := guard(parseText(path, "config.toml", text), parseText(path, "config.toml", edited)); err != nil {
			return err
		}
	}
	return writeAtomic(path, edited)
}

// Unset removes key's line from the config.toml at path, every other byte
// kept; an absent key or file is no edit at all.
func Unset(path, name string) error { return unset(path, name, false, nil) }

// UnsetAsPerson is Unset by the person (SetAsPerson's pair).
func UnsetAsPerson(path, name string) error { return unset(path, name, true, nil) }

func unset(path, name string, asPerson bool, guard Guard) error {
	k, ok := Lookup(name)
	if !ok {
		return fmt.Errorf("%s: not a setting", name)
	}
	return unsetLeaf(path, k, name, name, asPerson, guard)
}

// unsetLeaf removes the line named line (name itself, or its
// [project.<p>] line), under name's refusals.
func unsetLeaf(path string, k *Key, name, line string, asPerson bool, guard Guard) error {
	if k.PersonOnly {
		return fmt.Errorf("%s: the person's own setting: edit config.toml yourself", name)
	}
	if k.PersonEdit && !asPerson {
		return personEditRefusal(name)
	}
	if path == "" {
		return errors.New("no config directory: neither XDG_CONFIG_HOME nor HOME is set")
	}
	unlock, err := lockFile(path)
	if err != nil {
		return err
	}
	defer unlock()
	text, old, err := readForEdit(path)
	if err != nil {
		return err
	}
	if _, set := old[line]; !set {
		return nil
	}
	lines := strings.SplitAfter(text, "\n")
	at, found := scanKeys(lines).key[line]
	if !found {
		return errNotReadBack
	}
	edited := strings.Join(append(lines[:at:at], lines[at+1:]...), "")
	got, err := leavesOf(edited)
	if err != nil {
		return errNotReadBack
	}
	expect := cloneLeaves(old)
	delete(expect, line)
	if !reflect.DeepEqual(expect, got) {
		return errNotReadBack
	}
	if guard != nil {
		if err := guard(parseText(path, "config.toml", text), parseText(path, "config.toml", edited)); err != nil {
			return err
		}
	}
	return writeAtomic(path, edited)
}

// literal is v as TOML writes it for k: a duration as its "5m" string (what
// fileDuration reads), anything else through the TOML encoder.
func literal(k *Key, v any) (string, error) {
	if k.Kind == Duration {
		d, ok := v.(time.Duration)
		if !ok {
			return "", &RefusedError{Key: k.Name, Why: "want a duration"}
		}
		v = Format(d)
	}
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(map[string]any{"v": v}); err != nil {
		return "", &RefusedError{Key: k.Name, Why: "not a " + k.Kind.String()}
	}
	lit := strings.TrimSpace(b.String())
	if !strings.HasPrefix(lit, "v = ") {
		return "", &RefusedError{Key: k.Name, Why: "not a " + k.Kind.String()}
	}
	return strings.TrimPrefix(lit, "v = "), nil
}

// decodeLiteral is lit as a reader decodes it (int64, float64, string, bool).
func decodeLiteral(lit string) any {
	var m map[string]any
	if _, err := toml.Decode("v = "+lit, &m); err != nil {
		return nil
	}
	return m["v"]
}

// readForEdit is the file's text and its decoded leaves; an absent file is
// empty, one that does not parse is refused.
func readForEdit(path string) (string, map[string]any, error) {
	if path == "" {
		return "", nil, errors.New("no config directory: neither XDG_CONFIG_HOME nor HOME is set")
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", map[string]any{}, nil
	}
	if err != nil {
		return "", nil, errors.New("config.toml cannot be read")
	}
	leaves, err := leavesOf(string(data))
	if err != nil {
		var pe toml.ParseError
		line := 0
		if errors.As(err, &pe) {
			line = pe.Position.Line
		}
		return "", nil, &NotParsingError{Line: line}
	}
	return string(data), leaves, nil
}

func leavesOf(text string) (map[string]any, error) {
	var raw map[string]any
	if _, err := toml.Decode(text, &raw); err != nil {
		return nil, err
	}
	out := map[string]any{}
	flatten("", raw, out)
	return out, nil
}

func cloneLeaves(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// sameExcept reports whether got holds exactly expect's keys, with expect's
// values for all but name.
func sameExcept(expect, got map[string]any, name string) bool {
	if len(expect) != len(got) {
		return false
	}
	for k, v := range expect {
		g, ok := got[k]
		if !ok || k != name && !reflect.DeepEqual(v, g) {
			return false
		}
	}
	return true
}

// keyScan is where each `key = …` line and each [table] header is, as
// keyLines reads them, by index into the file's lines.
type keyScan struct {
	key     map[string]int // dotted key -> its line
	header  map[string]int // table -> its [table] line
	lastKey map[string]int // table -> its last key's line
}

func scanKeys(lines []string) keyScan {
	sc := keyScan{key: map[string]int{}, header: map[string]int{}, lastKey: map[string]int{}}
	table := ""
	for i, line := range lines {
		s := strings.TrimSpace(line)
		switch {
		case s == "" || strings.HasPrefix(s, "#"):
		case strings.HasPrefix(s, "[["):
			table = strings.TrimSpace(strings.Trim(s, "[]"))
		case strings.HasPrefix(s, "["):
			if end := strings.Index(s, "]"); end > 0 {
				table = strings.TrimSpace(s[1:end])
				if _, seen := sc.header[table]; !seen {
					sc.header[table] = i
				}
			}
		default:
			eq := strings.Index(s, "=")
			if eq <= 0 {
				continue
			}
			key := strings.Trim(strings.TrimSpace(s[:eq]), `"'`)
			if table != "" {
				key = table + "." + key
			}
			sc.key[key] = i
			sc.lastKey[table] = i
		}
	}
	return sc
}

// setLine is text with name's line set to lit: its own line replaced (its
// indentation and key kept), else a line added after its table's last key,
// else its table appended.
func setLine(text, name, lit string) string {
	var lines []string
	if text != "" {
		lines = strings.SplitAfter(text, "\n")
		if lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	}
	sc := scanKeys(lines)
	if at, ok := sc.key[name]; ok {
		line := lines[at]
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		body := strings.TrimSpace(line)
		eq := strings.Index(body, "=")
		keyText := strings.TrimSpace(body[:eq])
		lines[at] = indent + keyText + " = " + lit + trailingComment(body[eq+1:]) + "\n"
		return strings.Join(lines, "")
	}
	dot := strings.LastIndex(name, ".")
	if dot < 0 { // a top-level key (dev): after the last top-level key, else above everything
		at := 0
		if last, ok := sc.lastKey[""]; ok {
			at = last + 1
			if !strings.HasSuffix(lines[last], "\n") {
				lines[last] += "\n"
			}
		}
		out := append(append(append([]string{}, lines[:at]...), name+" = "+lit+"\n"), lines[at:]...)
		return strings.Join(out, "")
	}
	table, leaf := name[:dot], name[dot+1:]
	if hdr, ok := sc.header[table]; ok {
		at := hdr
		if last, ok := sc.lastKey[table]; ok && last > hdr {
			at = last
		}
		if !strings.HasSuffix(lines[at], "\n") {
			lines[at] += "\n"
		}
		out := append(append(append([]string{}, lines[:at+1]...), leaf+" = "+lit+"\n"), lines[at+1:]...)
		return strings.Join(out, "")
	}
	out := strings.Join(lines, "")
	if out != "" {
		if !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += "\n"
	}
	return out + "[" + table + "]\n" + leaf + " = " + lit + "\n"
}

// trailingComment is the comment after a value, with the blanks before it
// ("" when none): the first '#' outside a basic or literal string.
func trailingComment(value string) string {
	var quote byte
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case quote == '"' && c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#':
			j := i
			for j > 0 && (value[j-1] == ' ' || value[j-1] == '\t') {
				j--
			}
			return strings.TrimRight(value[j:], "\r\n")
		}
	}
	return ""
}

// target is the file an edit of path writes: a symlinked config.toml
// (dotfiles) is followed so the link stays one; an absent file is path
// itself, and a dangling link is refused rather than replaced.
func target(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err == nil {
		return real, nil
	}
	if fi, lerr := os.Lstat(path); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("config.toml is a symlink to a missing file: fix the link by hand first")
	}
	if errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	return "", errors.New("config.toml cannot be read")
}

// writeAtomic writes text to path (its symlink's target) through
// files.WriteAtomic: a crash leaves the old file or the new one. The directory
// is made here first, for its own error.
func writeAtomic(path, text string) error {
	path, err := target(path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return errors.New("the config directory cannot be created")
	}
	if err := files.WriteAtomic(path, []byte(text)); err != nil {
		return errors.New("config.toml cannot be written")
	}
	return nil
}

// RemoveProject removes project's [project.<project>] tables from the
// config.toml at path (projects delete, quota settings step 2): each section
// whose header is project.<project> or under it, to the next header; every
// other byte kept. A dotted key elsewhere naming it is removed too. An
// absent file or table is no edit; the edit must read back with only those
// leaves gone.
func RemoveProject(path, project string) error {
	if !validName(project) {
		return fmt.Errorf("invalid project name %q", project)
	}
	return removeTable(path, "project."+project)
}

// removeTable removes the table name and those under it.
func removeTable(path, name string) error {
	if path == "" {
		return errors.New("no config directory: neither XDG_CONFIG_HOME nor HOME is set")
	}
	unlock, err := lockFile(path)
	if err != nil {
		return err
	}
	defer unlock()
	text, old, err := readForEdit(path)
	if err != nil {
		return err
	}
	prefix := name + "."
	has := false
	for k := range old {
		if strings.HasPrefix(k, prefix) {
			has = true
		}
	}
	if !has {
		return nil
	}
	lines := strings.SplitAfter(text, "\n")
	var kept []string
	table, drop := "", false
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "[") && !strings.HasPrefix(s, "[[") {
			if end := strings.Index(s, "]"); end > 0 {
				table = strings.TrimSpace(s[1:end])
				drop = table == name || strings.HasPrefix(table, prefix)
			}
		}
		if drop {
			continue
		}
		if eq := strings.Index(s, "="); eq > 0 && !strings.HasPrefix(s, "#") && !strings.HasPrefix(s, "[") {
			key := strings.Trim(strings.TrimSpace(s[:eq]), `"'`)
			if table != "" {
				key = table + "." + key
			}
			if strings.HasPrefix(key, prefix) {
				continue
			}
		}
		kept = append(kept, line)
	}
	edited := strings.Join(kept, "")
	got, err := leavesOf(edited)
	if err != nil {
		return errNotReadBack
	}
	expect := cloneLeaves(old)
	for k := range expect {
		if strings.HasPrefix(k, prefix) {
			delete(expect, k)
		}
	}
	if !reflect.DeepEqual(expect, got) {
		return errNotReadBack
	}
	return writeAtomic(path, edited)
}
