package rolecfg

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
	"golang.org/x/sys/unix"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
)

// The one writer of a template's [delivery] base (delivery-base-ui §3). Only
// the person's process calls it: agentbus delivery-base, busmon's settings
// row and For-you offer, agentbus init. No agent and no service does.

// DeliveryBasePlan is one change of a project's base, planned on the
// template's bytes: what the person sees as a diff before saying yes.
type DeliveryBasePlan struct {
	Project, Path string
	Old, New      string // the base before and after; "" none
	Before, After []byte
}

// Changes: the plan writes something.
func (p DeliveryBasePlan) Changes() bool { return !bytes.Equal(p.Before, p.After) }

// Diff is the plan as a line diff of the template: the lines it removes and
// adds between the ones it keeps ("" when nothing changes).
func (p DeliveryBasePlan) Diff() string {
	if !p.Changes() {
		return ""
	}
	a, b := splitLines(p.Before), splitLines(p.After)
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", p.Path, p.Path)
	fmt.Fprintf(&out, "@@ line %d @@\n", pre+1)
	for _, l := range a[pre : len(a)-suf] {
		out.WriteString("-" + strings.TrimSuffix(l, "\n") + "\n")
	}
	for _, l := range b[pre : len(b)-suf] {
		out.WriteString("+" + strings.TrimSuffix(l, "\n") + "\n")
	}
	return out.String()
}

// SetDeliveryBase sets project's base to base, "" removing it, and returns
// the base it had: PlanDeliveryBase then ApplyDeliveryBase.
func SetDeliveryBase(env func(string) string, project, base string) (old string, err error) {
	p, err := PlanDeliveryBase(env, project, base)
	if err != nil {
		return "", err
	}
	if err := ApplyDeliveryBase(p); err != nil {
		return "", err
	}
	return p.Old, nil
}

// PlanDeliveryBase plans setting project's base, writing nothing. It refuses
// a base that is not a branch name, a project with no template, a template
// that does not decode, a base held other than as a [delivery] table's base
// line (a dotted key, an inline table: edit those by hand), and an edit that
// does not read back as the new base with every other value unchanged.
func PlanDeliveryBase(env func(string) string, project, base string) (DeliveryBasePlan, error) {
	if !bus.ValidName(project) {
		return DeliveryBasePlan{}, fmt.Errorf("invalid project name %q", project)
	}
	if base != "" && !config.ValidBranchName(base) {
		return DeliveryBasePlan{}, fmt.Errorf("%q is not a valid branch name", base)
	}
	path := TemplatePath(env, project)
	before, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return DeliveryBasePlan{}, fmt.Errorf("%s: no template for %s: agentbus init or start writes it first", path, project)
	}
	if err != nil {
		return DeliveryBasePlan{}, err
	}
	old, _, err := DeliveryBaseFile(path)
	if err != nil {
		return DeliveryBasePlan{}, err
	}
	after, err := editDeliveryBase(before, base)
	if err != nil {
		return DeliveryBasePlan{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := readsBack(before, after, base); err != nil {
		return DeliveryBasePlan{}, fmt.Errorf("%s: the edit does not read back right, nothing written: %w", path, err)
	}
	return DeliveryBasePlan{Project: project, Path: path, Old: old, New: base, Before: before, After: after}, nil
}

// ApplyDeliveryBase writes p, under the projects directory's lock, only
// while the template still holds the bytes p was planned on: the previous
// bytes kept as <p>.toml.prev (one copy, each write replaces it), the new
// ones written to a temp file in the same directory, synced, and renamed over
// the template with its mode kept. A plan with no change writes nothing.
func ApplyDeliveryBase(p DeliveryBasePlan) error {
	if !p.Changes() {
		return nil
	}
	path, err := filepath.EvalSymlinks(p.Path) // a linked template: its target written, the link kept
	if err != nil {
		return err
	}
	unlock, err := lockDir(filepath.Dir(p.Path)) // the projects directory's, as WriteTemplate's: one lock whatever the link
	if err != nil {
		return err
	}
	defer unlock()
	return applyLocked(p, path)
}

// applyLocked is ApplyDeliveryBase's write, its lock held.
func applyLocked(p DeliveryBasePlan, path string) error {
	cur, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(cur, p.Before) {
		return fmt.Errorf("%s changed since the diff was shown: nothing written, look again", p.Path)
	}
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	mode := st.Mode().Perm()
	if err := writeAtomic(path+".prev", p.Before, mode); err != nil {
		return err
	}
	return writeAtomic(path, p.After, mode)
}

// lockDir holds an exclusive flock on dir until the returned func.
func lockDir(dir string) (func(), error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock %s: %w", dir, err)
	}
	return func() { unix.Flock(int(f.Fd()), unix.LOCK_UN); f.Close() }, nil
}

