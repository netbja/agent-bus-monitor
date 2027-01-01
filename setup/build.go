package setup

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Installer is one install run: the runner, the output, the flags, the
// checkout, and a temp dir for the builds (setup.sh's TMP_DIR).
type Installer struct {
	R    Runner
	O    *Output
	Opt  Options
	Repo string
	Tmp  string
	Rev  string // git describe of the checkout, read once (RepoRev)
	// Getenv reads the environment (HOME, XDG dirs, SKILLS_REPO, SKILLS_REF).
	Getenv func(string) string
	// Now is the clock for backup names (setup.sh's date +%Y%m%d%H%M%S).
	Now func() time.Time
	// Setenv changes setup's own environment (the PATH after installing Go).
	Setenv func(k, v string) error
	// Probe and Sleep are the port check and the wait (PortOpen, time.Sleep
	// when nil).
	Probe func(host string, port int) bool
	Sleep func(time.Duration)
	// Script is the installer update execs after the pull (the thin script
	// that started this run; the repository's setup.sh when empty), and Exec
	// replaces this process with it: argv without argv[0], the environment.
	Script string
	Exec   func(path string, args, env []string) error

	// SkillsEnv is added to the link script's environment (agentbus update
	// names the new tree's binary as AGENTBUS_BIN, so an inherited one never
	// links from another build); nil for install.
	SkillsEnv []string

	// BrokerProjects is every project with a footprint on the local broker
	// (bus.ProjectNames), read logged in as user with pw: acl on and the
	// rotation refuse a project there with no template here
	// (reviewer-acl-template-guard). nil: unread, refused.
	BrokerProjects func(ctx context.Context, user, pw string) ([]string, error)

	// The ACL's drift (acl-sync): BuildID is the acting build's id, bound
	// into the digest; Users dials the local broker as admin for status's
	// drift line; Refuse is the agent refusal, run before the admin file
	// is read (nil: status shows no drift, the person's shell only).
	BuildID string
	// SyncedErr is why acl-synced does not say what the last check or sync saw.
	SyncedErr error
	Users     UsersDialer
	Refuse    func(context.Context) string

	saidDirty bool // the dirty tree is said once per install
}

// RepoRev is setup.sh's REPO_REV: git describe --tags --always --dirty.
func (in *Installer) RepoRev(ctx context.Context) string {
	out, err := in.R.Run(ctx, Cmd{Name: "git", Args: []string{"-C", in.Repo, "describe", "--tags", "--always", "--dirty"}})
	if err != nil || strings.TrimSpace(string(out)) == "" {
		return "unknown revision"
	}
	return strings.TrimSpace(string(out))
}

// BuildVersion is the release stamped into both binaries: a v<digit> tag
// description, else dev.
func BuildVersion(rev string) string {
	if len(rev) > 1 && rev[0] == 'v' && rev[1] >= '0' && rev[1] <= '9' {
		return rev
	}
	return "dev"
}

// Tree is the checkout's state in rev (RepoRev: git describe --dirty, which
// counts tracked files only): "dirty" or "clean", "" when the revision is
// unknown (build-id-untracked: an untracked file never makes a build dirty).
func Tree(rev string) string {
	switch {
	case rev == "" || rev == "unknown revision":
		return ""
	case strings.HasSuffix(rev, "-dirty"):
		return "dirty"
	}
	return "clean"
}

// Ldflags are setup.sh's -X flags, written as it writes them, and the tree.
func Ldflags(version, tree, repo, binDir string) string {
	return "-X github.com/netbja/agent-bus-monitor/buildinfo.Version=" + version +
		" -X github.com/netbja/agent-bus-monitor/buildinfo.Tree=" + tree +
		" -X 'github.com/netbja/agent-bus-monitor/buildinfo.Repo=" + repo + "'" +
		" -X 'github.com/netbja/agent-bus-monitor/buildinfo.Bin=" + binDir + "/agentbus'"
}

