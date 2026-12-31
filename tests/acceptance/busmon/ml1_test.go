package busmon

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// ml1 (2026-12-31-machine-limits-settings-design.md §7): the limits of agentbus
// run --cap in busmon's settings, the person's to set.

// limitsWorld is a world whose person has set none, and no popup.
func limitsWorld(t *testing.T) *World {
	t.Helper()
	w := NewWorld(t, forPR(t, "ml1"))
	w.Set("waiting.popup_after", `"0"`)
	return w
}

func (w *World) configFile() string {
	w.t.Helper()
	b, err := os.ReadFile(w.path("config/agentbus/config.toml"))
	if err != nil {
		w.t.Fatal(err)
	}
	return string(b)
}

// agentbusIn runs the real agentbus on the world's settings as they are now, env
// added last, and is what it said and its status.
func (w *World) agentbusIn(env []string, args ...string) (string, int) {
	w.t.Helper()
	bin := filepath.Join(filepath.Dir(binary(w.t)), "agentbus")
	c := exec.Command(bin, args...)
	c.Env = append(append(os.Environ(), "XDG_CONFIG_HOME="+w.path("config"), "HOME="+w.Home), env...)
	out, err := c.CombinedOutput()
	var ex *exec.ExitError
	if err != nil && !errors.As(err, &ex) {
		w.t.Fatal(err)
	}
	return string(out), c.ProcessState.ExitCode()
}

// limitRow opens the settings on key. openSettings takes the last key on the page for
// the selected one's, and a limit's help may name another.
func (s *Screen) limitRow(t *testing.T, key string) {
	t.Helper()
	s.Type("/set " + key)
	s.Press(KeyEnter)
	s.Until(6*time.Second, "the settings are on "+key, func() bool {
		for y := range s.rows {
			if l := s.Line(y); strings.Contains(l, "▶") && strings.Contains(l, key) {
				return true
			}
		}
		return false
	})
}

// editsTo opens the setting key for editing and replaces its text with v.
func (s *Screen) editsTo(t *testing.T, key, v string) {
	t.Helper()
	s.limitRow(t, key)
	s.Settle(200*time.Millisecond, 2*time.Second)
	s.Press(KeyEnter)
	s.Settle(200*time.Millisecond, 2*time.Second)
	for range 12 {
		s.Press("\x7f")
	}
	s.Type(v)
	s.Settle(300*time.Millisecond, 3*time.Second)
}

// flat is the screen's text on one line: a sentence wrapped by the page is whole.
func flat(s *Screen) string {
	var b []string
	for y := range s.rows {
		b = append(b, strings.Fields(strings.NewReplacer("│", " ", "┃", " ").Replace(s.Line(y)))...)
	}
	return strings.Join(b, " ")
}

// TestMl1AnAgentIsRefused: no form of agentbus config writes one of the limits. It
// only reads today; a set added later must refuse these.
func TestMl1AnAgentIsRefused(t *testing.T) {
	w := limitsWorld(t)
	w.Set("limits.command_cpu", "200")
	w.Set("limits.command_memory", `"4G"`)
	w.Set("limits.command_time", `"20m"`)
	w.writeConfig()
	before := w.configFile()
	for key, v := range map[string]string{"limits.command_cpu": "900", "limits.command_memory": "off", "limits.command_time": "5h"} {
		for _, args := range [][]string{{"config", "set", key, v}, {"config", "unset", key}} {
			out, code := w.agentbusIn([]string{"AGENT_BUS_AGENT=coder"}, args...)
			if code == 0 {
				t.Errorf("%v: exit 0, want a refusal: %s", args, out)
			}
			if got := w.configFile(); got != before {
				t.Fatalf("%v wrote the file:\n%s", args, got)
			}
		}
	}
}