// writeAtomic writes data to path through a synced temp file renamed over it.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	return writeThrough(path, data, mode, os.Rename)
}

// writeThrough writes data to a synced temporary file beside path, and
// publishes it with publish(temporary, path).
func writeThrough(path string, data []byte, mode os.FileMode, publish func(from, to string) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name) // gone after the rename; the leftover of a failure otherwise
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return publish(name, path)
}

var (
	tableHeaderRE    = regexp.MustCompile(`^\s*\[`)
	deliveryHeaderRE = regexp.MustCompile(`^\s*\[\s*delivery\s*\]\s*(#.*)?$`)
	baseLineRE       = regexp.MustCompile(`^\s*base\s*=`)
	keyLineRE        = regexp.MustCompile(`^\s*[^\s#\[]`)
)

// editDeliveryBase is the line edit (a var: a test forces a bad one). It
// replaces the base line of the [delivery] table, or inserts the table after
// the top-level keys, before the first table, as TemplateTeam renders it, so
// an unedited template stays what regenerate writes; base "" removes the
// line, and the table when nothing but blank lines is left in it.
var editDeliveryBase = func(b []byte, base string) ([]byte, error) {
	lines := splitLines(b)
	if len(lines) > 0 && !strings.HasSuffix(lines[len(lines)-1], "\n") {
		lines[len(lines)-1] += "\n"
	}
	firstTable, head, end, baseAt := len(lines), -1, len(lines), -1
	for i, l := range lines {
		if !tableHeaderRE.MatchString(l) {
			continue
		}
		if firstTable == len(lines) {
			firstTable = i
		}
		if head >= 0 && end == len(lines) {
			end = i
		}
		if deliveryHeaderRE.MatchString(strings.TrimSuffix(l, "\n")) {
			if head >= 0 {
				return nil, errors.New("[delivery] twice")
			}
			head = i
		}
	}
	if head >= 0 {
		for i := head + 1; i < end; i++ {
			if baseLineRE.MatchString(lines[i]) {
				baseAt = i
				break
			}
		}
	}
	var tpl map[string]any
	if err := toml.Unmarshal(b, &tpl); err != nil {
		return nil, err
	}
	if _, has := tpl["delivery"]; has && head < 0 {
		return nil, errors.New("[delivery] is not a table of its own (a dotted key or an inline table): edit it by hand")
	}
	if d, ok := tpl["delivery"].(map[string]any); ok && d["base"] != nil && baseAt < 0 {
		return nil, errors.New("[delivery] base is not on a line of its own: edit it by hand")
	}
	line := "base = " + templateJSONString(base) + "\n"
	var out []string
	switch {
	case base != "" && baseAt >= 0:
		out = append(append(append(out, lines[:baseAt]...), line), lines[baseAt+1:]...)
	case base != "" && head >= 0:
		out = append(append(append(out, lines[:head+1]...), line), lines[head+1:]...)
	case base != "":
		last := -1
		for i := 0; i < firstTable; i++ {
			if keyLineRE.MatchString(lines[i]) {
				last = i
			}
		}
		if last < 0 {
			out = append(append(out, "[delivery]\n", line, "\n"), lines...)
		} else {
			out = append(append(append(out, lines[:last+1]...), "\n", "[delivery]\n", line), lines[last+1:]...)
		}
	case baseAt < 0:
		return b, nil
	default:
		empty := true
		for i := head + 1; i < end; i++ {
			if i != baseAt && strings.TrimSpace(lines[i]) != "" {
				empty = false
			}
		}
		if !empty {
			out = append(append(out, lines[:baseAt]...), lines[baseAt+1:]...)
			break
		}
		from := head
		if end == len(lines) && from > 0 && strings.TrimSpace(lines[from-1]) == "" {
			from-- // the table was last: its blank line before goes with it
		}
		out = append(append(out, lines[:from]...), lines[end:]...)
	}
	return []byte(strings.Join(out, "")), nil
}