// BuildAndInstall is setup.sh's build_and_install_binary: a stamped build,
// installed atomically into the repository (where the launch templates run it) and
// into the bin dir (unless that is the repository).
func (in *Installer) BuildAndInstall(ctx context.Context, name, pkg string) error {
	target := filepath.Join(in.Opt.BinDir, name)
	if in.Opt.DryRun {
		in.O.Info(fmt.Sprintf("[dry-run] would compile %s -> %s (and %s/%s)", pkg, target, in.Repo, name))
		return nil
	}
	if Tree(in.Rev) == "dirty" && !in.saidDirty {
		in.saidDirty = true
		in.O.Warn("building from modified tracked files (git status): the build id carries +dirty")
	}
	built, err := in.Build(ctx, name, pkg)
	if err != nil {
		return err
	}
	dests := []string{filepath.Join(in.Repo, name)}
	if !sameDir(in.Opt.BinDir, in.Repo) {
		dests = append(dests, target)
	}
	for _, d := range dests {
		if err := InstallFile(built, d); err != nil {
			in.O.Fatal(fmt.Sprintf("could not install %s to %s: %v", name, d, err))
			return err
		}
	}
	in.O.OK(fmt.Sprintf("%s: installed to %s and %s/%s", name, target, in.Repo, name))
	return nil
}

// Build compiles pkg, stamped (Ldflags with in.Repo as the tree), into
// in.Tmp/name and installs nothing: BuildAndInstall installs after it, and
// agentbus update after its snapshot (update spec §3.4 step 3).
func (in *Installer) Build(ctx context.Context, name, pkg string) (string, error) {
	in.O.Info(fmt.Sprintf("Compiling %s (%s)...", name, in.Rev))
	built := filepath.Join(in.Tmp, name)
	ld := Ldflags(BuildVersion(in.Rev), Tree(in.Rev), in.Repo, in.Opt.BinDir)
	out, err := in.R.Run(ctx, Cmd{Name: "go", Args: []string{"build", "-ldflags", ld, "-o", built, pkg}, Dir: in.Repo})
	if err != nil {
		showTail(in.O.err, out)
		in.O.Fatal(fmt.Sprintf("Failed to build %s from %s", name, pkg))
		return "", fmt.Errorf("build %s: %w", name, err)
	}
	return built, nil
}

// InstallFile is setup.sh's install_file: copy beside dst, then rename over
// it, so a running binary is replaced atomically, never rewritten in place.
func InstallFile(src, dst string) error {
	tmp := dst + ".tmp." + strconv.Itoa(os.Getpid())
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// RoleScriptLinks is setup.sh's install_role_script_links: agent-launch
// linked into the bin dir; only a link to this exact file is ours, anything
// else there is left with a warning. agent-spawn went with herdr (agentbus
// pop is its successor): a link an older setup made to it is removed.
func (in *Installer) RoleScriptLinks() {
	if old := filepath.Join(in.Opt.BinDir, "agent-spawn"); OurScriptLink(old, in.Repo) && !in.Opt.DryRun {
		if os.Remove(old) == nil {
			defer in.O.OK("agent-spawn: removed " + old + " (gone with herdr: agentbus pop starts a role)")
		}
	}
	for _, script := range []string{"agent-launch"} {
		target := filepath.Join(in.Opt.BinDir, script)
		source := filepath.Join(in.Repo, "scripts", script)
		_, lerr := os.Lstat(target)
		switch {
		case OurScriptLink(target, in.Repo):
			in.O.OK(script + ": linked to " + source)
		case lerr == nil:
			in.O.Warn(target + " exists and is not this repository's " + script + " link; left as it is")
		case in.Opt.DryRun:
			in.O.Info("[dry-run] would link " + target + " -> " + source)
		case os.Symlink(source, target) == nil:
			in.O.OK(script + ": linked to " + source)
		default:
			in.O.Warn("could not link " + target + " -> " + source)
		}
	}
}

// OurScriptLink is setup.sh's our_role_script_link: a symlink to exactly
// this checkout's script of the same name.
func OurScriptLink(link, repo string) bool {
	got, err := os.Readlink(link)
	return err == nil && got == filepath.Join(repo, "scripts", filepath.Base(link))
}

// sameDir is setup.sh's same_dir: the same directory, by name (even one
// that is gone) or, when both exist, once symlinks are resolved.
func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	if !isDirPath(a) || !isDirPath(b) {
		return false
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}

func isDirPath(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }

// showTail is setup.sh's show_log: the last 15 lines, indented by six.
func showTail(w io.Writer, log []byte) {
	lines := strings.Split(strings.TrimRight(string(log), "\n"), "\n")
	if len(lines) > 15 {
		lines = lines[len(lines)-15:]
	}
	for _, l := range lines {
		fmt.Fprintln(w, "      "+l)
	}
}