// TestMl1ThePersonSetsThem: Shift+C writes each, and the next agentbus run --cap
// holds to it: a flag above it is refused with the value just set.
func TestMl1ThePersonSetsThem(t *testing.T) {
	for _, c := range []struct{ key, value, line, flag, above, names string }{
		{"limits.command_cpu", "300", "command_cpu = 300", "--cpu", "400", "300"},
		{"limits.command_memory", "3G", `command_memory = "3G"`, "--mem", "4G", "3G"},
		{"limits.command_time", "7m", `command_time = "7m"`, "--time", "8m", "7m"},
	} {
		t.Run(c.key, func(t *testing.T) {
			w := limitsWorld(t)
			s := w.Launch(refCols, refRows)
			s.Settle(500*time.Millisecond, 6*time.Second)
			s.editsTo(t, c.key, c.value)
			if strings.Contains(w.configFile(), c.line) {
				t.Fatal("typing wrote it, before Enter")
			}
			s.Press(KeyEnter)
			s.Until(5*time.Second, "the file has "+c.line, func() bool { return strings.Contains(w.configFile(), c.line) })
			if !strings.Contains(flat(s), "Machine limits") {
				t.Errorf("the page has no heading Machine limits:\n%s", s.Text())
			}
			out, code := w.agentbusIn(nil, "run", "--cap", c.flag, c.above, "--", "true")
			if code != 2 || !strings.Contains(out, c.key) || !strings.Contains(out, c.names) {
				t.Errorf("run --cap %s %s: exit %d, want it refused by the value set: %s", c.flag, c.above, code, out)
			}
			s.Press("d")
			s.Settle(300*time.Millisecond, 3*time.Second)
			s.Press("y")
			s.Until(5*time.Second, "d, y: the default is back", func() bool { return !strings.Contains(w.configFile(), strings.Fields(c.line)[0]) })
		})
	}
}

// TestMl1TheCPURowSaysCores: what is typed is said in cores of this machine, while
// it is typed and once it is written.
func TestMl1TheCPURowSaysCores(t *testing.T) {
	n := runtime.NumCPU()
	three := fmt.Sprintf("300 %% = 3 of %d cores", n)
	if n < 3 {
		three = fmt.Sprintf("more than the %d cores here: no effect", n)
	}
	for _, c := range []struct{ value, want string }{
		{"100", fmt.Sprintf("100 %% = 1 of %d cores", n)},
		{"150", fmt.Sprintf("150 %% = 1.5 of %d cores", n)},
		{"300", three},
		{fmt.Sprint(n * 100), fmt.Sprintf("%d %% = %d of %d cores", n*100, n, n)},
		{fmt.Sprint(n*100 + 100), fmt.Sprintf("more than the %d cores here: no effect", n)},
		{"0", "no limit"},
	} {
		t.Run(c.value, func(t *testing.T) {
			if c.value == "150" && n == 1 {
				t.Skip("one core: 150 % is more than the machine has")
			}
			w := limitsWorld(t)
			w.Set("limits.command_cpu", "50")
			s := w.Launch(refCols, refRows)
			s.Settle(500*time.Millisecond, 6*time.Second)
			s.editsTo(t, "limits.command_cpu", c.value)
			if text := flat(s); !strings.Contains(text, c.want) || !strings.Contains(text, "next command") {
				t.Errorf("typing %s does not say %q, from the next command:\n%s", c.value, c.want, s.Text())
			}
			s.Press(KeyEnter)
			s.Until(5*time.Second, "it is written", func() bool { return strings.Contains(w.configFile(), "command_cpu = "+c.value+"\n") })
			s.Until(5*time.Second, "the row says "+c.want, func() bool { return strings.Contains(flat(s), c.want) })
		})
	}
}