// readsBack: after decodes, its base is base, and every other value of the
// template is what it was.
func readsBack(before, after []byte, base string) error {
	var a, b map[string]any
	if err := toml.Unmarshal(before, &a); err != nil {
		return err
	}
	if err := toml.Unmarshal(after, &b); err != nil {
		return err
	}
	got, _ := b["delivery"].(map[string]any)
	if s, _ := got["base"].(string); s != base {
		return fmt.Errorf("base reads %q, want %q", s, base)
	}
	if !reflect.DeepEqual(withoutBase(a), withoutBase(b)) {
		return errors.New("a value other than the base changed")
	}
	return nil
}

// withoutBase is m with [delivery] base left out, and the table too when
// nothing else is in it.
func withoutBase(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	if d, ok := out["delivery"].(map[string]any); ok {
		rest := map[string]any{}
		for k, v := range d {
			if k != "base" {
				rest[k] = v
			}
		}
		if len(rest) == 0 {
			delete(out, "delivery")
		} else {
			out["delivery"] = rest
		}
	}
	return out
}

// splitLines splits b after each newline, the last line kept without one.
func splitLines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	return strings.SplitAfter(string(b), "\n")[:strings.Count(string(b), "\n")+boolInt(!bytes.HasSuffix(b, []byte("\n")))]
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TemplateKept is what a template rewrite keeps of the file it replaces: its
// [delivery] base and its [start] table.
type TemplateKept struct {
	Base  string
	Start StartTable
}

// WriteTemplate writes the template at path whole, as bootstrap does on a
// new project or a team change (agentbus roles template --write), under the
// projects directory's lock that ApplyDeliveryBase takes: render gets the
// base the file holds then ("" none), so a base set before is kept, and a
// base plan made before is refused at its apply, the bytes having changed
// (reviewer-codex on delivery-base-ui-build r1). A base that does not decode
// is never dropped: refused, nothing written. The file is 0644, written
// through a synced temp file renamed over it (a link's target). render gets
// the file's [start] table too (onboarding-hardening §3.1), kept the same
// way; one that does not decode is refused, nothing written.
func WriteTemplate(path string, render func(kept TemplateKept) (string, error)) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	unlock, err := lockDir(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer unlock()
	base, _, err := DeliveryBaseFile(path)
	if err != nil {
		return err
	}
	start, err := StartFile(path)
	if err != nil {
		return err
	}
	text, err := render(TemplateKept{Base: base, Start: start})
	if err != nil {
		return err
	}
	target := path
	if t, err := filepath.EvalSymlinks(path); err == nil {
		target = t
	}
	return writeAtomic(target, []byte(text), 0o644)
}

// CreateTemplate writes the template of a project that has none, under the
// same lock, and never replaces: the file is published by a hard link, which
// the system refuses when anything has that name, a link to nothing included.
// So a save by an editor, which takes no lock, is kept, however late it comes:
// the error is then os.ErrExist.
func CreateTemplate(path string, render func() (string, error)) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	unlock, err := lockDir(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer unlock()
	text, err := render()
	if err != nil {
		return err
	}
	return writeThrough(path, []byte(text), 0o644, os.Link)
}
