package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"

	"github.com/netbja/agent-bus-monitor/codeintel"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// agentbus code-intel install (code-intel §10, step 3): the person's, per
// host, at a terminal. It shows each pinned binary (version, source,
// checksum) and the directory, then installs only on a typed yes; a
// mismatch installs nothing. An agent is refused: the ask an agent would
// open is step 3b. code-intel pins shows each binary's state; --changed is
// the line agentbus update prints when the pins moved.

type codeIntelInstallDeps struct {
	Getenv   func(string) string
	Ancestor func(context.Context) (string, error)
	IsTTY    func() bool
	In       io.Reader
	Pins     func() (codeintel.Pins, error)
	Platform string // GOOS/GOARCH
	Environ  []string
	Go       func(ctx context.Context, argv, env []string) ([]byte, error)
}

func realCodeIntelInstallDeps() codeIntelInstallDeps {
	return codeIntelInstallDeps{Getenv: os.Getenv, Ancestor: agentcaller.Ancestor, IsTTY: stdinIsTerminal, In: os.Stdin,
		Pins: codeintel.LoadPins, Platform: runtime.GOOS + "/" + runtime.GOARCH, Environ: os.Environ(),
		Go: func(ctx context.Context, argv, env []string) ([]byte, error) {
			c := exec.CommandContext(ctx, argv[0], argv[1:]...)
			c.Env = env
			return c.CombinedOutput()
		}}
}

func (d codeIntelInstallDeps) install() (*codeintel.Install, error) {
	p, err := d.Pins()
	if err != nil {
		return nil, err
	}
	return &codeintel.Install{Pins: p, Dir: p.BinDir(d.Getenv), Platform: d.Platform, Environ: d.Environ, Go: d.Go}, nil
}

const codeIntelInstallUsage = "usage: agentbus code-intel install"

func runCodeIntelInstall(ctx context.Context, d codeIntelInstallDeps, args []string, out, errw io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(errw, codeIntelInstallUsage)
		return 2
	}
	if why := agentcaller.Refuse(ctx, d.Getenv, d.Ancestor, "installing code-intel's binaries", "agentbus code-intel install"); why != "" {
		fmt.Fprintln(errw, "code-intel install: "+why+"; ask the person to run agentbus code-intel install in their own shell (an agent's ask is step 3b)")
		return 1
	}
	if d.IsTTY == nil || !d.IsTTY() {
		fmt.Fprintln(errw, "code-intel install: it asks for a typed yes: run agentbus code-intel install in your terminal")
		return 1
	}
	in, err := d.install()
	if err != nil {
		fmt.Fprintln(errw, "code-intel install: "+err.Error())
		return 1
	}
	if in.Dir == "" {
		fmt.Fprintln(errw, "code-intel install: no HOME: there is nowhere to install them")
		return 1
	}
	todo := 0
	fmt.Fprintf(out, "code-intel binaries (pins %s, %s), into %s:\n", in.Pins.Version, in.Platform, in.Dir)
	for i, s := range in.Check() {
		b := in.Pins.Binaries[i]
		fmt.Fprintf(out, "  %s %s  go install %s@%s (toolchain %s)  sha256 %s  [%s]\n", b.Name, b.Tag, b.Module, b.Tag, in.Pins.Toolchain, cmpDash(b.SHA256[in.Platform]), s.State)
		if s.State != codeintel.PinOK {
			todo++
		}
	}
	if todo == 0 {
		fmt.Fprintln(out, "all installed with their pinned checksums: nothing to do")
		return 0
	}
	fmt.Fprintf(out, "Type yes to build and install %d binaries (each kept only if its checksum is the pin): ", todo)
	answer, _ := bufio.NewReader(d.In).ReadString('\n')
	if answer != "yes\n" && answer != "yes" {
		fmt.Fprintln(out, "\nnothing installed")
		return 1
	}
	if err := in.Run(ctx); err != nil {
		fmt.Fprintln(errw, "code-intel install: "+err.Error())
		return 1
	}
	fmt.Fprintln(out, "installed into "+in.Dir+"; the relay runs them from there by full path")
	return 0
}

func cmpDash(s string) string {
	if s == "" {
		return "(no pin for this platform)"
	}
	return s
}

// runCodeIntelPins is code-intel pins [--changed]: anyone's, read-only.
func runCodeIntelPins(d codeIntelInstallDeps, args []string, out, errw io.Writer) int {
	changed := len(args) == 1 && args[0] == "--changed"
	if len(args) > 1 || len(args) == 1 && !changed {
		fmt.Fprintln(errw, "usage: agentbus code-intel pins [--changed]")
		return 2
	}
	in, err := d.install()
	if err != nil {
		fmt.Fprintln(errw, "code-intel pins: "+err.Error())
		return 1
	}
	if changed {
		if codeintel.Changed(in.Pins, d.Getenv, d.Platform) {
			fmt.Fprintln(out, "code-intel pins changed: run agentbus code-intel install")
		}
		return 0
	}
	for _, l := range pinLines(in) {
		fmt.Fprintln(out, l)
	}
	return 0
}

// pinLines are each pinned binary's state, as code-intel pins and roles
// doctor show it.
func pinLines(in *codeintel.Install) []string {
	var lines []string
	for _, s := range in.Check() {
		mark := "✓"
		if s.State != codeintel.PinOK {
			mark = "✗"
		}
		l := fmt.Sprintf("%s %s %s %s", mark, s.Name, s.Tag, s.State)
		switch {
		case s.State == codeintel.PinOK:
			l += " " + s.Path
		case s.State == codeintel.PinMissing:
			l += ": run agentbus code-intel install"
		default:
			l += ": " + s.Why + "; run agentbus code-intel install"
		}
		lines = append(lines, l)
	}
	return lines
}

// doctorCodeIntelLines are roles doctor's code-intel section (§8): per role
// of the manifest, whether its launch in project declares the relay, or
// why not (only only's, when set: roles doctor --agent); then each pinned
// binary's state on platform.
func doctorCodeIntelLines(m *rolecfg.Manifest, getenv func(string) string, project, platform, only string) []string {
	lines := []string{"code-intel (" + project + "):"}
	for _, role := range m.RoleNames() {
		if only != "" && role != only {
			continue
		}
		p, err := m.Resolve(role)
		if err != nil {
			lines = append(lines, fmt.Sprintf("  %-14s ✗ %v", role, err))
			continue
		}
		if on, why := rolecfg.CodeIntelActive(getenv, p.Client, project, role); on {
			lines = append(lines, fmt.Sprintf("  %-14s ✓ active (%s)", role, p.Client))
		} else {
			lines = append(lines, fmt.Sprintf("  %-14s ✗ %s", role, why))
		}
	}
	pins, err := codeintel.LoadPins()
	if err != nil {
		return append(lines, "  pins: "+err.Error())
	}
	for _, l := range pinLines(&codeintel.Install{Pins: pins, Dir: pins.BinDir(getenv), Platform: platform}) {
		lines = append(lines, "  "+l)
	}
	return lines
}