// TestMl1TheMemoryRowSaysWhatDecides: an agent's command is inside the agent's cap
// and the slice's: the row names the smaller when it is under the command's own, for
// what is typed and for the default nobody wrote.
func TestMl1TheMemoryRowSaysWhatDecides(t *testing.T) {
	const agent, slice = "limits.agent_memory_max", "limits.holder_memory_max"
	for name, c := range map[string]struct{ agent, slice, typed, says, by string }{
		"the agent's":               {"1G", "2G", "3G", "1 GB at most", agent},
		"the slice's":               {"off", "2G", "3G", "2 GB at most", slice},
		"the slice's, the smaller":  {"2G", "1G", "3G", "1 GB at most", slice},
		"its own, as much":          {"3G", "off", "3G", "3 GB of ", ""},
		"its own":                   {"4G", "off", "3G", "3 GB of ", ""},
		"off is held too":           {"1G", "off", "off", "1 GB at most", agent},
		"the default, not written":  {"1G", "off", "", "1 GB at most", agent},
		"the default, under theirs": {"9G", "off", "", "8 GB of ", ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := limitsWorld(t)
			w.Set(agent, fmt.Sprintf("%q", c.agent))
			w.Set(slice, fmt.Sprintf("%q", c.slice))
			s := w.Launch(refCols, refRows)
			s.Settle(500*time.Millisecond, 6*time.Second)
			if c.typed == "" {
				s.limitRow(t, "limits.command_memory")
			} else {
				s.editsTo(t, "limits.command_memory", c.typed)
			}
			s.Until(5*time.Second, "the row says "+c.says, func() bool { return strings.Contains(flat(s), c.says) })
			s.Settle(300*time.Millisecond, 3*time.Second)
			text := flat(s)
			if c.by != "" && !strings.Contains(text, "at most: "+c.by) {
				t.Errorf("it does not name %s:\n%s", c.by, s.Text())
			}
			if c.by == "" && strings.Contains(text, "at most: limits.") {
				t.Errorf("it names another cap, and none is smaller:\n%s", s.Text())
			}
		})
	}
}

// TestMl1ARefusedValue: one the rule refuses is not written, and the page says why.
func TestMl1ARefusedValue(t *testing.T) {
	for key, c := range map[string]struct{ value, why string }{
		"limits.command_memory": {"70%", "want"},
		"limits.command_time":   {"soon", "want"},
	} {
		t.Run(key, func(t *testing.T) {
			w := limitsWorld(t)
			s := w.Launch(refCols, refRows)
			s.Settle(500*time.Millisecond, 6*time.Second)
			before := w.configFile()
			s.editsTo(t, key, c.value)
			s.Press(KeyEnter)
			s.Until(5*time.Second, "it says why", func() bool { return strings.Contains(flat(s), c.why) })
			if got := w.configFile(); got != before {
				t.Errorf("%s = %s was written:\n%s", key, c.value, got)
			}
		})
	}
}

// TestMl1ARunSaysItHasNoCPUCap: a capped run whose CPU cap nothing can apply says
// so, runs its command and ends as it does. Here it is a run inside another, with
// no systemd-run on the PATH; without a CPU cap it says nothing.
func TestMl1ARunSaysItHasNoCPUCap(t *testing.T) {
	w := limitsWorld(t)
	w.writeConfig()
	empty := t.TempDir()
	bin := filepath.Join(filepath.Dir(binary(w.t)), "agentbus")
	run := func(cpu ...string) (string, int) {
		args := append([]string{"run", "--cap", "--mem", "2G", "--time", "1m", "--", bin, "run", "--cap", "--mem", "1G", "--time", "30s"}, cpu...)
		return w.agentbusIn([]string{"PATH=" + empty}, append(args, "--", "/bin/sh", "-c", "echo it-ran; exit 7")...)
	}
	if out, code := run("--cpu", "100"); code != 7 || !strings.Contains(out, "it-ran") || !strings.Contains(out, "no CPU cap here") {
		t.Errorf("exit %d, want 7, the command run and \"no CPU cap here\": %s", code, out)
	}
	if out, code := run(); code != 7 || strings.Contains(out, "CPU cap") {
		t.Errorf("without --cpu: exit %d, want 7 and no word of a CPU cap: %s", code, out)
	}
}
