// agentbus — CLI client for the Agent Bus over Redis Streams.
//
// The project is required (--project or AGENT_BUS_PROJECT); every stream is
// namespaced {project}:{kind}. Self identity (for `from`/pilot driver) is
// AGENT_BUS_AGENT, else the person's identity (identity.as); with neither, a
// write is refused (senderIdentity, identityGuard). Trailing words are joined into one message.
//
// Every command's usage, flags (long and short) and examples are in one
// table, commands.go: `agentbus help`, `agentbus help <cmd>` or
// `agentbus <cmd> --help` prints them.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/backup"
	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/cli"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/busarchive"
	"github.com/netbja/agent-bus-monitor/internal/caprun"
	"github.com/netbja/agent-bus-monitor/internal/dispatchsvc"
	_ "github.com/netbja/agent-bus-monitor/internal/openproc" // the broker must see whose process this is
	"github.com/netbja/agent-bus-monitor/lifecycle"
	"github.com/netbja/agent-bus-monitor/modelcheck"
	"github.com/netbja/agent-bus-monitor/models"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/setup"
	"github.com/netbja/agent-bus-monitor/termhost"
	"github.com/netbja/agent-bus-monitor/usage"
)

const (
	pilotTTL  = 90 * time.Second  // default pilot lease TTL (override --ttl)
	heartbeat = 240 * time.Second // subscribe emits a heartbeat JSON object (rearm:true) and exits after this idle window
)

// listenKinds bounds the stream kinds the debug `listen` tail accepts.
var listenKinds = map[string]bool{"status": true, "report": true, "notify": true, "cmd": true}

func die(msg string) {
	fmt.Fprintln(os.Stderr, "error: "+msg)
	os.Exit(1)
}

