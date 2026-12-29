package busease

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/netbja/agent-bus-monitor/economy"
	"github.com/netbja/agent-bus-monitor/tokens"
)

// client is one client: the role whose model it runs, its command and the
// provider whose quota it spends.
type client struct {
	Name, Role, Binary, Provider string
}

// clients are the five of the person's answer (§11), each at the model its
// role has in roles.toml when the run starts.
var clients = []client{
	{"claude-code", "coder", "claude", "anthropic"},
	{"codex", "reviewer-codex", "codex", "openai"},
	{"kimi-cli", "ui-kimi", "kimi", "moonshot"},
	{"grok", "ui-grok", "grok", "xai"},
	{"agy", "ui-agy", "agy", "google"},
}

func clientNamed(name string) (client, bool) {
	for _, c := range clients {
		if c.Name == name {
			return c, true
		}
	}
	return client{}, false
}

// roleModel is the model and reasoning of c's role in the manifest file.
func roleModel(file string, c client) (model, reasoning string, err error) {
	var m struct {
		Roles map[string]struct {
			Profile string `toml:"profile"`
		} `toml:"roles"`
		Profiles map[string]struct {
			Client    string `toml:"client"`
			Model     string `toml:"model"`
			Reasoning string `toml:"reasoning"`
		} `toml:"profiles"`
	}
	if _, err := toml.DecodeFile(file, &m); err != nil {
		return "", "", err
	}
	p := m.Profiles[m.Roles[c.Role].Profile]
	if p.Client != c.Name || p.Model == "" {
		return "", "", fmt.Errorf("%s: the role %s runs %q, want %s with a model", file, c.Role, p.Client, c.Name)
	}
	return p.Model, p.Reasoning, nil
}

// launch is one client's start.
type launch struct {
	Client           client
	Model, Reasoning string
	Role, Wake       string // the role's text; the wake line, the first turn
	Session          string // Claude Code's, chosen by us to find its log
	Repo, Bin        string // the working folder; the wrapper's, which it writes its log in
}

// argv is the client's command: one turn, no person, no screen. The clients
// ask nothing in this mode, so each has the mode that lets it edit and run
// commands in its folder, and no more where it offers one.
func (l launch) argv() []string {
	switch l.Client.Name {
	case "claude-code":
		a := []string{"claude", "-p", "--model", l.Model, "--permission-mode", "auto", "--session-id", l.Session,
			"--setting-sources", "project", "--strict-mcp-config", "--append-system-prompt", l.Role}
		if l.Reasoning != "" {
			a = append(a, "--effort", l.Reasoning)
		}
		return append(a, l.Wake)
	case "codex":
		// .git is read-only in the workspace-write sandbox, and a broker's
		// socket counts as the network.
		a := []string{"codex", "exec", "--json", "--model", l.Model, "--sandbox", "workspace-write",
			"-c", "sandbox_workspace_write.network_access=true", "-c", "allow_login_shell=false", "--add-dir", filepath.Join(l.Repo, ".git"), "--add-dir", l.Bin}
		if l.Reasoning != "" {
			a = append(a, "-c", `model_reasoning_effort="`+l.Reasoning+`"`)
		}
		return append(a, l.Role+"\n"+l.Wake)
	case "kimi-cli":
		return []string{"kimi", "--model", l.Model, "--auto", "--agent-file", filepath.Join(l.Bin, "role.md"), "-p", l.Wake}
	case "grok":
		return []string{"grok", "--model", l.Model, "--permission-mode", "auto", "--rules", l.Role, "-p", l.Wake}
	case "agy":
		a := []string{"agy", "--model", l.Model, "--mode", "auto", "--add-dir", l.Bin}
		if l.Reasoning != "" {
			a = append(a, "--effort", l.Reasoning)
		}
		return append(a, "-p", l.Role+"\n"+l.Wake)
	}
	return nil
}

// kimiRole is the role as Kimi reads one: an agent file on its base prompt.
func kimiRole(role string) string {
	return "---\nname: bus-worker\ndescription: Agent Bus role\n---\n\n${base_prompt}\n\n" + role
}

// start runs the client until it ends or limit is over (its whole process
// group is then killed); its output goes to file.
func (l launch) start(ctx context.Context, env []string, file string, limit time.Duration) (exit int, timedOut bool, err error) {
	out, err := os.Create(file)
	if err != nil {
		return 0, false, err
	}
	defer out.Close()
	argv := l.argv()
	path, err := lookPath(argv[0], env)
	if err != nil {
		return 0, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	c := exec.CommandContext(ctx, path, argv[1:]...)
	c.Dir, c.Env, c.Stdout, c.Stderr = l.Repo, env, out, out
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 5 * time.Second
	err = c.Run()
	if ctx.Err() != nil {
		return -1, true, nil
	}
	if c.ProcessState == nil {
		return 0, false, err
	}
	return c.ProcessState.ExitCode(), false, nil
}

// lookPath finds name on env's PATH.
func lookPath(name string, env []string) (string, error) {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			for _, dir := range filepath.SplitList(v) {
				p := filepath.Join(dir, name)
				if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
					return p, nil
				}
			}
		}
	}
	return "", fmt.Errorf("%s is not installed", name)
}

// version is what the client says of itself, its first line.
func (c client) version(env []string) string {
	path, err := lookPath(c.Binary, env)
	if err != nil {
		return "not installed"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Env = env
	out, err := cmd.Output()
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if err != nil || first == "" {
		return "unknown"
	}
	return first
}

// logRoots are the folders the two clients that are read keep their logs in.
type logRoots struct{ claude, codex string }

func machineLogs() logRoots {
	home, _ := os.UserHomeDir()
	at := func(name, dir string) string {
		if v := os.Getenv(name); v != "" {
			return v
		}
		return filepath.Join(home, dir)
	}
	return logRoots{filepath.Join(at("CLAUDE_CONFIG_DIR", ".claude"), "projects"), filepath.Join(at("CODEX_HOME", ".codex"), "sessions")}
}

// requests counts the calls to the model in the client's log; nil is
// unknown: a client whose log is not read, or a log not found or empty.
func (l launch) requests(roots logRoots, output string) *int {
	var files []string
	var read func(string) (economy.Log, error)
	open := func(path string, r func(*os.File) (economy.Log, error)) (economy.Log, error) {
		f, err := os.Open(path)
		if err != nil {
			return economy.Log{}, err
		}
		defer f.Close()
		return r(f)
	}
	switch l.Client.Name {
	case "claude-code":
		files, _ = tokens.SessionFiles(roots.claude, l.Session)
		read = func(p string) (economy.Log, error) {
			return open(p, func(f *os.File) (economy.Log, error) { return economy.ReadClaude(f) })
		}
	case "codex":
		files, _ = tokens.CodexSessionFiles(roots.codex, codexThread(output))
		var s economy.CodexSession
		read = func(p string) (economy.Log, error) {
			return open(p, func(f *os.File) (economy.Log, error) { return s.Read(f) })
		}
	default:
		return nil
	}
	n := 0
	for _, f := range files {
		if strings.Contains(f, "/subagents/") {
			continue
		}
		lg, err := read(f)
		if err != nil {
			return nil
		}
		n += len(lg.Requests)
	}
	if n == 0 {
		return nil
	}
	return &n
}

// codexThread is the session codex exec --json names first.
func codexThread(output string) string {
	b, err := os.ReadFile(output)
	if err != nil {
		return ""
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<24)
	for sc.Scan() {
		var e struct {
			Type   string `json:"type"`
			Thread string `json:"thread_id"`
		}
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Type == "thread.started" {
			return e.Thread
		}
	}
	return ""
}
