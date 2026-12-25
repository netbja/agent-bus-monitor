package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/life"
)

// project-admin §6.5: past close asks who calls before it reads or asks
// anything, and a caller that cannot be told is refused: an agent that clears
// its name and points REDIS_URL at nothing closes no life. Once the caller is
// the person, the same life closes.
func TestPastCloseIsRefusedWithoutACaller(t *testing.T) {
	_, r := dialMain(t)
	const project, id = "pastcaller", "0123456789abcdef0123456789abcdef"
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	archive := filepath.Join(state, "agentbus", project, "history", id)
	if err := os.MkdirAll(archive, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archive, "2026-01-01.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	here := func(ctx context.Context) (string, error) { return "", nil }
	up := func(_ context.Context, p string) (*bus.Bus, func(), error) {
		b, err := bus.Open(r, p)
		return b, func() {}, err
	}
	for _, c := range []struct {
		name  string
		agent func(context.Context) (string, error)
		open  func(context.Context, string) (*bus.Bus, func(), error)
		want  string // "" closes
	}{
		{"no broker", here, func(context.Context, string) (*bus.Bus, func(), error) {
			return nil, nil, errors.New("connection refused")
		}, "the broker does not answer"},
		{"under an agent", func(context.Context) (string, error) { return "demo/zoe", nil }, up, "zoe"},
		{"ancestry unread", func(context.Context) (string, error) { return "", errors.New("i/o timeout") }, up, "cannot check"},
		{"the person", here, up, ""},
	} {
		var out, errw bytes.Buffer
		code := runPast(context.Background(), project, []string{"close", id[:8]}, pastDeps{Getenv: func(k string) string {
			if k == "AGENT_BUS_AGENT" {
				return ""
			}
			return os.Getenv(k)
		}, Open: c.open, Agent: c.agent, Stdin: strings.NewReader(project + "\n"),
			Lock:    func(string) (func(), error) { return func() {}, nil },
			Running: func(string) life.Running { return func() (string, error) { return "", nil } },
		}, &out, &errw)
		_, err := os.Stat(archive)
		if c.want == "" {
			if code != 0 || err == nil {
				t.Errorf("%s: exit %d, archive %v\n%s%s", c.name, code, err, out.String(), errw.String())
			}
			continue
		}
		if code != 1 || err != nil || out.Len() != 0 || !strings.Contains(errw.String(), c.want) {
			t.Errorf("%s: exit %d, archive %v\n%s%s", c.name, code, err, out.String(), errw.String())
		}
	}
}
