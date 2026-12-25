package setup

import (
	"context"
	"github.com/netbja/agent-bus-monitor/config"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// isOurBinary is setup.sh's is_our_binary: a binary that answers like
// agentbus or busmon.
func (in *Installer) isOurBinary(ctx context.Context, p string) bool {
	switch filepath.Base(p) {
	case "agentbus":
		out, _ := in.R.Run(ctx, Cmd{Name: p, Args: []string{"version"}, Stdout: true})
		return strings.Contains(string(out), "agentbus protocol")
	case "busmon":
		if out, _ := in.R.Run(ctx, Cmd{Name: p, Args: []string{"--version"}, Stdout: true}); strings.Contains(string(out), "busmon version") {
			return true
		}
		out, _ := in.R.Run(ctx, Cmd{Name: p, Args: []string{"--help"}})
		return strings.Contains(string(out), "-project")
	}
	return false
}

// Uninstall is setup.sh uninstall: every step asks (--yes takes the
// cautious default) and removes only what setup made. The broker is stopped
// or purged only when this checkout owns its container.
func (in *Installer) Uninstall(ctx context.Context, p *Prompter) int {
	o := in.O
	o.Step("Agent Bus Monitor — uninstall")
	abort := false
	ask := func(q string, def bool) bool {
		if abort {
			return false
		}
		yes, err := Ask(o, p, q, def)
		if err != nil {
			abort = true
		}
		return yes
	}
	// The project services first, while an agentbus is still there to remove them.
	if svcs := in.serviceLines(ctx); len(svcs) > 0 {
		n := strconv.Itoa(len(svcs))
		if ask("stop and remove the "+n+" project services (dispatch/missions/holder units; their data and logs are kept)?", true) {
			ab := filepath.Join(in.Opt.BinDir, "agentbus")
			if !isExec(ab) {
				ab = filepath.Join(in.Repo, "agentbus")
			}
			if out, err := in.R.Run(ctx, Cmd{Name: ab, Args: []string{"service", "remove", "--all"}}); err == nil {
				o.OK("removed " + n + " project services")
			} else {
				showTail(o.err, out)
				o.Fatal("some project services could not be stopped or removed (agentbus service list); nothing else was removed")
				return 1
			}
		}
		if abort {
			return 1
		}
	}
	if _, installed := in.nativeBroker(ctx); installed && ask("stop and remove the native broker's service (its projects' files are kept)?", true) {
		ab := filepath.Join(in.Opt.BinDir, "agentbus")
		if !isExec(ab) {
			ab = filepath.Join(in.Repo, "agentbus")
		}
		if out, err := in.R.Run(ctx, Cmd{Name: ab, Args: []string{"broker", "remove"}}); err != nil {
			showTail(o.err, out)
			o.Fatal("the native broker's service could not be removed (agentbus broker status); nothing else was removed")
			return 1
		}
		o.OK("removed the native broker's service")
	}
	if abort {
		return 1
	}
	remove := func(p string) {
		if ask("remove "+p+"?", true) {
			_ = os.Remove(p)
			o.OK("removed " + p)
		} else if !abort {
			o.Info("kept " + p)
		}
	}
	// Each step in setup.sh's order; a question with no terminal ends the run
	// there, as log_fatal does.
	for _, step := range []func(){
		func() {
			for _, name := range []string{"agentbus", "busmon"} {
				if b := filepath.Join(in.Opt.BinDir, name); !abort && isExec(b) && in.isOurBinary(ctx, b) {
					remove(b)
				}
			}
		},
		func() {
			for _, script := range []string{"agent-launch", "agent-spawn"} {
				if l := filepath.Join(in.Opt.BinDir, script); !abort && OurScriptLink(l, in.Repo) {
					remove(l)
				}
			}
		},
		func() {
			if links := in.OurSkillLinks(); len(links) > 0 && ask("remove the "+strconv.Itoa(len(links))+" role-skill links (symlinks only)?", true) {
				for _, l := range links {
					_ = os.Remove(l)
				}
				o.OK("removed " + strconv.Itoa(len(links)) + " role-skill links")
			}
		},
		func() { in.removeSkills(ctx, ask) },
		func() { in.stopBroker(ctx, ask, p) },
	} {
		if step(); abort {
			return 1
		}
	}
	o.Info("The repository and its built copies (" + in.Repo + "/agentbus, busmon) are left in place.")
	return 0
}

func (in *Installer) removeSkills(ctx context.Context, ask func(string, bool) bool) {
	home := SkillsHome(in.Getenv)
	if SkillsOurs(home) {
		changes, err := in.R.Run(ctx, Cmd{Name: "git", Args: []string{"-C", home, "status", "--porcelain"}, Stdout: true})
		if err != nil || len(changes) > 0 {
			in.O.Warn(home + " has local changes, or git cannot read it: kept")
		} else if ask("remove the external skills folder "+home+"?", true) {
			_ = os.RemoveAll(home)
			in.O.OK("removed " + home)
		}
	} else if _, err := os.Lstat(home); err == nil {
		in.O.Info(home + " was not created by setup: kept")
	}
}

// stopBroker purges (--purge, or yes to the question) or stops the broker,
// from this checkout only (spec: Safety, layer 2).
func (in *Installer) stopBroker(ctx context.Context, ask func(string, bool) bool, p *Prompter) {
	state := in.RedisState(ctx)
	cc := ComposeCmd(ctx, in.R, in.runtime())
	if state == "absent" || cc == "" || !in.mayCompose(ctx, "left as it is.") {
		return
	}
	// compose runs verb from this checkout, the owner read again right before
	// it: a container another checkout recreated while a question waited is
	// left (reported by mayCompose, ok false). done says whether it ran.
	compose := func(verb ...string) (done, ok bool) {
		if !in.mayCompose(ctx, "left as it is.") {
			return false, false
		}
		name, args := composeArgs(cc, verb...)
		_, err := in.R.Run(ctx, Cmd{Name: name, Args: args, Dir: in.Repo, Env: in.composeEnv()})
		return true, err == nil
	}
	report := func(done, ok bool, success, verb string) {
		switch {
		case done && ok:
			in.O.OK(success)
		case done:
			in.O.Warn("Redis: " + cc + " " + verb + " failed")
		}
	}
	purge := in.Opt.Purge || (!p.Yes && ask("remove the Redis container AND its data (every project on the bus)?", false))
	switch {
	case p.Aborted():
	case purge:
		done, ok := compose("down", "-v")
		report(done, ok, "Redis: container and data removed", "down -v")
		if done && ok {
			in.aclOffAfterPurge()
		}
	case state == "running" && ask("stop the Redis broker (its data is kept)?", true):
		done, ok := compose("stop")
		report(done, ok, "Redis: stopped (data kept; ./setup.sh install starts it again)", "stop")
	case !p.Aborted():
		in.O.Info("Redis: left as it is (" + state + ")")
	}
}

// aclOffAfterPurge: the purged volume took users.acl with it, so a new
// broker starts on requirepass; broker.acl on would have every client log in
// as a user it does not have (broker-hardening 4b part 3).
func (in *Installer) aclOffAfterPurge() {
	cfg := config.Path(in.Getenv)
	if cfg == "" || config.Machine(in.Getenv).String("broker.acl") != "on" {
		return
	}
	if err := config.Set(cfg, "broker.acl", "off"); err != nil {
		in.O.Warn("broker.acl: still on in " + cfg + " (" + err.Error() + "), but the new broker has no users.acl: set broker.acl = \"off\" there")
		return
	}
	in.O.OK("broker.acl: set back to off (the new broker has no users.acl)")
}
