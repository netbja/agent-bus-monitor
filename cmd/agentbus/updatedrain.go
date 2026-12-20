package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/holderdrain"
	"github.com/netbja/agent-bus-monitor/update"
)

// The updater's drain children (quiet-update-drain §4, §5): the binary an
// install put in the bin dir, run as holder drain --ask to open the drain
// ask (its version is the tag the ask is bound to), and as holder drain
// --approved on the person's typed yes. Neither carries an agent's identity.

// drainChildEnv is environ without an agent's identity: holder drain
// refuses a shell that carries one, and the updater has none.
func drainChildEnv(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		if strings.HasPrefix(kv, "AGENT_BUS_AGENT=") || strings.HasPrefix(kv, "AGENTBUS_TERM_ID=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// runDrainAsk runs bin --project p holder drain p --ask and reads its
// record: ok false when no terminal of p is on an older build. A failed
// child or a record that cannot be read is an error.
func runDrainAsk(ctx context.Context, bin, project string, environ []string) (update.DrainRecord, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--project", project, "holder", "drain", project, "--ask")
	cmd.Env = drainChildEnv(environ)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return update.DrainRecord{}, false, fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	var rec struct {
		None   bool             `json:"none"`
		Ask    string           `json:"ask"`
		QID    string           `json:"qid"`
		Tag    string           `json:"tag"`
		Build  string           `json:"build"`
		Agents []bus.DrainAgent `json:"agents"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &rec); err != nil {
		return update.DrainRecord{}, false, fmt.Errorf("its record cannot be read: %v", err)
	}
	if rec.None {
		return update.DrainRecord{}, false, nil
	}
	if rec.Ask == "" || rec.QID == "" || rec.Tag == "" || rec.Build == "" {
		return update.DrainRecord{}, false, errors.New("its record lacks the ask, its question, the tag or the build")
	}
	return update.DrainRecord{Ask: rec.Ask, QID: rec.QID, Tag: rec.Tag, Build: rec.Build, Agents: rec.Agents}, true, nil
}

// runDrainChild runs bin --project p holder drain p --approved ask --json,
// killed past timeout: its exit and output, its stderr then its JSON report
// (update.parseDrain reads it; a child that cannot start or is killed is
// exit 1, the reason its last line). The log gets its stderr and the
// report as the table the person reads (holder-drain-ux).
func runDrainChild(ctx context.Context, bin, project, ask string, timeout time.Duration, environ []string, log io.Writer) (int, string) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--project", project, "holder", "drain", project, "--approved", ask, "--json")
	cmd.Env = drainChildEnv(environ)
	// Its own process group, killed whole at the bound: nothing it started
	// holds the output open.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	var out, report bytes.Buffer
	cmd.Stdout, cmd.Stderr = &report, io.MultiWriter(&out, log)
	err := cmd.Run()
	var rep holderdrain.Report
	if json.Unmarshal(bytes.TrimSpace(report.Bytes()), &rep) == nil {
		holderdrain.WriteTable(log, rep)
	} else {
		_, _ = log.Write(report.Bytes())
	}
	out.Write(report.Bytes()) // the report after stderr: its summary is the last line
	var ee *exec.ExitError
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return 1, out.String() + fmt.Sprintf("holder drain: timed out after %s (updates.drain_timeout)\n", timeout)
	case err == nil:
		return 0, out.String()
	case errors.As(err, &ee) && ee.ExitCode() > 0:
		return ee.ExitCode(), out.String()
	}
	return 1, out.String() + "holder drain: " + err.Error() + "\n"
}

// updatesDrain is updates.drain from config.toml (no env variable).
func updatesDrain(getenv func(string) string) string {
	f := config.Load(config.Path(getenv), "config.toml")
	r := config.Resolver{Getenv: getenv, Files: []*config.File{f}}
	return r.String("updates.drain")
}

// updatesDrainTimeout is updates.drain_timeout from config.toml.
func updatesDrainTimeout(getenv func(string) string) time.Duration {
	f := config.Load(config.Path(getenv), "config.toml")
	r := config.Resolver{Getenv: getenv, Files: []*config.File{f}}
	return r.Duration("updates.drain_timeout")
}
