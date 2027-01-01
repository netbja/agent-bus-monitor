package hostsize

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/config"
)

const gib = 1 << 30

var defaults = Limits{HolderHigh: "60%", HolderMax: "70%", AgentMax: "30%"}

// The rule from 1 core to 512 and 2 GiB to 4 TiB (remote-nodes §3.1): never
// 0 slot, no ceiling, and the runs together stay under the soft throttle with
// a share left for the clients.
func TestComputeEverySize(t *testing.T) {
	for _, c := range []struct {
		cores float64
		ram   int64 // GiB
		quota int64 // GiB, 0 none
		slots int
		mem   float64 // GiB
	}{
		{1, 2, 0, 1, 0.6}, {2, 4, 0, 1, 1.2}, {4, 8, 0, 1, 2.4}, {4, 16, 0, 1, 4.8}, {12, 62, 0, 3, 9.3},
		{128, 1024, 0, 32, 14.4}, {8, 1024, 32, 2, 12}, {512, 4096, 0, 128, 14.4},
		{64, 16, 0, 1, 4.8}, // many cores, little memory
		{2.5, 64, 0, 1, 19.2}, {7.9, 64, 0, 1, 19.2},
	} {
		a := Compute(Size{Cores: c.cores, RAM: c.ram * gib, Mem: c.quota * gib}, defaults)
		got := float64(a.Mem) / gib
		if a.Slots != c.slots || got > c.mem+.001 || got < c.mem-.01 {
			t.Errorf("%v cores, %d GiB, quota %d: %d slots of %.3f GiB, want %d of %.1f", c.cores, c.ram, c.quota, a.Slots, got, c.slots, c.mem)
		}
		if total := int64(a.Slots) * a.Mem; total > c.ram*gib/100*60 {
			t.Errorf("%v cores, %d GiB: the runs together take %d, over 60 %% of the RAM", c.cores, c.ram, total)
		}
	}
}

// A key that is off drops out; both holder keys off still count on 60 % of
// the RAM; a memory that is unknown leaves the cores alone.
func TestComputeWithKeysOff(t *testing.T) {
	s := Size{Cores: 16, RAM: 100 * gib}
	for _, c := range []struct {
		s     Size
		l     Limits
		slots int
		mem   int64 // GiB, rounded down
	}{
		{s, Limits{"off", "70%", "30%", 0}, 4, 13},
		{s, Limits{"60%", "off", "30%", 0}, 4, 11},
		{s, Limits{"off", "off", "30%", 0}, 4, 11},
		{s, Limits{"off", "off", "off", 0}, 4, 11},
		{Size{Cores: 4, RAM: 100 * gib}, Limits{"60%", "70%", "off", 0}, 1, 45},
		{Size{Cores: 4, RAM: 100 * gib}, defaults, 1, 30},
		{s, Limits{"8G", "70%", "30%", 0}, 1, 6}, // a size, not a share
		{Size{Cores: 16}, defaults, 4, 0},
		{Size{Cores: 16}, Limits{"16G", "off", "off", 0}, 3, 4},
	} {
		if a := Compute(c.s, c.l); a.Slots != c.slots || a.Mem/gib != c.mem {
			t.Errorf("%+v %+v: %+v, want %d slots of %d GiB", c.s, c.l, a, c.slots, c.mem)
		}
	}
}

// Slots the person set share the same budget, above auto and below it; auto
// and off leave the machine's number.
func TestComputeWithTheSlotsSet(t *testing.T) {
	s := Size{Cores: 12, RAM: 64 * gib}
	for _, c := range []struct {
		key   string
		slots int
		mem   int64 // GiB
	}{{"\"auto\"", 3, 12}, {"\"off\"", 3, 12}, {"4", 4, 9}, {"\"6\"", 6, 6}, {"2", 2, 18}, {"1", 1, 32}} {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "agentbus"), 0o755); err != nil {
			t.Fatal(err)
		}
		text := "[limits]\nholder_memory_high = \"48G\"\nholder_memory_max = \"50G\"\nagent_memory_max = \"32G\"\ncommand_slots = " + c.key + "\n"
		if err := os.WriteFile(filepath.Join(dir, "agentbus", "config.toml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		r := config.Machine(func(k string) string { return map[string]string{"XDG_CONFIG_HOME": dir}[k] })
		if a := Compute(s, LimitsOf(r)); a.Slots != c.slots || a.Mem != c.mem*gib {
			t.Errorf("command_slots %s: %+v, want %d of %d GiB", c.key, a, c.slots, c.mem)
		}
	}
}

// Every cgroup from the mount down counts, a parent's too, which Go does not
// read; agentbus's own and what is below them do not.
func TestReadWalksUpTheCgroups(t *testing.T) {
	const user = "user.slice/user-1000.slice"
	for _, c := range []struct {
		name, self string
		files      map[string]string
		cores      float64
		quota      float64
		mem        int64
	}{
		{"none", user + "/x.scope", map[string]string{user + "/cpu.max": "max 100000\n", user + "/memory.max": "max\n"}, 64, 0, 0},
		{"on a parent", user + "/user@1000.service/app.slice/x.scope",
			map[string]string{user + "/cpu.max": "800000 100000\n", user + "/memory.max": "34359738368\n"}, 8, 8, 32 * gib},
		{"on its own", user + "/x.scope", map[string]string{user + "/x.scope/cpu.max": "150000 100000\n"}, 1.5, 1.5, 0},
		{"the lowest of two", user + "/x.scope", map[string]string{user + "/cpu.max": "400000 100000\n", user + "/x.scope/cpu.max": "800000 100000\n"}, 4, 4, 0},
		{"above the affinity", user + "/x.scope", map[string]string{user + "/cpu.max": "9900000 100000\n"}, 64, 0, 0},
		{"a container's root", "", map[string]string{"cpu.max": "200000 100000\n", "memory.max": "2147483648\n"}, 2, 2, 2 * gib},
		{"agentbus's own caps", user + "/agentbus.slice/agentbus-demo-v1-coder-t1.scope/client",
			map[string]string{user + "/agentbus.slice/memory.max": "1073741824\n", user + "/agentbus.slice/agentbus-demo-v1-coder-t1.scope/cpu.max": "100000 100000\n"}, 64, 0, 0},
		{"unreadable words", user + "/x.scope", map[string]string{user + "/cpu.max": "what\n", user + "/memory.max": "-3\n"}, 64, 0, 0},
		{"above the mount", "../../x.scope", nil, 64, 0, 0},
	} {
		mount := t.TempDir()
		for name, text := range c.files {
			p := filepath.Join(mount, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		fs := cgroot.FS{Mount: mount, GOOS: "linux", ProcSelf: func() ([]byte, error) { return []byte("0::/" + c.self + "\n"), nil }}
		if s := read(fs, 64, 99*gib); s.Cores != c.cores || s.Quota != c.quota || s.Mem != c.mem || s.RAM != 99*gib {
			t.Errorf("%s: %+v", c.name, s)
		}
	}
	mac := cgroot.FS{GOOS: "darwin", ProcSelf: func() ([]byte, error) { return nil, os.ErrNotExist }}
	if s := read(mac, 10, 16*gib); s != (Size{Cores: 10, RAM: 16 * gib}) {
		t.Errorf("no cgroups: %+v", s)
	}
}

// This machine, whatever it is, gives a usable answer.
func TestReadHere(t *testing.T) {
	s := Read()
	if a := Compute(s, defaults); s.Cores <= 0 || s.RAM <= 0 || a.Slots < 1 || a.Mem <= 0 {
		t.Errorf("%+v %+v", s, a)
	}
}
