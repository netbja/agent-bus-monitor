package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// claude-bp §5: request send --paths, and request accept under the coder
// cap (board.coder_cap over roles.toml's check_gate roles) and the paths.

const capRoles = "[roles.coder]\nmodel = \"sonnet\"\npermission = \"acceptEdits\"\ntier = \"boot\"\n" +
	"[roles.coder2]\nmodel = \"sonnet\"\npermission = \"acceptEdits\"\ntier = \"boot\"\n" +
	"[roles.docs]\nmodel = \"sonnet\"\npermission = \"acceptEdits\"\ntier = \"boot\"\ncheck_gate = true\n" +
	"[roles.architect]\nmodel = \"sonnet\"\npermission = \"acceptEdits\"\ntier = \"boot\"\n"

// capCmdWorld: a project on the test broker, config.toml cfg ("" none), and
// roles.toml roles ("" none: ROLES_TOML names a missing file).
func capCmdWorld(t *testing.T, cfg, roles string) (*bus.Bus, *strings.Builder) {
	t.Helper()
	b, _ := dialMain(t)
	dir := t.TempDir()
	if cfg != "" {
		_ = os.MkdirAll(filepath.Join(dir, "agentbus"), 0o700)
		if err := os.WriteFile(filepath.Join(dir, "agentbus", "config.toml"), []byte(strings.ReplaceAll(cfg, "<p>", b.Project())), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	manifest := filepath.Join(dir, "roles.toml")
	if roles != "" {
		if err := os.WriteFile(manifest, []byte(roles), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"XDG_CONFIG_HOME": dir, "ROLES_TOML": manifest}
	old, oldErr := requestGetenv, requestStderr
	var errw strings.Builder
	requestGetenv, requestStderr = func(k string) string { return env[k] }, &errw
	t.Cleanup(func() { requestGetenv, requestStderr = old, oldErr })
	return b, &errw
}

func pathsSend(b *bus.Bus, task, target string, extra ...string) error {
	var out strings.Builder
	args := append([]string{"send", task, target, "--own", "test"}, extra...)
	return runRequest(context.Background(), b, "master", append(args, "do", task), &out)
}

// --paths records the globs as given and their prefixes; the body keeps
// its words; without --paths nothing is declared.
func TestRequestSendPaths(t *testing.T) {
	b, _ := capCmdWorld(t, "", capRoles)
	if err := pathsSend(b, "x", "coder", "--paths", "cmd/busmon/**,bus/requests.go"); err != nil {
		t.Fatal(err)
	}
	if err := pathsSend(b, "y", "coder"); err != nil {
		t.Fatal(err)
	}
	board, _ := b.Board(context.Background())
	x := board["x"].Request
	if !slices.Equal(x.Paths, []string{"cmd/busmon/**", "bus/requests.go"}) || !slices.Equal(x.Prefixes, []string{"cmd/busmon/", "bus/requests.go"}) {
		t.Fatalf("x: %q %q", x.Paths, x.Prefixes)
	}
	if y := board["y"].Request; y.Paths != nil {
		t.Fatalf("y: %q", y.Paths)
	}
	events, _, err := b.Recent(context.Background(), []string{"cmd"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, e := range events {
		bodies = append(bodies, e.Message)
	}
	slices.Sort(bodies)
	if !slices.Equal(bodies, []string{"do x", "do y"}) {
		t.Fatalf("bodies: %q", bodies)
	}
}

// An empty, malformed or dangling --paths refuses the send, nothing written.
func TestRequestSendPathsRefused(t *testing.T) {
	b, _ := capCmdWorld(t, "", capRoles)
	for i, extra := range [][]string{{"--paths", ""}, {"--paths", "a,,b"}, {"--paths", "/abs"}, {"--paths", "../up"}, {"--paths", "x", "--paths", "y"}} {
		if err := pathsSend(b, "z", "coder", extra...); err == nil {
			t.Errorf("%d %q: sent", i, extra)
		}
	}
	var out strings.Builder
	if err := runRequest(context.Background(), b, "master", []string{"send", "z", "coder", "--own", "test", "do", "--paths"}, &out); err == nil {
		t.Error("a dangling --paths: sent")
	}
	board, _ := b.Board(context.Background())
	if _, ok := board["z"]; ok {
		t.Fatal("a refused send wrote the board")
	}
}

// request accept refuses an overlap, naming the other request.
func TestRequestAcceptRefusesOverlappingPaths(t *testing.T) {
	b, _ := capCmdWorld(t, "", capRoles)
	if err := pathsSend(b, "x", "coder", "--paths", "cmd/busmon/**"); err != nil {
		t.Fatal(err)
	}
	if err := pathsSend(b, "y", "coder2", "--paths", "cmd/busmon/view.go"); err != nil {
		t.Fatal(err)
	}
	if err := wipRun(b, "coder", "accept", "x"); err != nil {
		t.Fatal(err)
	}
	err := wipRun(b, "coder2", "accept", "y")
	if !errors.Is(err, bus.ErrRequestRefused) || !strings.HasPrefix(err.Error(), "paths overlap coder's accepted request x (cmd/busmon/view.go against cmd/busmon/**)") {
		t.Fatalf("got %v", err)
	}
}

// The default cap (3) counts the roles roles.toml gates (coder, coder2 by
// default, docs set on): the 4th gated first accept is refused; architect,
// not gated, is neither counted nor refused.
func TestRequestAcceptAppliesTheCoderCap(t *testing.T) {
	b, errw := capCmdWorld(t, "", capRoles)
	for _, s := range [][2]string{{"a", "coder"}, {"b", "coder2"}, {"c", "docs"}, {"d", "coder"}, {"e", "architect"}} {
		if err := pathsSend(b, s[0], s[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range [][2]string{{"e", "architect"}, {"a", "coder"}, {"b", "coder2"}, {"c", "docs"}} {
		if err := wipRun(b, s[1], "accept", s[0]); err != nil {
			t.Fatalf("%s: %v", s[0], err)
		}
	}
	err := wipRun(b, "coder", "accept", "d")
	if !errors.Is(err, bus.ErrRequestRefused) || !strings.HasPrefix(err.Error(), "coder cap reached (3 of 3 accepted by check-gated roles: a (coder), b (coder2), c (docs))") {
		t.Fatalf("got %v", err)
	}
	if errw.Len() != 0 {
		t.Fatalf("stderr %q", errw.String())
	}
}

// The project's own value applies, then [board]; 0 is no cap.
func TestRequestAcceptReadsTheProjectsCoderCap(t *testing.T) {
	b, _ := capCmdWorld(t, "[board]\ncoder_cap = 1\n[project.<p>.board]\ncoder_cap = 0\n", capRoles)
	for _, s := range [][2]string{{"a", "coder"}, {"b", "coder2"}, {"c", "docs"}, {"d", "coder"}} {
		if err := pathsSend(b, s[0], s[1]); err != nil {
			t.Fatal(err)
		}
		if err := wipRun(b, s[1], "accept", s[0]); err != nil {
			t.Fatalf("cap 0, %s: %v", s[0], err)
		}
	}
	b, _ = capCmdWorld(t, "[board]\ncoder_cap = 1\n", capRoles)
	for _, s := range [][2]string{{"a", "coder"}, {"b", "coder2"}} {
		if err := pathsSend(b, s[0], s[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := wipRun(b, "coder", "accept", "a"); err != nil {
		t.Fatal(err)
	}
	if err := wipRun(b, "coder2", "accept", "b"); !errors.Is(err, bus.ErrRequestRefused) || !strings.Contains(err.Error(), "(1 of 1 ") {
		t.Fatalf("[board] cap 1: %v", err)
	}
}

// An unreadable roles.toml counts the built-in gated roles (coder, coder2),
// named on stderr: the cap stays on, docs is not counted then.
func TestRequestAcceptCoderCapWithoutRolesToml(t *testing.T) {
	b, errw := capCmdWorld(t, "[board]\ncoder_cap = 2\n", "")
	for _, s := range [][2]string{{"a", "coder"}, {"b", "docs"}, {"c", "coder2"}, {"d", "coder2"}} {
		if err := pathsSend(b, s[0], s[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range [][2]string{{"a", "coder"}, {"b", "docs"}, {"c", "coder2"}} {
		if err := wipRun(b, s[1], "accept", s[0]); err != nil {
			t.Fatalf("%s: %v", s[0], err)
		}
	}
	if err := wipRun(b, "coder2", "accept", "d"); !errors.Is(err, bus.ErrRequestRefused) || !strings.Contains(err.Error(), "(2 of 2 accepted by check-gated roles: a (coder), c (coder2))") {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(errw.String(), "board.coder_cap: roles.toml unreadable (") || !strings.HasSuffix(errw.String(), "): counting coder, coder2\n") {
		t.Fatalf("stderr %q", errw.String())
	}
}