// usageError refuses the command line, before any command or connection.
func usageError(err error) {
	fmt.Fprintln(os.Stderr, "error: "+err.Error())
	os.Exit(2)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	// run --cap and its helper (agent-resource-limits §6) read the raw argv,
	// before any parser below: every word after "--" is the command's own
	// (go test -p 2 is not --project).
	if a := os.Args[1:]; isCapRun(a) {
		os.Exit(runCap(a[2:], os.Getenv, os.Stdin, os.Stdout, os.Stderr))
	} else if len(a) >= 1 && a[0] == caprun.HelperArg {
		os.Exit(caprun.Exec(a[1:], os.Stderr))
	}
	// Short flags become long ones (the table in commands.go), so every
	// parser below sees only the long forms it always read.
	raw := expandArgs(os.Args[1:])
	bus.CapWarn = capWarnSink(os.Stderr) // context-economy §7.1: a body past its cap, one line
	g, err := globalArgs(raw)
	if err != nil {
		usageError(err)
	}
	args, project := g.args, g.project
	// host is --url or --host. It is only ever handed to bus.Connect, never put
	// in the environment: up and resume copy that into the services' files. The
	// check of who calls (agentcaller) takes none, so it stays on the
	// environment's broker, where the caller is registered (§7.1).
	host := g.broker()
	explicitProject := project // named on the command line, not inherited from AGENT_BUS_PROJECT
	if project == "" {
		project = os.Getenv("AGENT_BUS_PROJECT")
	}
	// A pass says who this is: the one AGENT_BUS_PASS names, with no AGENT_BUS_AGENT. One
	// that cannot be read is told when the bus is opened.
	if self, _ := bus.External(os.Getenv); self != "" && os.Getenv("AGENT_BUS_AGENT") == "" {
		os.Setenv("AGENT_BUS_AGENT", self)
	}
	// help reads the table only: no project, no broker.
	if name, ok := helpRequest(args); ok {
		if said := helpUnsent(args); said != "" {
			fmt.Fprintln(os.Stderr, said)
		}
		os.Exit(runHelp(name, os.Stdout, os.Stderr))
	}
	if len(args) == 0 {
		cli.Index(os.Stderr, "agentbus", globalFlags, commands, helpPage)
		os.Exit(1)
	}
	if _, ok := cli.Lookup(commands, args[0]); !ok {
		usageError(fmt.Errorf("refused: unknown command %q; agentbus help lists them", cli.Shown(args[0])))
	}
	// Before the first command below, whichever answers. version reaches no
	// broker.
	if args[0] != "version" && !refusesOptionsItself(args) {
		if err := cli.CheckBroker(g.host, g.url, os.Getenv); err != nil {
			usageError(err)
		}
		if g.url != "" && environmentBrokerOnly(args) {
			usageError(fmt.Errorf("refused: %s does not use the broker of --url: set REDIS_URL", args[0]))
		}
	}
	// The broker user, while broker.acl is on (step 4b): by command, identity
	// and ancestry; nothing changes while it is off.
	bus.SetConnectEntry(connectEntryOf(args), agentcaller.AncestorIn)
	// A reviewer's user is rev:<project>:<role> (reviewer-acl-user §4); a
	// delivering role is never one.
	bus.SetConnectProject(project)
	bus.SetDeliverers(launcherDeliverers())
	// An observer (roles.toml kind = "observer") reads only: its writes are
	// refused here, before any command runs (observer-role).
	if code, refused := observerGuard(args, agentcaller.AncestorOrNone); refused {
		os.Exit(code)
	}
	// Inside an agent's terminal, the host commands go through the
	// dispatcher (herdr exit §4.2): the holder refuses them from there.
	if code, ok := relayFromTerminal(context.Background(), args, host, project, os.Getenv, os.Stdout, os.Stderr); ok {
		os.Exit(code)
	}
	// setup is the installer (the Go port of setup.sh): no project, no broker.
	if len(args) >= 1 && args[0] == "setup" {
		color := setup.IsTerminal(os.Stdout) && os.Getenv("NO_COLOR") == ""
		os.Exit(runSetup(args[1:], os.Getenv, execRunner{}, os.Stdout, os.Stderr, color))
	}
	// acl check is the broker's ACL drift (acl-sync): host-wide, no project.
	if len(args) >= 1 && args[0] == "acl" {
		os.Exit(runACLCmd(context.Background(), args[1:], liveACLDeps(os.Getenv), os.Stdout, os.Stderr))
	}
	// mem works on files in the working tree — no project, no broker — so it
	// runs before the project check, like limits and version.
	if len(args) >= 1 && args[0] == "mem" {
		wd, _ := os.Getwd()
		os.Exit(runMem(args[1:], os.Getenv, host, wd, time.Now(), os.Stdout, os.Stderr))
	}
	// roles reads the role manifest (the scripts' launcher): no project, no
	// broker. launch replaces this process with the client.
	// models is the machine's model table (v0.15.2): no project, no broker.
	if len(args) >= 1 && args[0] == "models" {
		manifest := func() (*rolecfg.Manifest, error) {
			path, err := manifestPath(os.Environ())
			if err != nil {
				return nil, err
			}
			return rolecfg.Load(path)
		}
		os.Exit(runModels(context.Background(), args[1:], models.RealEnv(), models.CachePath(), models.ConfigPath(), manifest, time.Now(), os.Stdout, os.Stderr))
	}
	// doctor and adopt need the project's bus: they go through the switch below.
	if len(args) >= 1 && args[0] == "roles" && !(len(args) >= 2 && (args[1] == "doctor" || args[1] == "adopt")) {
		os.Exit(runRoles(args[1:], os.Environ(), os.Stdout, os.Stderr))
	}
	// config shows each setting's value and source (config-file): no project,
	// no broker; --project, named on the command line, reads that project's env file.
	if len(args) >= 1 && args[0] == "config" {
		os.Exit(runConfig(args[1:], explicitProject, os.Getenv, os.Stdout, os.Stderr))
	}
	// notifications status|test (notifications spec): notify.toml's targets
	// and the person's test send; no project. status needs no broker; test
	// reads the broker's agents to refuse an agent's process (on Linux).
	if len(args) >= 1 && args[0] == "notifications" {
		d := realNotificationsDeps()
		d.GlobalFlags, d.URLGiven = g.given(), g.url != ""
		os.Exit(runNotifications(context.Background(), args[1:], d, os.Stdout, os.Stderr))
	}
	// identity is the person's name in config.toml, else the legacy busmon.toml: no project, no broker.
	if len(args) >= 1 && args[0] == "identity" {
		os.Exit(runIdentity(args[1:], os.Getenv, os.Stdout, os.Stderr))
	}
	// projects lists every known project (v0.21): templates, broker, services,
	// agents. It answers "which project?", so it needs none, and works with Redis down.
	if len(args) >= 1 && args[0] == "projects" {
		os.Exit(runProjects(args[1:], realProjectsDeps(host), os.Stdout, os.Stderr))
	}
	// past lists the lives of every name on this machine, or of the one named on
	// the command line; past close ends one here. It works with the broker down.
	if len(args) >= 1 && args[0] == "past" {
		os.Exit(runPast(context.Background(), explicitProject, args[1:], realPastDeps(host), os.Stdout, os.Stderr))
	}
	// info tells one project, named or the environment's; it works with the
	// broker down, as projects does.
	if len(args) >= 1 && args[0] == "info" {
		os.Exit(runInfo(context.Background(), project, args[1:], realInfoDeps(host), os.Stdout, os.Stderr))
	}
	// create writes a project's template and claims its id; it starts nothing.
	// Its project comes from the command line only.
	if len(args) >= 1 && args[0] == "create" {
		d := realCreateDeps(os.Stdout, os.Stderr)
		d.BrokerGiven = host != ""
		os.Exit(runCreate(context.Background(), explicitProject, args[1:], d))
	}
	// tokens (read-only) shows every project unless one is named on the
	// command line: the ambient AGENT_BUS_PROJECT never narrows it.
	if len(args) >= 1 && args[0] == "tokens" {
		os.Exit(runTokens(args[1:], explicitProject, realTokensDeps(host), os.Stdout, os.Stderr))
	}
	// backup archives every project of this host unless projects are named on
	// the command line: the ambient AGENT_BUS_PROJECT never narrows it.
	if len(args) >= 1 && args[0] == "backup" {
		os.Exit(runBackup(context.Background(), args[1:], explicitProject, backup.RealDeps(host), os.Stdout, os.Stderr))
	}
	// restore is the person's act on an archive; its projects, like backup's,
	// come from the command line only.
	if len(args) >= 1 && args[0] == "restore" {
		os.Exit(runRestore(context.Background(), args[1:], explicitProject, realRestoreDeps(host), os.Stdout, os.Stderr))
	}
	// update installs the latest release (update spec step 1): the project
	// whose services restart comes from the command line only, like backup's,
	// never from the ambient AGENT_BUS_PROJECT.
	if len(args) >= 1 && args[0] == "update" {
		os.Exit(runUpdate(context.Background(), args[1:], explicitProject, host, os.Stdout, os.Stderr))
	}
	// summary is where the project stands (status-summary §3.1), read only;
	// --all needs no project.
	if len(args) >= 1 && args[0] == "summary" {
		os.Exit(mainSummary(host, project, args[1:]))
	}
	// status with fewer than its two positionals is a usage error before any
	// broker (status-summary §3.1).
	if len(args) >= 1 && args[0] == "status" && len(args) < 3 {
		fmt.Fprintln(os.Stderr, statusUsage)
		os.Exit(2)
	}
	// suspend puts this host's projects to sleep (spec 2026-11-03-suspend-resume):
	// every project unless one is named on the command line, like backup.
	if len(args) >= 1 && args[0] == "suspend" {
		os.Exit(runSuspend(context.Background(), args[1:], explicitProject, realSuspendDeps(host), os.Stdout, os.Stderr))
	}
	// resume --all wakes this host's projects (spec §7): it names them itself, like suspend.
	if len(args) >= 1 && args[0] == "resume" && slices.Contains(args[1:], "--all") {
		os.Exit(runResumeAll(context.Background(), args[1:], realResumeDeps(host), os.Stdout, os.Stderr))
	}
	// up provisions a project and starts its team on the holder: no broker of its own.
	// Its project, down's and restart's are named on the command line, never the environment's.
	if len(args) >= 1 && args[0] == "up" {
		words, err := namedForUp(explicitProject, args[1:], isDir)
		if err != nil {
			usageError(err)
		}
		d := realUpDeps(os.Stdout, os.Stderr)
		d.URLGiven = g.url != ""
		os.Exit(runUp(words, d, os.Stdout, os.Stderr))
	}
	// start is up with every value deduced, shown and asked first (agentbus-start).
	if len(args) >= 1 && args[0] == "start" {
		d := realStartDeps(os.Stdout, os.Stderr)
		d.URLGiven = g.url != ""
		os.Exit(runStart(args[1:], d))
	}
	// service drives the project's user services (v0.12); run is what a unit
	// executes and loads its environment file before it connects. list and
	// remove --all need no project; down stops a project's services.
	if len(args) >= 1 && args[0] == "service" {
		if len(args) >= 3 && args[1] == "run" && args[2] == "updater" { // quiet-update-auto §4.1: one per host, no project
			os.Exit(mainUpdaterRun(args[3:]))
		}
		if len(args) >= 2 && args[1] == "run" {
			os.Exit(mainServiceRun(project, host, args[2:]))
		}
		if len(args) >= 2 && args[1] == "supervise" { // herdr exit 4.4b: no service manager
			os.Exit(runSupervise(project, args[2:], realSuperviseDeps(), os.Stderr))
		}
		os.Exit(runServiceCmd(project, args[1:], realServiceCmdDeps(host), os.Stdout, os.Stderr))
	}
	// attach puts the person's terminal on an agent's terminal in the
	// project's holder (herdr exit 4.6); no broker.
	if len(args) >= 1 && args[0] == "attach" {
		if !bus.ValidName(project) {
			fmt.Fprintln(os.Stderr, "error: project required: agentbus --project <p> attach <agent>")
			os.Exit(2)
		}
		os.Exit(runAttachCmd(project, args[1:], os.Stdout, os.Stderr))
	}
	// screen reads an agent's screen from the project's holders, read-only
	// (agent-screen-blocked §2); no broker.
	if len(args) >= 1 && args[0] == "screen" {
		if !bus.ValidName(project) {
			fmt.Fprintln(os.Stderr, "error: project required: agentbus --project <p> screen <agent>")
			os.Exit(2)
		}
		os.Exit(runScreenCmd(project, os.Getenv, args[1:], os.Stdout, os.Stderr))
	}
	// holder is what a holder unit runs (herdr exit, spec 4.4): it loads the
	// project's env file and serves the project's terminals; no broker.
	if len(args) >= 2 && args[0] == "holder" && args[1] == "drain" { // the person's command, not the server
		os.Exit(runHolderDrain(project, host, args[2:], os.Getenv, os.Stdout, os.Stderr))
	}
	if len(args) >= 1 && args[0] == "holder" {
		os.Exit(mainHolder(project, args[1:], os.Stderr))
	}
	// broker is the native broker and its service (native-broker §3.1): every
	// project of this account, no Redis.
	if len(args) >= 1 && args[0] == "broker" {
		os.Exit(runBroker(args[1:], realBrokerDeps, os.Stdout, os.Stderr))
	}
	// external names its projects itself, several perhaps, and reaches the native
	// broker alone (external-agents §7).
	if len(args) >= 1 && args[0] == "external" {
		if g.host != "" || g.url != "" {
			usageError(errors.New("refused: external acts on this machine's native broker: leave out --host and --url"))
		}
		os.Exit(runExternal(context.Background(), project, args[1:], realExternalDeps(), os.Stdout, os.Stderr))
	}
	// agent-enter is a scope launch's second exec (resource-limits §12.5):
	// no project, no broker; it returns only when the client cannot be run.
	if len(args) >= 1 && args[0] == "agent-enter" {
		argv := args[1:]
		if len(argv) > 0 && argv[0] == "--" {
			argv = argv[1:]
		}
		err := cgroot.EnterAndExec(cgroot.Default(), argv, os.Environ(), os.Stderr)
		fmt.Fprintf(os.Stderr, "agent-enter: %v\n", err)
		os.Exit(127)
	}
	// code-intel watch is a backend's watchdog (code-intel §5): no project,
	// no broker; its words after -- are the backend's argv.
	if len(args) >= 1 && args[0] == "code-intel" {
		os.Exit(runCodeIntel(args[1:], os.Stderr))
	}
	// fake-client is a fake Claude Code for the holder's live check (a test
	// project's `claude`); it reads its project and agent from the launch.
	if len(args) >= 1 && args[0] == "fake-client" {
		os.Exit(runFakeClient(args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	// check holder-restart is the holder's live check (holder hardening §5): it names its own project.
	// A bare check is the check gate by hand (claude-bp §1.1), below: it needs the project.
	if len(args) >= 2 && args[0] == "check" && args[1] == "holder-restart" {
		os.Exit(runCheck(args[1:], os.Getenv, os.Environ(), os.Stdout, os.Stderr))
	}
	if len(args) >= 1 && args[0] == "down" {
		words, err := namedForDown(explicitProject, args[1:])
		if err != nil {
			usageError(err)
		}
		os.Exit(runDown(words, realServiceCmdDeps(host), os.Stdout, os.Stderr))
	}
	if len(args) >= 1 && args[0] == "restart" {
		os.Exit(runRestart(explicitProject, args[1:], func() serviceCmdDeps { return realServiceCmdDeps(host) }, os.Stdout, os.Stderr))
	}
	// version reads a compile-time constant — no project, no broker. Handle it
	// before the project check and before bus.Connect.
	// term records a client under a PTY to a fixture: no project, no broker.
	if len(args) >= 1 && args[0] == "term" {
		os.Exit(runTerm(args[1:], realTermDeps(), os.Stdout, os.Stderr))
	}
	if len(args) >= 1 && args[0] == "node" { // what ssh runs for run --cap --on: no project, no broker
		os.Exit(runNode(args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr))
	}
	if len(args) == 2 && args[0] == "limits" && args[1] == "machine" {
		os.Exit(runLimitsMachine(os.Getenv, userCgroups(), "/proc", os.Stdout, os.Stderr))
	}
	if len(args) >= 1 && args[0] == "limits" {
		out, _ := json.MarshalIndent(bus.Limits(), "", "  ")
		fmt.Println(string(out))
		return
	}
	// quota and statusline read local files only: no broker; quota shows the
	// project's thresholds when one is named, else the machine's.
	if len(args) >= 1 && args[0] == "quota" {
		os.Exit(runQuota(project, args[1:], os.Stdout, os.Stderr))
	}
	// peer is the local-llm peer (local-llm-peer): --check needs no project and
	// no broker; the peer reads its project from the launcher's spec file and
	// connects itself.
	if len(args) >= 1 && args[0] == "peer" {
		os.Exit(runPeer(args[1:], os.Getenv, os.Stdout, os.Stderr))
	}
	if len(args) >= 1 && args[0] == "statusline" {
		os.Exit(runStatusline(args[1:], os.Stdin, os.Stdout))
	}
	if args[0] == "version" { // --version, -V, -v too: no project needed
		printVersion(os.Stdout)
		return
	}
	if project == "" {
		die("project required: pass --project <p> or set AGENT_BUS_PROJECT")
	}

	self, _ := senderIdentity(os.Getenv) // the agent, else the person's identity (P2-11)
	// The resume of a suspended project is the person's, from any terminal
	// of theirs: routed before the guard, which it would not pass (foureyes).
	if ok, code := suspendedResumeFirst(context.Background(), os.Getenv, args,
		func(ctx context.Context) (*bus.PauseRecord, error) {
			c, err := bus.Connect(host)
			if err != nil {
				return nil, err
			}
			defer c.Close()
			b, err := bus.Open(c, project)
			if err != nil {
				return nil, err
			}
			return b.Pause(ctx)
		},
		func(ctx context.Context, rest []string) int {
			return runSuspendedResume(ctx, project, parseResumeArgs(rest), realResumeDeps(host), os.Stdout, os.Stderr)
		}); ok {
		os.Exit(code)
	}
	if err := identityGuard(os.Getenv, args[0], args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "agentbus: "+err.Error())
		os.Exit(2)
	}
	if err := personGuard(os.Getenv, args[0], args[1:]); err != nil { // the person is no agent (human-not-an-agent)
		fmt.Fprintln(os.Stderr, "agentbus: "+err.Error())
		os.Exit(2)
	}
	// A rules role's status, report and verdict run only from its own
	// session, proven by the holder, before the bus (codex-auto-approve §4 A).
	rules := realRulesBind(project)
	// A call a Codex rules file allows carries no flag that picks a broker
	// or another project, before any read (onboarding-hardening §8.2 item 4).
	if err := auditRulesCall(rules, project, raw, args); err != nil {
		fmt.Fprintln(os.Stderr, "agentbus: "+err.Error())
		os.Exit(2)
	}
	if bound, code, err := bindRulesCaller(context.Background(), rules, project, args); err != nil {
		fmt.Fprintln(os.Stderr, "agentbus: "+err.Error())
		os.Exit(code)
	} else {
		args = bound
	}
	if args[0] != "service" { // a service logs its own at start
		printSettingsWarnings(os.Getenv, os.Stderr)
	}

	if args[0] == "history" { // needs the project, not the broker: the archive is read without it
		os.Exit(runHistory(args[1:], realHistoryDeps(host, project), os.Stdout, os.Stderr))
	}
	if args[0] == "show" { // as history: the archive, then the live streams
		os.Exit(runShow(args[1:], realHistoryDeps(host, project), os.Stdout, os.Stderr))
	}
	client, err := bus.Connect(host)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: Redis connection failed:", err)
		printBusRefused(os.Stderr, err)
		os.Exit(1)
	}
	b, err := bus.Open(client, project)
	if err != nil {
		die(err.Error())
	}
	ctx := context.Background()
	cmd, rest := args[0], args[1:]
	// A reviewer's user writes only its outbox: its verbs go through the
	// relay (reviewer-acl-user §3, PR 3a).
	if role, ok := b.RelayedRole(); ok && relayedCommand(cmd, rest) {
		os.Exit(runRelayed(ctx, b, role, cmd, rest, os.Stdout, os.Stderr))
	}

	switch cmd {
	case "missions":
		if !slices.Contains(rest, "--status") {
			if err := lifeNotAnothers(ctx, b); err != nil {
				die("missions: " + err.Error())
			}
		}
		sctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		wd, _ := os.Getwd()
		code := runMissions(sctx, b, rest, wd, os.Stdout, os.Stderr)
		stop()
		os.Exit(code)
	case "bind":
		os.Exit(runBind(ctx, bindDeps{Bind: b.Bind, Procs: func(ctx context.Context, term string) ([]termhost.Proc, string, error) {
			return termProcs(ctx, project, term)
		}, Start: dispatch.ProcStart, Boot: lifecycle.HostBootID, Env: os.Getenv}, rest, os.Stdout, os.Stderr))
	case "mission":
		os.Exit(auditForce(ctx, b, self, cmd, rest, runMission(ctx, b, self, os.Getenv, rest, os.Stdout, os.Stderr)))
	case "reload":
		if err := lifeGoOn(ctx, b, false); err != nil {
			die("reload: " + err.Error())
		}
		os.Exit(runReload(ctx, b, realReloadDeps(os.Environ(), project, os.Stdout, os.Stderr), self, rest, os.Stdout, os.Stderr))
	case "background":
		os.Exit(runBackground(ctx, backgroundDeps{Self: self, Set: b.SetBackground, Clear: b.ClearBackground}, rest, os.Stdout, os.Stderr))
	case "handoff":
		os.Exit(runHandoff(ctx, handoffDeps{Self: self, Ident: statusIdent, Declare: b.DeclareHandoff,
			List: b.Handoffs, Agents: b.Agents, Now: time.Now}, rest, os.Stdout, os.Stderr))
	case "dispatch":
		if !slices.Contains(rest, "--status") {
			if err := lifeNotAnothers(ctx, b); err != nil {
				die("dispatch: " + err.Error())
			}
		}
		sctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		rt, err := dispatchsvc.Runtime(project, os.Getenv)
		if err != nil {
			stop()
			die("dispatch: " + err.Error())
		}
		dispatchHostOps = func(b *bus.Bus) dispatch.HostOpsConfig { return hostOpsConfig(b, project, host) }
		code := runDispatch(sctx, b, rest, rt, os.Stdout, os.Stderr)
		stop()
		os.Exit(code)

	case "retro":
		readArchive(b) // retro none accepts the retro's request
		if err := runRetro(ctx, retroDeps{Bus: b, Self: self, Getenv: os.Getenv, Ancestor: agentcaller.Ancestor, Master: "master", Plus: retroPlusFor(project, os.Getenv, b.Agents, projectArchive(b, os.Getenv))}, rest, os.Stdout); err != nil {
			die(err.Error())
		}
	case "request":
		if err := runRequest(ctx, b, self, rest, os.Stdout); err != nil {
			if errors.Is(err, errNothingReady) { // request next: nothing in hand or ready, as an empty drain
				fmt.Fprintln(os.Stderr, err)
				os.Exit(64)
			}
			die(err.Error())
		}
	case "park":
		build := holder.BuildID()
		if !bus.ValidBuild(build) {
			build = buildinfo.Version
		}
		os.Exit(runPark(ctx, parkDeps{Getenv: os.Getenv, Ident: statusIdent, Intent: b.ParkIntent, Build: build,
			Work: func(ctx context.Context, role string) (dispatchsvc.ParkWork, error) {
				return dispatchsvc.ParkWorkOf(ctx, b, os.Getenv, role)
			},
			Status: func(ctx context.Context, agent, state, msg string, who bus.AgentIdent) error {
				_, err := b.Status(ctx, agent, state, msg, who)
				return err
			}}, rest, os.Stdout, os.Stderr))
	case "status":
		// Ambient identity, read from the environment rather than asked of the
		// agent: AGENTBUS_TERM_ID (empty outside a terminal) locates it, and
		// CLAUDE_CODE_SESSION_ID (empty for a non-Claude-Code peer) locates its
		// transcript, which is what `agentbus refresh` reads usage from. The
		// agent never types either, so neither can drift or be forgotten.
		who := statusIdent(ctx)
		if _, err := b.Status(ctx, rest[0], rest[1], strings.Join(rest[2:], " "), who); err != nil {
			fmt.Fprintln(os.Stderr, "error: "+err.Error())
			os.Exit(relayedExit(err))
		}

	case "report":
		id, err := sendReport(ctx, b, rest, os.Stderr)
		if id != "" { // printed even when a step after the report failed: the report stands
			fmt.Println(id) // the entry id, as cmd prints: what `handoff --report` takes
		}
		if err != nil {
			die(err.Error())
		}

	case "reports":
		rest, asJSON := extractBool(rest, "--json")
		rest, unread := extractBool(rest, "--unread")
		rest, to := extractFlag(rest, "--to")
		if to != "" && !unread {
			die("usage: reports --unread [--to <target>]")
		}
		if len(rest) >= 1 { // detail: one report's full text by id
			e, err := b.ReportByID(ctx, rest[0])
			if err != nil {
				die(err.Error())
			}
			if asJSON {
				out, _ := json.MarshalIndent(e, "", "  ")
				fmt.Println(string(out))
				return
			}
			fmt.Println(reportDetail(e))
			return
		}
		evs, err := b.Reports(ctx, 25)
		if err != nil {
			die(err.Error())
		}
		states, seenErr, err := readNoticeStates(ctx, b, evs)
		if err != nil {
			die(err.Error())
		}
		if unread {
			if seenErr != nil { // never claim unread without the receipts
				die("read receipts not readable: " + seenErr.Error())
			}
			if evs = unreadReports(evs, states, to); len(evs) == 0 {
				fmt.Fprintln(os.Stderr, "no unread report")
				os.Exit(64)
			}
		}
		if asJSON {
			fmt.Println(string(reportsJSON(evs, states)))
			return
		}
		fmt.Print(reportsTableWith(evs, states))

	case "notify":
		if len(rest) < 1 {
			die("usage: notify <message>")
		}
		if _, err := b.Notify(ctx, self, strings.Join(rest, " ")); err != nil {
			die(err.Error())
		}

	case "cmd":
		if err := runCmd(ctx, b, self, rest, os.Stdout); err != nil {
			die(err.Error())
		}

	case "thread":
		if len(rest) < 1 {
			die("usage: thread <thread-id>")
		}
		evs, err := b.Thread(ctx, rest[0])
		if err != nil {
			die(err.Error())
		}
		now := time.Now()
		evs, archived, note := threadWithArchive(rest[0], evs, func() ([]bus.Event, error) { // body-lost-fix
			return busarchive.Thread(ctx, b.Project(), projectArchive(b, os.Getenv), rest[0], now)
		})
		fmt.Print(threadReportWith(rest[0], evs, archived, note, now))

	case "challenge":
		rest, ref := extractFlag(rest, "--ref")
		rest, subject := extractFlag(rest, "--subject")
		if len(rest) < 2 {
			die("usage: challenge <target> [--ref R] [--subject S] <message>")
		}
		if subject != "" {
			if err := bus.ValidGateSubject(subject); err != nil {
				die(err.Error())
			}
		}
		if ref == "" {
			ref = genRef()
		}
		target, msg := rest[0], strings.Join(rest[1:], " ")
		if err := bus.ValidateText(msg, bus.CmdMaxRunes); err != nil {
			die(err.Error())
		}
		// Open the gate first — it's the authoritative blocking record. If the
		// cmd publish then fails, the target stays correctly gated rather than
		// seeing a phantom challenge event with no matching gate.
		if err := b.OpenChallenge(ctx, target, ref, bus.FormatGateMeta(self, subject, msg)); err != nil {
			die(err.Error())
		}
		if _, err := b.Cmd(ctx, self, target, bus.CmdChallenge, ref, msg); err != nil {
			die(err.Error())
		}
		fmt.Printf("challenge %s opened on %s\n", ref, target)

	case "reply":
		rest, ref := extractFlag(rest, "--ref")
		if ref == "" || len(rest) < 2 {
			die("usage: reply --ref R <target> <message>")
		}
		if err := refuseAnonymousTarget(rest[0]); err != nil {
			die("reply: " + err.Error())
		}
		if _, err := b.Cmd(ctx, self, rest[0], bus.CmdReply, ref, strings.Join(rest[1:], " ")); err != nil {
			die(err.Error())
		}

	case "verdict": // what it records, and as whom, is decided in verdictcmd.go
		os.Exit(runVerdict(ctx, b, os.Getenv, rest, os.Stdout, os.Stderr))
	case "checkback":
		os.Exit(runCheckback(ctx, b, self, rest, os.Stdout, os.Stderr))
	case "run":
		os.Exit(runRun(ctx, b, rest, os.Getenv, os.Stdout, os.Stderr))
	case "ci":
		os.Exit(runCI(ctx, b, rest, os.Getenv, os.Stdout, os.Stderr))
	case "mine": // claude-bp §6
		os.Exit(runMine(ctx, realMineDeps(b, os.Getenv), rest, os.Stdout, os.Stderr))
	case "merge-queue":
		os.Exit(runMergeQueue(ctx, b, self, rest, os.Stdout))
	case "review":
		if len(rest) > 0 && rest[0] == "class" { // claude-bp §3.6
			os.Exit(runReviewClass(ctx, realReviewClassDeps(b.Project(), os.Getenv), rest, os.Stdout, os.Stderr))
		}
		os.Exit(runReviewPick(ctx, realReviewPickDeps(b, os.Getenv), rest, os.Stdout, os.Stderr))
	case "merge":
		os.Exit(runMerge(ctx, b, os.Getenv, rest, os.Stdout, os.Stderr))
	case "promote":
		os.Exit(runPromote(ctx, b, os.Getenv, promoteCount, rest, os.Stdout, os.Stderr))
	case "verdicts":
		rest, asJSON := extractBool(rest, "--json")
		rest, full := extractBool(rest, "--full") // every verdict's text (context-economy §9.1)
		if asJSON {
			rest, pr := extractFlag(rest, "--pr")
			_, subject := extractFlag(rest, "--subject")
			if pr != "" || subject != "" {
				var err error
				subject, err = resolveSubject(pr, subject)
				if err != nil {
					die(err.Error())
				}
			}
			vs, err := b.Verdicts(ctx, subject)
			if err != nil {
				die(err.Error())
			}
			out, _ := json.MarshalIndent(vs, "", "  ")
			fmt.Println(string(out))
			return
		}
		rest, pr := extractFlag(rest, "--pr")
		rest, subjectFlag := extractFlag(rest, "--subject")
		if strings.TrimSpace(pr) == "" && strings.TrimSpace(subjectFlag) == "" {
			vs, err := b.Verdicts(ctx, "") // overview: all subjects
			if err != nil {
				die(err.Error())
			}
			fmt.Print(verdictsOverview(vs, time.Now()))
			return
		}
		subject, serr := resolveSubject(pr, subjectFlag)
		if serr != nil {
			die(serr.Error())
		}
		vs, err := b.Verdicts(ctx, subject)
		if err != nil {
			die(err.Error())
		}
		out, code := verdictsReport(subject, vs, time.Now(), full)
		fmt.Print(out)
		os.Exit(code)

	case "pilot":
		rest, ttlStr := extractFlag(rest, "--ttl")
		if len(rest) < 1 {
			die("usage: pilot <claim|renew|release|status> [--ttl 90s]")
		}
		ttl := pilotTTL
		if ttlStr != "" {
			if d, perr := time.ParseDuration(ttlStr); perr == nil {
				ttl = d
			} else {
				die(fmt.Sprintf("bad --ttl %q: %v", ttlStr, perr))
			}
		}
		switch rest[0] {
		case "claim", "renew":
			if err := b.Pilot(ctx, self, ttl); err != nil {
				die(err.Error())
			}
		case "release":
			if err := b.ReleasePilot(ctx); err != nil {
				die(err.Error())
			}
		case "status":
			d, err := b.PilotDriver(ctx)
			if err != nil {
				die(err.Error())
			}
			if d == "" {
				fmt.Println("autonomous")
			} else {
				fmt.Println("piloted by " + d)
			}
		default:
			die("pilot: want claim|renew|release|status")
		}

	case "check": // the check gate by hand (claude-bp §1.1): every client's path to a pass
		os.Exit(cmdCheck(project, host, os.Environ(), rest, os.Stdout, os.Stderr))
	case "doctor": // are the guardrails in place (claude-bp §1.4); roles doctor is another verb
		os.Exit(cmdDoctor(ctx, b, project, rest, os.Stdout, os.Stderr))
	case "gate":
		if len(rest) >= 1 && rest[0] == "close" {
			os.Exit(runGateClose(ctx, b, self, rest[1:], os.Stdout, os.Stderr))
		}
		if len(rest) < 1 {
			die("usage: gate <agent> | gate close …")
		}
		m, err := b.OpenChallenges(ctx, rest[0])
		if err != nil {
			die(err.Error())
		}
		if len(m) == 0 {
			fmt.Printf("%s: ungated\n", rest[0])
			return
		}
		for ref, meta := range m {
			fmt.Printf("%s\t%s\n", ref, meta)
		}
		os.Exit(1) // gated → non-zero so a script/agent can block on it

	case "ask":
		os.Exit(runAsk(ctx, b, rest, os.Stdin, os.Getenv, os.Stdout, os.Stderr))

	case "asks":
		os.Exit(runAsks(ctx, b, rest, os.Stdout, os.Stderr))

	case "answer":
		os.Exit(runAnswer(ctx, b, rest, os.Getenv, agentcaller.Ancestor, os.Stdout, os.Stderr))

	case "idea":
		os.Exit(runIdea(ctx, b, rest, os.Getenv, os.Stdout, os.Stderr))

	case "swap":
		if err := lifeGoOn(ctx, b, false); err != nil {
			die("swap: " + err.Error())
		}
		os.Exit(auditForce(ctx, b, self, cmd, rest, runSwap(ctx, b, realSwapDeps(os.Environ(), project), self, rest, os.Stdout, os.Stderr)))

	case "health":
		if line := lifeHealth(ctx, b); line != "" {
			if slices.Contains(rest, "--json") {
				fmt.Fprintln(os.Stderr, "life: "+line)
			} else {
				fmt.Println("life: " + line)
			}
		}
		os.Exit(runHealth(ctx, b, self, rest, os.Stdout, os.Stderr))

	case "roles": // only doctor and adopt reach here (they need the project's bus)
		if rest[0] == "adopt" {
			os.Exit(runAdopt(ctx, b, self, rest[1:], os.Environ(), os.Stdout, os.Stderr))
		}
		os.Exit(runDoctor(ctx, b, modelcheck.RealDoctorDeps(os.Getenv, modelsGetenv), rest[1:], os.Stdout, os.Stderr))

	case "pop":
		if err := lifeGoOn(ctx, b, false); err != nil {
			die("pop: " + err.Error())
		}
		h, err := holder.NewHost(project, holder.BuildID(), os.Getenv)
		if err != nil {
			die("pop: " + err.Error())
		}
		os.Exit(runPop(ctx, popDeps{Bus: b, Host: h, Project: project, Self: self, WayOut: wayOutOf(project)}, rest, os.Stdout, os.Stderr))

	case "retire": // its audit line from its exit (audit step 2)
		code := runRetire(ctx, b, realSwapDeps(os.Environ(), project), self, rest, os.Stdout, os.Stderr)
		if len(rest) > 0 && bus.ValidName(rest[0]) {
			code = auditExit(ctx, b, bus.AuditEntry{Action: "retire", Actor: self, Target: rest[0]}, "the pop ended", code)
		}
		os.Exit(code)

	case "swaps":
		os.Exit(runSwaps(ctx, b, rest, os.Stdout, os.Stderr))
	case "audit": // the audit trail (audit spec §4): read-only
		os.Exit(runAudit(ctx, b, rest, time.Now, os.Stdout, os.Stderr))

	case "self-repair":
		os.Exit(runSelfRepair(ctx, selfRepairCmdDeps{Self: self, Ancestors: func() []dispatch.ProcID { return dispatch.Ancestors(os.Getpid()) },
			Agents: b.Agents, Reset: b.ResetSelfRepair}, rest, os.Stdout, os.Stderr))

	case "plan":
		wd, _ := os.Getwd()
		os.Exit(runPlan(ctx, b, wd, os.Getenv, rest, os.Stdout, os.Stderr))

	case "init": // onboarding (spec 2026-11-27 §4)
		if initStarts(rest) {
			// One that no broker has is refused below, and an id claimed here would leave it on Redis.
			absent, err := b.Absent(ctx)
			switch {
			case err != nil:
			case absent:
				err = lifeWould(ctx, b)
			default:
				err = lifeGoOn(ctx, b, true)
			}
			if err != nil {
				die("init: " + err.Error())
			}
		}
		wd, _ := os.Getwd()
		os.Exit(runInit(ctx, b, liveInitDeps(project, wd), rest, os.Stdout, os.Stderr))

	case "delivery-base": // delivery-base-ui §3
		os.Exit(runDeliveryBase(ctx, realDeliveryBaseDeps(b), project, rest, os.Stdout, os.Stderr))

	case "deliver":
		wd, _ := os.Getwd()
		os.Exit(runDeliver(ctx, realDeliverDeps(b, self, wd), self, rest, os.Stdout, os.Stderr))

	case "pause", "resume":
		d := pauseDeps{Set: b.SetPause, Get: b.Pause, Resume: b.Resume, Budgets: b.Budgets, Now: time.Now, Env: os.Getenv,
			Full: func(ctx context.Context, args []string) int {
				return runSuspendedResume(ctx, project, parseResumeArgs(args), realResumeDeps(host), os.Stdout, os.Stderr)
			},
			Life: func(ctx context.Context) error { return lifeNotAnothers(ctx, b) }}
		if cmd == "pause" {
			os.Exit(runPause(ctx, d, self, rest, os.Stdout, os.Stderr))
		}
		os.Exit(runResume(ctx, d, self, rest, os.Stdout, os.Stderr))

	case "agents":
		if len(rest) > 0 && rest[0] == "wait" {
			os.Exit(runAgentsWait(ctx, b.Agents, time.Sleep, rest[1:], os.Stdout, os.Stderr))
		}
		if len(rest) > 0 && rest[0] == "forget" {
			os.Exit(auditForce(ctx, b, self, cmd, rest, runAgentsForget(ctx, forgetDeps{Agents: b.Agents, Armed: func(ctx context.Context, a string) (bool, error) {
				m, err := b.ArmedAgents(ctx)
				_, ok := m[a]
				return ok, err
			}, Forget: b.ForgetAgent, Now: time.Now}, rest[1:], os.Stdout, os.Stderr)))
		}
		names, asJSON := extractBool(rest, "--json")
		all, err := b.Agents(ctx)
		if err != nil {
			die(err.Error())
		}
		m, missing := listedAgents(all, names, settingsIdentity(os.Getenv))
		pres := readPresences(ctx, b, project, m)
		if asJSON {
			out, _ := json.MarshalIndent(agentsJSON(m, pres), "", "  ")
			fmt.Println(string(out))
		} else {
			fmt.Print(agentsTable(m, time.Now(), pres))
		}
		if len(missing) > 0 {
			fmt.Fprintln(os.Stderr, "agents: no snapshot for "+strings.Join(missing, ", "))
			os.Exit(1)
		}

	case "pane":
		if len(rest) < 1 {
			die("usage: pane <agent>")
		}
		m, err := b.Agents(ctx)
		if err != nil {
			die(err.Error())
		}
		p, ok := agentPane(m, rest[0])
		if !ok {
			die(fmt.Sprintf("no terminal registered for %q", rest[0]))
		}
		fmt.Println(p)

	case "usage":
		rest, asJSON := extractBool(rest, "--json")
		if len(rest) == 0 {
			m, err := b.Usage(ctx)
			if err != nil {
				die(err.Error())
			}
			if asJSON {
				out, _ := json.MarshalIndent(m, "", "  ")
				fmt.Println(string(out))
				return
			}
			fmt.Print(usageTable(m, time.Now()))
			return
		}
		if len(rest) < 2 {
			die("usage: usage <agent> <json>   (or no args to read everyone's budget)")
		}
		var snap bus.UsageSnapshot
		if err := json.Unmarshal([]byte(strings.Join(rest[1:], " ")), &snap); err != nil {
			die("bad usage JSON: " + err.Error())
		}
		snap.TS = time.Now().UnixMilli()
		if err := b.SetUsage(ctx, rest[0], snap); err != nil {
			fmt.Fprintln(os.Stderr, "error: "+err.Error())
			os.Exit(relayedExit(err))
		}

	case "budget":
		rest, asJSON := extractBool(rest, "--json")
		if len(rest) == 0 {
			m, err := b.Budgets(ctx)
			if err != nil {
				die(err.Error())
			}
			if asJSON {
				out, _ := json.MarshalIndent(m, "", "  ")
				fmt.Println(string(out))
				return
			}
			fmt.Print(budgetTable(m, time.Now()))
			return
		}
		if len(rest) < 2 {
			die("usage: budget <provider> <json>   (or no args to read every provider's window)")
		}
		var snap bus.BudgetSnapshot
		if err := json.Unmarshal([]byte(strings.Join(rest[1:], " ")), &snap); err != nil {
			die("bad budget JSON: " + err.Error())
		}
		snap.TS = time.Now().UnixMilli()
		if err := b.SetBudget(ctx, rest[0], snap); err != nil {
			die(err.Error())
		}

	case "economy":
		os.Exit(runEconomy(ctx, rest, realEconomyDeps(b, host, project, os.Stderr), os.Stdout, os.Stderr))
	case "board":
		rest, asJSON := extractBool(rest, "--json")
		rest, branch := extractFlag(rest, "--branch")
		rest, all := extractBool(rest, "--all")
		if len(rest) == 0 { // the board: by default the rows not done and the caller's recent done ones (context-economy §9.1)
			readArchive(b)
			m, err := b.Board(ctx)
			if err != nil {
				die(err.Error())
			}
			if asJSON {
				out, _ := json.MarshalIndent(m, "", "  ")
				fmt.Println(string(out))
				return
			}
			fmt.Print(boardText(m, self, time.Now(), all))
			return
		}
		switch rest[0] {
		case "claim":
			if len(rest) < 2 {
				die("usage: board claim <task> [--branch b]")
			}
			if err := b.BoardClaim(ctx, rest[1], self, branch); err != nil {
				die(err.Error())
			}
		case "state":
			if len(rest) < 3 {
				die("usage: board state <task> <state>")
			}
			if err := b.BoardState(ctx, rest[1], rest[2]); err != nil {
				die(err.Error())
			}
		case "done":
			if len(rest) < 2 {
				die("usage: board done <task>")
			}
			if err := b.BoardState(ctx, rest[1], "done"); err != nil {
				die(err.Error())
			}
		case "drop":
			if len(rest) < 2 {
				die("usage: board drop <task>")
			}
			if err := b.BoardDrop(ctx, rest[1]); err != nil {
				die(err.Error())
			}
		case "drift": // board-drift §5: read only, exit 1 on drift
			os.Exit(runBoardDrift(ctx, b, project, asJSON))
		default:
			die("board: want claim|state|done|drop|drift (or no subcommand to list)")
		}

	case "shutdown":
		// Global team stop: broadcast a shutdown directive to every known peer.
		// Refused while work is in flight (non-done board tasks, busy peers)
		// unless --force. Closing the panes afterwards is master's job (its
		// skill) — the bus only carries the signal.
		_, force := extractBool(rest, "--force")
		board, err := b.Board(ctx)
		if err != nil {
			die(err.Error())
		}
		agents, err := b.Agents(ctx)
		if err != nil {
			die(err.Error())
		}
		if !force {
			blockers := shutdownBlockers(board, agents, self, time.Now())
			if len(blockers) > 0 {
				for _, bl := range blockers {
					fmt.Fprintln(os.Stderr, "shutdown blocked: "+bl)
				}
				die(fmt.Sprintf("shutdown refused: %d blocker(s) — finish the work or pass --force", len(blockers)))
			}
		}
		msg := "shutdown: all work complete — set status done, post a final report, and do NOT re-arm subscribe; master closes your pane"
		n := broadcastShutdown(ctx, b, self, agents, msg, os.Stderr)
		if force { // the audit line (audit step 2): the blockers overridden
			b.AuditAfter(ctx, bus.AuditEntry{Action: "force", Actor: self, Target: b.Project(), Outcome: bus.AuditOK,
				Detail: fmt.Sprintf("shutdown --force, %d agent(s) told", n)})
		}
		fmt.Printf("shutdown broadcast to %d agent(s)\n", n)

	case "refresh":
		// Read the local artefacts and publish both halves: the ACCOUNT budget
		// (one row per provider) and each AGENT's model + context fill (from its
		// own transcript). Nothing here asks an agent to cooperate.
		//
		// Never fails on a missing source — this runs from the sentinel's cron
		// wake, where a hard exit means the whole caretaker pass is lost.
		_, quiet := extractBool(rest, "--quiet")
		notes := []string{}

		// v0.13: the dispatch service publishes every provider's windows from
		// first-party readers (agentbus quota); refresh no longer reads
		// ccstatusline nor writes {p}:budget.

		agents, err := b.Agents(ctx)
		if err != nil {
			notes = append(notes, fmt.Sprintf("reading agents: %v", err))
		}
		snaps, unotes := usage.CollectAgentUsage(agents, usage.ProjectsRoot())
		notes = append(notes, unotes...)
		for agent, snap := range snaps {
			if err := b.SetUsage(ctx, agent, snap); err != nil {
				notes = append(notes, fmt.Sprintf("publishing %s usage: %v", agent, err))
			}
		}

		if !quiet {
			fmt.Printf("refresh: %d agent snapshot(s)\n", len(snaps))
			for _, n := range notes {
				fmt.Fprintln(os.Stderr, "refresh: "+n)
			}
		}

	case "subscribe", "watch":
		// One subscription tick (or a headless --loop). Emits one JSON subEvent
		// per fire: the cmd payload + cursor (id) + rearm flag. --since <cursor>
		// sets the floor; omitted = skip backlog (start at the server's "now").
		// --drain empties the queue (PEL, then unread; no floor) and exits.
		sa, perr := parseSubscribeArgs(rest)
		if errors.Is(perr, errDrainUsage) {
			fmt.Fprintln(os.Stderr, "error: "+perr.Error())
			fmt.Fprintln(os.Stderr, subscribeUsage)
			os.Exit(2)
		}
		if perr != nil {
			die(perr.Error())
		}
		agent, loop, since := sa.agent, sa.loop, sa.since
		consumer, _ := os.Hostname()
		if consumer == "" {
			consumer = self
		}
		if sa.drain {
			os.Exit(runDrain(ctx, b, agent, consumer, os.Stdout, sa.brief))
		}
		idle := heartbeat
		if sa.idle != "" {
			idle = parseIdle(sa.idle, heartbeat)
		}
		fromNow := false
		floor := since
		switch {
		case floor == "":
			fromNow = true
			f, ferr := b.ServerFloor(ctx)
			if ferr != nil {
				die("could not resolve server-time floor: " + ferr.Error())
			}
			floor = f
		case floor != "0" && !strings.Contains(floor, "-"):
			floor += "-0" // accept a bare <ms> cursor
		}
		os.Exit(runSubscribe(ctx, b, agent, consumer, idle, floor, fromNow, loop, os.Stdout))

	case "listen":
		kinds := rest
		if len(kinds) == 0 {
			kinds = []string{"status", "report", "notify", "cmd"}
		}
		for _, k := range kinds {
			if !listenKinds[k] {
				die(fmt.Sprintf("listen: unknown kind %q (want status|report|notify|cmd)", k))
			}
		}
		fmt.Fprintf(os.Stderr, "Tailing %v on project %q (Ctrl+C to stop)...\n", kinds, project)
		// "$" = live only: what is written after the last entry of each stream.
		err := b.Tail(ctx, "$", kinds, func(e bus.Event) {
			who := e.Agent
			if who == "" {
				who = e.From
			}
			fmt.Printf("[%s %s] %s\n", e.Kind, who, e.Message)
		})
		if err != nil {
			die(err.Error())
		}

	default:
		die(fmt.Sprintf("unknown command %q", cli.Shown(cmd)))
	}
}

// statusIdent is the identity `status` publishes, all of it ambient. Inside
// a terminal the holder started (AGENTBUS_TERM_ID, herdr exit §4.2) it
// records that terminal as the pane and, as the agent's verified process,
// the host's own child for it: the terminal of this project and agent whose
// pid is an ancestor of this process, with the start time read now. Any
// failure leaves the process empty (the agent is then unverified and never
// prompted); status itself still succeeds.
func statusIdent(ctx context.Context) bus.AgentIdent {
	who := bus.AgentIdent{
		Pane:     os.Getenv("AGENTBUS_TERM_ID"),
		Session:  os.Getenv("CLAUDE_CODE_SESSION_ID"),
		Client:   os.Getenv("AGENT_BUS_CLIENT"),
		Provider: bus.ProviderFor(os.Getenv("AGENT_BUS_CLIENT"), os.Getenv("AGENT_BUS_PROVIDER")),
		Model:    os.Getenv("AGENT_BUS_MODEL"),
		ClientFP: os.Getenv("AGENT_BUS_CLIENT_FP"),
		Tier:     os.Getenv("AGENT_BUS_TIER"),
		// Where its login expiry is read (login-updates §3.2): kept only with a proof.
		ClaudeConfigDir: os.Getenv("CLAUDE_CONFIG_DIR"),
	}
	project, agent := os.Getenv("AGENT_BUS_PROJECT"), os.Getenv("AGENT_BUS_AGENT")
	if who.Pane == "" || !bus.ValidName(project) || !bus.ValidName(agent) {
		return who
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	terms, err := identTerms(ctx, project)
	if err != nil {
		return who
	}
	for _, t := range terms {
		// The adapter names a terminal <build key>/<id>; the holder gave
		// the program its raw id.
		if t.Name != agent || !strings.HasSuffix(string(t.ID), "/"+who.Pane) {
			continue
		}
		pid, start, ok := termHoldsSelf(t, os.Getpid(), dispatch.AncestorAmong, dispatch.ProcStart)
		if !ok {
			return who
		}
		who.Pane, who.Terminal = string(t.ID), string(t.ID)
		who.PID, who.PIDStart = pid, start
		who.BootID = lifecycle.HostBootID()
		return who
	}
	return who
}

// termProcs are the processes of project's terminal term (its full id, or
// the raw one a program sees), and that terminal's full id.
func termProcs(ctx context.Context, project, term string) ([]termhost.Proc, string, error) {
	h, err := holder.NewHost(project, holder.BuildID(), os.Getenv)
	if err != nil {
		return nil, "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	terms, err := h.List(ctx, project)
	if err != nil {
		return nil, "", err
	}
	for _, t := range terms {
		if string(t.ID) == term || strings.HasSuffix(string(t.ID), "/"+term) {
			procs, err := h.Processes(ctx, t.ID)
			return procs, string(t.ID), err
		}
	}
	return nil, "", fmt.Errorf("no terminal %s on %s's holder", term, project)
}
