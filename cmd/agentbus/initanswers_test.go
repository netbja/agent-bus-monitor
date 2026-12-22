package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/onboard"
	"github.com/redis/go-redis/v9"
)

// The answers' verbs (onboarding §5.5, step d3, spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md): keep and
// mac are the architect's, forget-answers and --export-answers the
// person's.

// answersWorld is a broker with an onboarding ask from the architect, the
// person's typed answers to it, and an init run whose cache and state
// directories are its own.
type answersWorld struct {
	t   *testing.T
	b   *bus.Bus
	rdb *redis.Client
	r   *initRun
	ask string
}

func newAnswersWorld(t *testing.T) *answersWorld {
	b, rdb := bustest.Open(t)
	w := &answersWorld{t: t, b: b, rdb: rdb, r: newInitRun(t, b, initRepo(t, b.Project(), "", ""))}
	w.r.env["XDG_CACHE_HOME"] = t.TempDir()
	w.r.env["XDG_STATE_HOME"] = t.TempDir()
	var err error
	w.ask, _, err = b.Ask(context.Background(), bus.AskDef{From: "architect", Title: "Onboarding: round 1/3", Task: onboardTask, Questions: []bus.AskQuestion{
		{ID: "goal", Header: "Goal", Question: "What is it for?", Options: []bus.AskOption{{Label: "a CLI"}, {Label: "a service"}}},
		{ID: "dod", Header: "Done", Question: "When is it done?", Options: []bus.AskOption{{Label: "tests pass"}, {Label: "it ships"}}}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// answer is the person's typed answer to qid; it returns the reply's id.
func (w *answersWorld) answer(ask, qid, text string) string {
	w.t.Helper()
	if _, _, err := w.b.Answer(context.Background(), ask, qid, "charlie", "", text); err != nil {
		w.t.Fatal(err)
	}
	evs, err := w.b.Thread(context.Background(), ask)
	if err != nil {
		w.t.Fatal(err)
	}
	return evs[len(evs)-1].ID
}

func (w *answersWorld) key() []byte {
	w.t.Helper()
	k, err := os.ReadFile(onboard.KeyPath(w.r.env["XDG_CACHE_HOME"], w.b.Project()))
	if err != nil {
		w.t.Fatal(err)
	}
	return k
}

func (w *answersWorld) kept() map[string]bus.OnboardingAnswer {
	w.t.Helper()
	all, err := w.b.OnboardingAnswers(context.Background())
	if err != nil {
		w.t.Fatal(err)
	}
	return all
}

// keep copies the person's typed replies, each printed with its MAC under
// the local key (0600, made once, never printed); one refused keeps none;
// an agent may run it.
func TestInitKeep(t *testing.T) {
	w := newAnswersWorld(t)
	w.r.env["AGENT_BUS_AGENT"] = "architect"
	goal := w.answer(w.ask, "goal", "a CLI for the team's notes")
	dod := w.answer(w.ask, "dod", "it ships")
	code, out, errw := w.r.run("keep", goal, dod)
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errw)
	}
	key := w.key()
	if fi, _ := os.Stat(onboard.KeyPath(w.r.env["XDG_CACHE_HOME"], w.b.Project())); fi.Mode().Perm() != 0o600 {
		t.Errorf("key mode %04o", fi.Mode().Perm())
	}
	for _, line := range []string{
		"kept " + goal + " (goal, ask " + w.ask + ") " + onboard.MAC(key, "a CLI for the team's notes"),
		"kept " + dod + " (dod, ask " + w.ask + ") " + onboard.MAC(key, "it ships"),
	} {
		if !strings.Contains(out, line+"\n") {
			t.Errorf("no %q in %q", line, out)
		}
	}
	if strings.Contains(out+errw, hex.EncodeToString(key)) {
		t.Error("the key printed")
	}
	if k := w.kept(); len(k) != 2 || k[goal].Said != "a CLI for the team's notes" || k[dod].QID != "dod" || k[goal].Ask != w.ask {
		t.Errorf("kept %+v", k)
	}
	// A second keep: the same key.
	w.r.run("keep", goal)
	if string(w.key()) != string(key) {
		t.Error("another key made")
	}

	// One refused keeps none: an untyped entry, a reply to another task's ask.
	w.rdb.Del(context.Background(), bus.OnboardingAnswersKey(w.b.Project()))
	untyped, _ := w.rdb.XAdd(context.Background(), &redis.XAddArgs{Stream: bus.StreamKey(w.b.Project(), "cmd"), Values: map[string]any{
		"from": "architect", "target": "architect", "type": "reply", "ref": w.ask, "qid": "goal", "said": "a CLI for the team's notes", "command": "x", "text_complete": "yes"}}).Result()
	other, _, err := w.b.Ask(context.Background(), bus.AskDef{From: "docs", Title: "Spec", Task: "spec-x", Questions: []bus.AskQuestion{
		{ID: "goal", Header: "Goal", Question: "Which?", Options: []bus.AskOption{{Label: "a"}, {Label: "b"}}}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	otherReply := w.answer(other, "goal", "b")
	if _, _, errw := w.r.run("keep", "goal"); !strings.Contains(errw, `"goal" is not an entry id`) {
		t.Errorf("not an id: %s", errw)
	}
	for name, id := range map[string]string{"untyped": untyped, "another task": otherReply, "absent": "1-0", "not an id": "goal"} {
		code, _, errw := w.r.run("keep", goal, id)
		if code != 1 || !strings.Contains(errw, "nothing kept") {
			t.Errorf("%s: %d %s", name, code, errw)
		}
		if len(w.kept()) != 0 {
			t.Fatalf("%s: kept some", name)
		}
	}
	if code, _, _ := w.r.run("keep"); code != 2 {
		t.Error("keep with no id")
	}
}

// keep reads a reply rolled out of the stream from the history archive.
func TestInitKeepFromTheArchive(t *testing.T) {
	w := newAnswersWorld(t)
	goal := w.answer(w.ask, "goal", "a CLI")
	e, ok, err := w.b.EntryByID(context.Background(), "cmd", goal)
	if err != nil || !ok {
		t.Fatal(err)
	}
	raw, _ := w.rdb.XRange(context.Background(), bus.StreamKey(w.b.Project(), "cmd"), goal, goal).Result()
	f := map[string]string{}
	for k, v := range raw[0].Values {
		f[k], _ = v.(string)
	}
	root := historyDir(w.b.Project(), func(k string) string { return w.r.env[k] })
	if root == "" {
		t.Fatal("no archive dir")
	}
	dir := bustest.ProjectArchive(t, w.rdb, w.b.Project(), root)
	line, _ := json.Marshal(history.Entry{Stream: "cmd", ID: goal, F: f})
	day := time.UnixMilli(mustMS(t, goal)).UTC().Format("2006-01-02")
	os.WriteFile(filepath.Join(dir, day+".jsonl"), append(line, '\n'), 0o600)
	w.rdb.XDel(context.Background(), bus.StreamKey(w.b.Project(), "cmd"), goal)
	if code, out, errw := w.r.run("keep", goal); code != 0 || !strings.Contains(out, "kept "+goal) {
		t.Fatalf("%d %s %s (entry %s)", code, out, errw, e.ID)
	}
	if w.kept()[goal].Said != "a CLI" {
		t.Error("not kept")
	}
}

func mustMS(t *testing.T, id string) int64 {
	t.Helper()
	ms, err := strconv.ParseInt(strings.SplitN(id, "-", 2)[0], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

// mac: the checked entry's said under the key, else the kept answer's when
// the entry rolled out; another key gives another MAC; the key is never
// printed.
func TestInitMAC(t *testing.T) {
	w := newAnswersWorld(t)
	goal := w.answer(w.ask, "goal", "Go")
	code, out, errw := w.r.run("mac", goal)
	if code != 0 {
		t.Fatalf("%d %s", code, errw)
	}
	key := w.key()
	if strings.TrimSpace(out) != onboard.MAC(key, "Go") || strings.Contains(out, hex.EncodeToString(key)) {
		t.Errorf("%q", out)
	}
	if code, _, _ := w.r.run("keep", goal); code != 0 {
		t.Fatal("keep")
	}
	w.rdb.XDel(context.Background(), bus.StreamKey(w.b.Project(), "cmd"), goal)
	if _, out, _ := w.r.run("mac", goal); strings.TrimSpace(out) != onboard.MAC(key, "Go") {
		t.Errorf("from the kept answer: %q", out)
	}
	os.WriteFile(onboard.KeyPath(w.r.env["XDG_CACHE_HOME"], w.b.Project()), []byte(strings.Repeat("x", onboard.KeySize)), 0o600)
	if _, out, _ := w.r.run("mac", goal); strings.TrimSpace(out) == onboard.MAC(key, "Go") || !strings.HasPrefix(out, "hmac-sha256:") {
		t.Errorf("another key, the same MAC: %q", out)
	}
	w.rdb.Del(context.Background(), bus.OnboardingAnswersKey(w.b.Project()))
	if code, _, _ := w.r.run("mac", goal); code != 1 {
		t.Error("neither entry nor kept answer: a MAC")
	}
	if code, _, _ := w.r.run("mac"); code != 2 {
		t.Error("mac with no id")
	}
}

// forget-answers and --export-answers are the person's: refused for an
// agent, by its environment and by its process tree.
func TestInitAnswersPersonOnly(t *testing.T) {
	w := newAnswersWorld(t)
	goal := w.answer(w.ask, "goal", "Go")
	w.r.run("keep", goal)
	for _, verb := range [][]string{{"forget-answers"}, {"--export-answers"}} {
		w.r.env["AGENT_BUS_AGENT"] = "architect"
		if code, _, errw := w.r.run(verb...); code != 2 || !strings.Contains(errw, "the person's act") {
			t.Errorf("%v from an agent's env: %d %s", verb, code, errw)
		}
		delete(w.r.env, "AGENT_BUS_AGENT")
		w.r.ancestor = func(context.Context) (string, error) { return "architect", nil }
		if code, _, errw := w.r.run(verb...); code != 2 || !strings.Contains(errw, "runs under the agent architect") {
			t.Errorf("%v under an agent: %d %s", verb, code, errw)
		}
		w.r.ancestor = nil
	}
	if len(w.kept()) != 1 {
		t.Fatal("an agent's forget deleted")
	}
	if code, out, _ := w.r.run("forget-answers"); code != 0 || !strings.Contains(out, "forgot 1 kept answer(s)") || len(w.kept()) != 0 {
		t.Errorf("forget: %d %s", code, out)
	}
	if code, _, _ := w.r.run("forget-answers", "x"); code != 2 {
		t.Error("an argument")
	}
}

// --export-answers writes only to a path git ignores, never a tracked
// file, never through a link, never outside the repository.
func TestInitExportAnswers(t *testing.T) {
	w := newAnswersWorld(t)
	dir := w.r.dir
	out := filepath.Join(dir, defaultExport)
	code, _, errw := w.r.run("--export-answers")
	if code != 1 || !strings.Contains(errw, "add these lines to "+filepath.Join(dir, ".gitignore")) || !strings.Contains(errw, "\n/.agent-bus/onboarding-answers.md\n/.agent-bus/.answers-export-*") {
		t.Errorf("not ignored: %d %s", code, errw)
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("written though not ignored")
	}
	// An exact rule for the file alone: its temporary file is not ignored,
	// so nothing is written, and the missing line is printed.
	writeAt(t, dir, ".gitignore", "/.agent-bus/onboarding-answers.md\n")
	if code, _, errw := w.r.run("--export-answers"); code != 1 || !strings.Contains(errw, "\n/.agent-bus/.answers-export-*") || strings.Contains(errw, "\n/.agent-bus/onboarding-answers.md") {
		t.Errorf("exact rule: %d %s", code, errw)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agent-bus")); err == nil {
		t.Fatal("written with its temporary file not ignored")
	}
	writeAt(t, dir, ".gitignore", "/.agent-bus/\nnotes.md\n")
	if code, _, errw := w.r.run("--export-answers"); code != 1 || !strings.Contains(errw, "no kept answers") {
		t.Errorf("nothing kept: %d %s", code, errw)
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("an empty export written")
	}
	goal := w.answer(w.ask, "goal", "a CLI\nfor notes")
	w.r.run("keep", goal)
	code, stdout, errw := w.r.run("--export-answers")
	if code != 0 || !strings.Contains(stdout, "wrote 1 answer(s) to "+out) {
		t.Fatalf("%d %s %s", code, stdout, errw)
	}
	body, _ := os.ReadFile(out)
	fi, _ := os.Stat(out)
	if !strings.Contains(string(body), "> a CLI\n> for notes\n") || fi.Mode().Perm() != 0o600 {
		t.Errorf("%04o %s", fi.Mode().Perm(), body)
	}
	// A tracked file an ignore pattern matches is not ignored.
	writeAt(t, dir, "notes.md", "mine\n")
	gitAt(t, dir, "add", "-f", "notes.md")
	if code, _, errw := w.r.run("--export-answers", "notes.md"); code != 1 || !strings.Contains(errw, "does not ignore") {
		t.Errorf("a tracked file: %d %s", code, errw)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "notes.md")); string(b) != "mine\n" {
		t.Error("a tracked file overwritten")
	}
	// A link at the path is never followed.
	victim := filepath.Join(t.TempDir(), "victim")
	os.WriteFile(victim, []byte("v"), 0o600)
	link := filepath.Join(dir, ".agent-bus", "link.md")
	os.Symlink(victim, link)
	if code, _, _ := w.r.run("--export-answers", link); code != 1 {
		t.Error("through a link")
	}
	if b, _ := os.ReadFile(victim); string(b) != "v" {
		t.Error("the link's target written")
	}
	if code, _, errw := w.r.run("--export-answers", filepath.Join(t.TempDir(), "x.md")); code != 1 || !strings.Contains(errw, "not inside the repository") {
		t.Errorf("outside: %d %s", code, errw)
	}
	if code, _, _ := w.r.run("--export-answers", "a", "b"); code != 2 {
		t.Error("two paths")
	}
}

// The export's writer opens each component from the repository's top with
// O_NOFOLLOW: a link anywhere on the path is refused, its target untouched,
// whatever git said before (reviewer-codex on d3: a parent link).
func TestWriteInside(t *testing.T) {
	top, outside := t.TempDir(), t.TempDir()
	wi := func(rel, data string) error { return writeInside(top, rel, exportTempPrefix+"t", data) }
	if err := wi("a/b/answers.md", "words"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(top, "a", "b", "answers.md")); string(b) != "words" {
		t.Fatal("not written")
	}
	fi, _ := os.Stat(filepath.Join(top, "a", "b", "answers.md"))
	di, _ := os.Stat(filepath.Join(top, "a", "b"))
	if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Errorf("modes %04o %04o", fi.Mode().Perm(), di.Mode().Perm())
	}
	if err := wi("a/b/answers.md", "new"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(top, "a", "b", "answers.md")); string(b) != "new" {
		t.Fatal("not replaced")
	}
	os.Symlink(outside, filepath.Join(top, "out"))
	os.Mkdir(filepath.Join(top, "a", "c"), 0o700)
	os.Symlink(outside, filepath.Join(top, "a", "c", "deep"))
	os.WriteFile(filepath.Join(outside, "victim"), []byte("v"), 0o600)
	os.Symlink(filepath.Join(outside, "victim"), filepath.Join(top, "a", "last.md"))
	for _, rel := range []string{"out/answers.md", "out/new/answers.md", "a/c/deep/answers.md", "a/last.md", "../x.md", "a/../../x.md", "", "."} {
		if err := wi(rel, "words"); err == nil {
			t.Errorf("%q: written", rel)
		}
	}
	// A hard link at the file is replaced, never written through: the
	// outside file it shares an inode with is untouched (reviewer-codex r2).
	shared := filepath.Join(t.TempDir(), "shared")
	os.WriteFile(shared, []byte("outside data"), 0o600)
	if err := os.Link(shared, filepath.Join(top, "a", "hard.md")); err != nil {
		t.Skip("no hard link across these dirs:", err)
	}
	if err := wi("a/hard.md", "words"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(shared); string(b) != "outside data" {
		t.Errorf("written through a hard link: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(top, "a", "hard.md")); string(b) != "words" {
		t.Errorf("not written: %q", b)
	}
	// A directory at the file's name is refused.
	os.Mkdir(filepath.Join(top, "a", "isdir.md"), 0o700)
	if err := wi("a/isdir.md", "words"); err == nil {
		t.Error("over a directory")
	}
	// A rename that fails (a non-empty directory put there since the
	// check) leaves no temporary file.
	beforeRename = func(name string) {
		if name == "late.md" {
			os.MkdirAll(filepath.Join(top, "a", "late.md", "x"), 0o700)
		}
	}
	t.Cleanup(func() { beforeRename = nil })
	if err := wi("a/late.md", "words"); err == nil {
		t.Error("renamed over a directory")
	}
	if left, _ := filepath.Glob(filepath.Join(top, "a", ".answers-export-*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	// A link swapped in between a directory's creation and its open.
	afterMkdir = func(name string) {
		if name == "swapped" {
			os.Remove(filepath.Join(top, "swapped"))
			os.Symlink(outside, filepath.Join(top, "swapped"))
		}
	}
	t.Cleanup(func() { afterMkdir = nil })
	if err := wi("swapped/answers.md", "words"); err == nil {
		t.Error("through a link swapped in after mkdir")
	}
	if es, _ := os.ReadDir(outside); len(es) != 1 {
		t.Errorf("outside touched: %v", es)
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "victim")); string(b) != "v" {
		t.Error("a link's target written")
	}
}
