package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/cpusplit"
	"github.com/netbja/agent-bus-monitor/internal/hostsize"
	"github.com/netbja/agent-bus-monitor/internal/runslot"
	"github.com/netbja/agent-bus-monitor/notify"
)

// machineLimitKeys are the settings limits machine shows, in its order.
var machineLimitKeys = []string{"limits.command_slots", "limits.command_memory", "limits.command_cpu", "limits.command_wait", "limits.command_time",
	"limits.agent_memory_max", "limits.holder_memory_high", "limits.holder_memory_max"}

// runLimitsMachine is agentbus limits machine (remote-nodes §3.1): what this
// machine has, what auto makes of it, the runs going, and what used the
// agents' CPU. Read only; no project, no broker.
func runLimitsMachine(getenv func(string) string, cgroups, proc string, stdout, stderr io.Writer) int {
	r := config.Machine(getenv)
	auto, size := autoSize(r)

	fmt.Fprintf(stdout, "This machine: %s cores, %s of RAM\n", trimFloat(size.Cores), sizeOrUnknown(size.RAM))
	if size.Quota > 0 {
		fmt.Fprintf(stdout, "  a CPU quota above agentbus gives those %s cores\n", trimFloat(size.Quota))
	}
	if size.Mem > 0 {
		fmt.Fprintf(stdout, "  a memory limit above agentbus: %s\n", gibText(size.Mem))
	}
	if l := loadLine(proc); l != "" {
		fmt.Fprintln(stdout, l)
	}

	fmt.Fprintln(stdout, "\nSettings (config.toml, the person's):")
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	for _, k := range machineLimitKeys {
		g := r.Get(k)
		source := g.Source
		if g.Invalid {
			source += ", refused: the default applies"
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", k, limitText(k, g, auto, size), source)
	}
	_ = tw.Flush()

	fmt.Fprintln(stdout, "\nCapped runs:", slotsLine(getenv, r, auto))

	agents, upper, err := cpusplit.Read(cgroups, proc)
	if err != nil {
		fmt.Fprintln(stderr, "agentbus limits machine: the agents' CPU:", err)
		return 1
	}
	if len(agents) == 0 {
		fmt.Fprintln(stdout, "\nCPU of the agents: none runs in a cgroup of its own here, so it cannot be split.")
		return 0
	}
	fmt.Fprintln(stdout, "\nCPU of the agents that run now, since each was launched:")
	tw = tabwriter.NewWriter(stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "CPU\tcapped runs\tother children\tclient\tcores, average\t  agent")
	var sum cpusplit.Agent
	for _, a := range agents {
		sum.Capped, sum.Children, sum.Client = sum.Capped+a.Capped, sum.Children+a.Children, sum.Client+a.Client
		splitRow(tw, a)
	}
	sum.Name = "all"
	splitRow(tw, sum)
	_ = tw.Flush()
	if upper || r.Bool("code_intel.enabled") {
		fmt.Fprintln(stdout, "code-intel's language servers count as capped runs here: the runs themselves used that much or less.")
	}
	return 0
}

func splitRow(w io.Writer, a cpusplit.Agent) {
	pct := func(x float64) string {
		if a.Total() == 0 {
			return "-"
		}
		return strconv.Itoa(int(100*x/a.Total()+.5)) + "%"
	}
	cores := "-"
	if a.Age > 0 {
		cores = strconv.FormatFloat(a.Total()/a.Age, 'f', 2, 64)
	}
	fmt.Fprintf(w, "%.0f s\t%s\t%s\t%s\t%s\t  %s\n", a.Total(), pct(a.Capped), pct(a.Children), pct(a.Client), cores, a.Name)
}

// limitText is a key's value, and what auto or a percentage gives here.
func limitText(key string, g config.Resolved, auto hostsize.Auto, size hostsize.Size) string {
	switch v := g.Value.(type) {
	case time.Duration:
		return shortDuration(v)
	case int:
		if v == 0 {
			return "off"
		}
		return strconv.Itoa(v) + "%"
	case string:
		switch {
		case v == config.Auto && key == "limits.command_slots":
			return "auto = " + strconv.Itoa(auto.Slots)
		case v == config.Auto:
			if auto.Mem == 0 {
				return "auto = " + gibText(softFloor)
			}
			return "auto = " + gibText(auto.Mem)
		case strings.HasSuffix(v, "%") && size.RAM > 0:
			if b, err := config.LimitBytes(v, size.RAM); err == nil {
				if n, err := strconv.ParseInt(b, 10, 64); err == nil {
					return v + " = " + gibText(n)
				}
			}
		}
		return v
	}
	return fmt.Sprint(g.Value)
}

// slotsLine is the runs going and waiting.
func slotsLine(getenv func(string) string, r config.Resolver, auto hostsize.Auto) string {
	most := r.String("limits.command_slots")
	if most == "off" {
		return "no limit of runs at once, so they are not counted"
	}
	if most == config.Auto {
		most = strconv.Itoa(auto.Slots)
	}
	dir := notify.StateDir(getenv)
	if dir == "" {
		return "not counted: no state folder (XDG_STATE_HOME or HOME)"
	}
	held, waiting, ok, err := runslot.Going(filepath.Join(dir, "slots"))
	if err != nil {
		return "not counted: " + err.Error()
	}
	if !ok {
		return most + " at most; this system does not tell how many are going"
	}
	return fmt.Sprintf("%d going, %s at most, %d waiting", held, most, waiting)
}

// loadLine is the load and the CPU pressure, "" where the host tells neither.
func loadLine(proc string) string {
	b, err := os.ReadFile(filepath.Join(proc, "loadavg"))
	f := strings.Fields(string(b))
	if err != nil || len(f) == 0 {
		return ""
	}
	line := "  load " + f[0] + " over the last minute"
	b, _ = os.ReadFile(filepath.Join(proc, "pressure", "cpu"))
	if _, v, ok := strings.Cut(string(b), "some avg10="); ok {
		if v, _, ok = strings.Cut(v, " "); ok {
			line += "; some task waited for a CPU " + v + "% of the last 10 s"
		}
	}
	return line
}

func sizeOrUnknown(n int64) string {
	if n == 0 {
		return "an unknown amount"
	}
	return gibText(n)
}

// gibText is n bytes for a reader: 9.3G.
func gibText(n int64) string { return trimFloat(math.Round(float64(n)/(1<<30)*10)/10) + "G" }

func trimFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// shortDuration is 10m, not 10m0s.
func shortDuration(d time.Duration) string {
	if d == 0 {
		return "0"
	}
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// userCgroups is where this account's own cgroups are: another account's
// agents are not this one's to list.
func userCgroups() string {
	uid := strconv.Itoa(os.Getuid())
	return filepath.Join(cgroot.Default().Mount, "user.slice", "user-"+uid+".slice")
}
