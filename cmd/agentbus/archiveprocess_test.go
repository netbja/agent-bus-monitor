package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
	"github.com/redis/go-redis/v9"
)

// TestArchiveHelperProcess is agentbus itself, run by the tests below: main()
// on AGENTBUS_TEST_ARGV (JSON), its history archive AGENTBUS_TEST_ARCHIVE
// (JSON, entries by id).
func TestArchiveHelperProcess(t *testing.T) {
	if os.Getenv("AGENTBUS_TEST_ARGV") == "" {
		return
	}
	testredis.Configure(t)
	var args []string
	held := map[string]bus.Event{}
	if json.Unmarshal([]byte(os.Getenv("AGENTBUS_TEST_ARGV")), &args) != nil || json.Unmarshal([]byte(os.Getenv("AGENTBUS_TEST_ARCHIVE")), &held) != nil {
		os.Exit(88)
	}
	os.Setenv("XDG_CONFIG_HOME", os.Getenv("AGENTBUS_TEST_XDG")) // TestMain set an empty one
	requestArchive = func(*bus.Bus) bus.EntryArchive {
		return func(_ context.Context, id string) (bus.Event, bool, error) { e, ok := held[id]; return e, ok, nil }
	}
	os.Args = append([]string{"agentbus"}, args...)
	main()
	os.Exit(0)
}

// archiveProcess is agentbus args as agent, on b's project, its archive held.
func archiveProcess(t *testing.T, b *bus.Bus, agent, xdg string, held map[string]bus.Event, args ...string) *exec.Cmd {
	t.Helper()
	argv, _ := json.Marshal(args)
	arch, err := json.Marshal(held)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestArchiveHelperProcess$")
	cmd.Env = append(os.Environ(), "AGENTBUS_TEST_ARGV="+string(argv), "AGENTBUS_TEST_ARCHIVE="+string(arch), "AGENTBUS_TEST_XDG="+xdg,
		"AGENT_BUS_PROJECT="+b.Project(), "AGENT_BUS_AGENT="+agent, "HOME="+t.TempDir())
	return cmd
}

// body-lost-accept: agentbus retro none accepts a retro whose request left
// the cmd stream, from the archive.
func TestRetroNoneReadsTheArchive(t *testing.T) {
	b := dialDispatchMain(t)
	ctx := context.Background()
	roughTask(t, b, "rough")
	board, err := b.Board(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := board["retro-rough"].Request.ID
	e, ok, err := b.EntryByID(ctx, "cmd", id)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	client, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.XTrimMaxLen(ctx, bus.StreamKey(b.Project(), "cmd"), 0).Err(); err != nil {
		t.Fatal(err)
	}
	if out, err := archiveProcess(t, b, "coder", t.TempDir(), map[string]bus.Event{id: e}, "retro", "none", "rough", "a", "typo").CombinedOutput(); err != nil {
		t.Fatalf("retro none: %v\n%s", err, out)
	}
	if board, err = b.Board(ctx); err != nil {
		t.Fatal(err)
	}
	if e := board["retro-rough"]; e.State != "done" || e.Request.AcceptedAt == 0 || e.Request.ClosedUnaccepted != "" {
		t.Fatalf("retro-rough: %+v %+v", e, e.Request)
	}
}

// body-lost-accept: the local peer answers a pending entry the stream
// trimmed, its text read from the archive.
func TestPeerReadsTheArchive(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	stream := bus.StreamKey(b.Project(), "cmd")
	r.XGroupCreateMkStream(ctx, stream, "local", "0")
	id, err := b.Cmd(ctx, "master", "local", bus.CmdDirective, "", "What does main.go do?")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "local", Consumer: "dead", Streams: []string{stream, ">"}, Count: 9}).Err(); err != nil {
		t.Fatal(err)
	}
	e, ok, err := b.EntryByID(ctx, "cmd", id)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := r.XTrimMaxLen(ctx, stream, 0).Err(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"m","object":"model"}]}`)
			return
		}
		body, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(body), "What does main.go do?") {
			t.Errorf("the turn lacks the archived text: %s", body)
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"It starts the CLI."},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(srv.Close)
	manifest, err := filepath.Abs("../../roles.toml")
	if err != nil {
		t.Fatal(err)
	}
	dir, repo := t.TempDir(), t.TempDir()
	gitInit(t, repo)
	spec := filepath.Join(dir, "launch.json")
	data, _ := json.Marshal(map[string]any{"model": "m", "options": map[string]string{"endpoint": "local"}, "role": "coder", "project": b.Project(), "manifest": manifest, "prompt": "p"})
	if err := os.WriteFile(spec, data, 0o600); err != nil {
		t.Fatal(err)
	}
	xdg := peerEnv(t, "[llm.local]\nurl = \""+srv.URL+"/v1\"\nmodel = \"m\"\n")("XDG_CONFIG_HOME")
	cmd := archiveProcess(t, b, "local", xdg, map[string]bus.Event{id: e}, "peer", "--spec-file", spec)
	cmd.Dir = repo
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var reply bus.Event
	for deadline := time.Now().Add(15 * time.Second); reply.ID == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		evs, _, err := b.Recent(ctx, []string{"cmd"}, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if ev.Type == bus.CmdReply && ev.From == "local" {
				reply = ev
			}
		}
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait() // out is read once the process is gone
	if reply.Target != "master" || reply.Ref != id || reply.Message != "It starts the CLI." {
		t.Fatalf("reply = %+v\n%s", reply, out.String())
	}
}
