package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/netbja/agent-bus-monitor/config"
)

// No test of this package reads the host's config.toml (TestMain): a person's
// code_intel.enabled = true failed TestDoctorNamesAgyRisks, a board.wip_limit
// of 1 TestRequestWorkBranchCLI (doctor-test-host-config). The test binary
// runs itself again with such a host, and there sees the defaults.
func TestPackageReadsNoHostConfig(t *testing.T) {
	const child = "AGENTBUS_TEST_HOSTCONFIG_CHILD"
	if os.Getenv(child) != "" {
		f := config.Load(config.Path(os.Getenv), "config.toml")
		for _, name := range []string{"code_intel.enabled", "board.wip_limit"} {
			k, ok := config.Lookup(name)
			if !ok {
				t.Fatalf("%s is not a setting", name)
			}
			if got := config.ProjectValue(f, nil, "demo", name).Value; got != k.Default {
				t.Errorf("%s = %v from the host's config.toml, want its default %v", name, got, k.Default)
			}
		}
		return
	}
	// The host's folder as XDG_CONFIG_HOME, then as HOME/.config alone.
	home := t.TempDir()
	xdg := filepath.Join(home, ".config")
	if err := os.MkdirAll(filepath.Join(xdg, "agentbus"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(xdg, "agentbus", "config.toml")
	if err := os.WriteFile(path, []byte("[code_intel]\nenabled = true\n[board]\nwip_limit = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := config.ProjectValue(config.Load(path, "config.toml"), nil, "demo", "code_intel.enabled").Value; v != true {
		t.Fatalf("the host's file is not read as written: code_intel.enabled = %v", v)
	}
	for name, env := range map[string][]string{
		"XDG_CONFIG_HOME": {"XDG_CONFIG_HOME=" + xdg},
		"HOME":            {"XDG_CONFIG_HOME=", "HOME=" + home},
	} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestPackageReadsNoHostConfig$", "-test.v")
		cmd.Env = append(append(os.Environ(), child+"=1"), env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
}
