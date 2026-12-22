package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/history"
)

// project-lifecycle §2.4: what the History page and a chat say of an archive
// that is not read, and that each load asks whose it is again.

func pageLoad(t *testing.T, m Model, key any) (Model, string) {
	t.Helper()
	m, cmd := pressCmd(t, m, key)
	if cmd == nil {
		t.Fatalf("%v loads nothing", key)
	}
	next, _ := m.Update(cmd())
	m = next.(Model)
	return m, strings.Join(histTexts(m.rd.top().body), "\n")
}

func TestHistoryPageSaysWhyItReadsNoArchive(t *testing.T) {
	root, dir := ownArchive(t)
	e := history.Entry{Stream: "cmd", ID: histID(time.Now().Add(-time.Hour)), F: map[string]string{"type": "directive", "command": "its own words"}}
	writeArchive(t, root, e)
	notReady := "this project's archive is not ready yet: agentbus health history says why"
	for name, c := range map[string]struct {
		w            busWriter
		root         string
		says, silent string
	}{
		"its own":              {&projectNamer{id: ownArchiveID}, root, "its own words", "archive"},
		"no id yet":            {&projectNamer{}, root, notReady, "could not be read"},
		"another project's id": {&projectNamer{id: strings.Repeat("f", 32)}, root, notReady, "its own words"},
		"a broker that is down": {&projectNamer{err: errors.New("dial: refused")}, root,
			"the archive could not be read: the broker cannot say which archive is this project's: dial: refused", "archive only"},
		"no broker":               {nil, root, "the archive could not be read: no broker says which archive is this project's", "its own words"},
		"no archive on this host": {&projectNamer{id: ownArchiveID}, filepath.Join(root, "none"), "no archive on this host: live streams only", "could not be read"},
	} {
		m := fixtureShell(t, 160, 40)
		m.cfg.histDir, m.cfg.w = c.root, c.w
		_, body := pageLoad(t, m, 'H')
		if strings.Count(body, c.says) != 1 || strings.Contains(strings.ReplaceAll(body, "broker unreachable: archive only", ""), c.silent) && name == "its own" || name != "its own" && strings.Contains(body, c.silent) {
			t.Errorf("%s:\n%s", name, body)
		}
	}
	os.WriteFile(filepath.Join(dir, "cursor.json"), []byte(`{"project_id":"`+ownArchiveID+`","left_behind":"12"}`), 0o600)
	m := fixtureShell(t, 400, 40)
	m.cfg.histDir, m.cfg.w = root, &projectNamer{id: ownArchiveID}
	if _, body := pageLoad(t, m, 'H'); strings.Count(body, "12 older entries kept under this name are not proved to be this project's: set apart in "+root) != 1 || !strings.Contains(body, "its own words") {
		t.Errorf("set apart:\n%s", body)
	}
}

// busmon left open while its project is deleted and made again: o goes on
// from the archive the page read only while it is the project's.
func TestHistoryOlderNeverMixesTwoProjects(t *testing.T) {
	root, _ := ownArchive(t)
	at := func(days int, words string) history.Entry {
		return history.Entry{Stream: "cmd", ID: histID(time.Now().AddDate(0, 0, -days).Add(-time.Hour)), F: map[string]string{"type": "directive", "command": words}}
	}
	writeArchive(t, root, at(0, "first life, today"), at(4, "first life, before"))
	second := strings.Repeat("e", 32)
	os.Mkdir(filepath.Join(root, "second"), 0o700)
	writeArchive(t, filepath.Join(root, "second"), at(0, "second life, today"), at(4, "second life, before"))
	if err := os.Rename(filepath.Join(root, "second", ownArchiveID), filepath.Join(root, second)); err != nil {
		t.Fatal(err)
	}
	broker := &projectNamer{id: ownArchiveID}
	m := fixtureShell(t, 160, 40)
	m.cfg.histDir, m.cfg.w = root, broker
	m, body := pageLoad(t, m, 'H')
	if !strings.Contains(body, "first life, today") || strings.Contains(body, "life, before") {
		t.Fatalf("the first load:\n%s", body)
	}
	broker.err = errors.New("dial: refused")
	m, body = pageLoad(t, m, 'o')
	if !strings.Contains(body, "dial: refused") || !strings.Contains(body, "first life, today") {
		t.Fatalf("a broker that is down for one load:\n%s", body)
	}
	broker.err = nil
	m, body = pageLoad(t, m, 'o')
	if !strings.Contains(body, "first life, before") || strings.Contains(body, "dial: refused") {
		t.Fatalf("o on the same project:\n%s", body)
	}
	broker.id = second
	_, body = pageLoad(t, m, 'o')
	if strings.Contains(body, "first life") || !strings.Contains(body, "second life, today") || !strings.Contains(body, "second life, before") {
		t.Fatalf("o after the project was made again:\n%s", body)
	}
}

// A chat says why the conversation the streams dropped is not there, and
// reads again when it is opened again.
func TestAChatSaysItsArchiveIsNotReady(t *testing.T) {
	root := t.TempDir()
	m := chatShell(t, 160, 40, &fakeWriter{}, "")
	m.cfg.histDir = root // no archive of the project in it yet
	m = openChat(t, m, "coder")
	if got := screen(m); !strings.Contains(got, "thread: this project's archive is not ready yet") {
		t.Fatalf("not ready, and the chat does not say it:\n%s", got)
	}
	writeArchive(t, root, history.Entry{Stream: "cmd", ID: histID(time.Now().Add(-time.Hour)),
		F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "archived words"}})
	m, cmd := pressCmd(t, keys(t, m, kEsc), 'I') // it comes back on coder, and loads
	m = chatRun(t, m, cmd)
	if got := screen(m); strings.Contains(got, "not ready") || !strings.Contains(got, "archived words") {
		t.Fatalf("once it is ready:\n%s", got)
	}
}
