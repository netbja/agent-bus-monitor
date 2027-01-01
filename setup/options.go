package setup

import (
	"fmt"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Options are setup.sh's flags.
type Options struct {
	Sub                        string // install, update, uninstall, status, rotate-redis-password, acl
	ACL                        string // acl's state: on or off
	BinDir                     string
	DryRun, Force              bool
	StartDocker, InstallSkills bool
	NoRedis                    bool // broker.redis is off: no container is looked for
	Yes, Purge                 bool
	// Without is --without-project, repeated: acl on and
	// rotate-redis-password go on without these projects' reviewer users
	// (reviewer-acl-template-guard).
	Without []string
}

// SkillsHome and SkillsRef are where the external skills go, and their pin.
func SkillsHome(getenv func(string) string) string {
	base := getenv("XDG_DATA_HOME")
	if base == "" {
		base = getenv("HOME") + "/.local/share"
	}
	return base + "/agentbus/skills/mattpocock"
}

func SkillsRef(getenv func(string) string) string {
	if r := getenv("SKILLS_REF"); r != "" {
		return r
	}
	return "v1.3.1"
}

// ParseArgs reads setup.sh's command line. It returns -1 to go on, or the
// exit code after printing the help (0) or a refusal (1), as setup.sh does.
func ParseArgs(args []string, getenv func(string) string, o *Output) (Options, int) {
	opt := Options{Sub: "install", StartDocker: true, InstallSkills: true, BinDir: getenv("BIN_DIR")}
	if opt.BinDir == "" {
		opt.BinDir = getenv("HOME") + "/.local/bin"
	}
	if len(args) > 0 {
		switch args[0] {
		case "install", "update", "uninstall", "status", "rotate-redis-password":
			opt.Sub, args = args[0], args[1:]
		case "acl":
			if len(args) < 2 || (args[1] != "on" && args[1] != "off") {
				o.Fatal("acl takes on or off: ./setup.sh acl on|off (see --help)")
				return opt, 1
			}
			opt.Sub, opt.ACL, args = "acl", args[1], args[2:]
		}
	}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--bin-dir":
			if i+1 >= len(args) {
				o.Fatal("--bin-dir requires a directory argument")
				return opt, 1
			}
			opt.BinDir = args[i+1]
			i++
		case "--without-project":
			if i+1 >= len(args) || !bus.ValidName(args[i+1]) {
				o.Fatal("--without-project requires a project name (see --help)")
				return opt, 1
			}
			opt.Without = append(opt.Without, args[i+1])
			i++
		case "--dry-run":
			opt.DryRun = true
		case "--force":
			opt.Force = true
		case "--no-docker":
			opt.StartDocker = false
		case "--no-skills":
			opt.InstallSkills = false
		case "--yes", "-y":
			opt.Yes = true
		case "--purge":
			opt.Purge = true
		case "-h", "--help":
			fmt.Fprint(o.out, Usage(getenv))
			return opt, 0
		default:
			o.Fatal("Unknown flag: " + a + " (see --help)")
			return opt, 1
		}
	}
	if (opt.Sub == "rotate-redis-password" || opt.Sub == "acl") && (opt.Purge || opt.Force || !opt.StartDocker || !opt.InstallSkills) {
		o.Fatal(opt.Sub + " takes only --dry-run, --yes and --without-project (see --help)")
		return opt, 1
	}
	if len(opt.Without) > 0 && !(opt.Sub == "acl" && opt.ACL == "on") && opt.Sub != "rotate-redis-password" {
		o.Fatal("--without-project goes only with acl on and rotate-redis-password (see --help)")
		return opt, 1
	}
	if opt.Sub == "uninstall" && opt.DryRun {
		o.Fatal("uninstall has no --dry-run: it asks before every step (run it without --yes to choose)")
		return opt, 1
	}
	if opt.Force && opt.Sub != "update" { // the switch's release warns, once (update hands --force to the install it runs); the next one drops the flag (spec: Settled in review, 2)
		o.Warn("--force has had no effect since v0.20 and is removed in the next release: drop it from your commands")
	}
	return opt, -1
}

// RotateHelp is the help's line for the broker password's rotation.
const RotateHelp = "  ./setup.sh rotate-redis-password [--dry-run] [--yes] [--without-project <p>]  replace the broker's password (each ACL user's with broker.acl on)\n" +
	"  ./setup.sh acl on|off [--dry-run] [--yes] [--without-project <p>]  the broker's ACL users (broker.acl), the person's act;\n" +
	"      a project on the broker with no template here refuses on: --without-project <p> goes on without its reviewer users\n"

// Usage is setup.sh's help text.
func Usage(getenv func(string) string) string {
	return `Agent Bus Monitor — setup

Usage:
  ./setup.sh install   [options]
  ./setup.sh update    [options]          git fetch, fast-forward to the upstream, then install
  ./setup.sh uninstall [--yes] [--purge]  asks before every removal
  ./setup.sh status
` + RotateHelp + `
Install / update options:
  --bin-dir <dir>   Install directory for binaries (default: $HOME/.local/bin)
  --dry-run         Inspect the environment and show the actions, change nothing
  --force           No effect since v0.20 (kept so older commands still run)
  --no-docker       Do not start the Redis broker container
  --no-skills       Do not fetch the external skills nor link role skills
  -h, --help        Show this help

Uninstall options:
  --yes             Accept the cautious default at every step (Redis is stopped, its data kept)
  --purge           Also remove the Redis container and its data without asking

agentbus and busmon are rebuilt on every install, into the repository and into the bin dir,
stamped with the release (agentbus version, busmon --version). agentbus up <project> starts a
project's services and its agents on the project's holder; busmon is your window on it.

Environment variables:
  BIN_DIR           Binary installation directory
  SKILLS_REF        mattpocock/skills tag cloned into ` + SkillsHome(getenv) + ` (default: ` + SkillsRef(getenv) + `)
  NO_COLOR          Disables colorized terminal output
`
}
