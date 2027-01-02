// busmon — live TUI dashboard for the Agent Bus over Redis Streams.
//
// Tails one project's streams ({project}:status|report|notify|cmd) and renders
// a btop-style screen of framed panels (spec:
// specs/2026-10-10-busmon-ui-redesign-design.md):
//
//	HEADER   project, pilot driver, account budget per provider, dispatcher
//	         (disp up/down) and the monitor's own link to the broker (bus).
//	AGENTS   a table sorted by urgency (blocked, waiting mail, working, idle…),
//	         one row per agent: declared state, age of that declaration, mail
//	         waiting, wake state, context as raw tokens (never a percentage).
//	         A scrollbar appears when the agents outgrow the frame.
//	BOARD    one card per task in the column of its stage (In progress,
//	         Review, Merge, Blocked; d the Done column), under the For you
//	         line that names what waits for the person, from
//	         the tracked requests, the board ({project}:board) and the plan;
//	         f all adds every open thread, those between agents too.
//	PLAN     the plan's roadmap (now, next, later).
//	ACTIVITY the feed of status/report/notify/cmd events in columns,
//	         with a day separator; live until the operator scrolls (then
//	         "paused · N new").
//
// Which of these are framed together at a given size is shellLayoutFor's
// (tea_layout.go); the focus order is cyclePanel's (tea_update.go). Enter
// opens the selected card, agent or message, y copies (OSC52), f filters,
// / or Ctrl+P opens the command palette, i or @ writes on the bus, ?/F1
// shows every key,
// q quits. Themes: inherited dark (default), light, and NO_COLOR.
//
// Project is required: -p/--project or AGENT_BUS_PROJECT. -H/--host overrides
// REDIS_HOST. Flags: flags.go, one table for parsing and -h.
package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/netbja/agent-bus-monitor/baseoffer"
	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/forge"
	guardian "github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/life"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/memory"
	"github.com/netbja/agent-bus-monitor/projfiles"
	"github.com/netbja/agent-bus-monitor/service"

	// holder registers the manager where none runs (service.Unmanaged,
	// herdr exit 6c3): busmon's Detect and Local then see the supervisors.

	_ "github.com/netbja/agent-bus-monitor/holder"
	_ "github.com/netbja/agent-bus-monitor/internal/openproc" // the broker must see whose process this is
)

// streamKinds are the four streams busmon tails into the ACTIVITY feed.
// --reset trims bus.ResetKinds: these and the event timeline (herdr exit 6.5).
var streamKinds = []string{"status", "report", "notify", "cmd"}

// resolveLimit picks the ACTIVITY backfill size: an explicit --limit wins, else
// AGENT_BUS_BUSMON_LIMIT, else 25. A non-numeric env value falls through to 25.
// The result is the number of most-recent merged lines to replay on launch;
// 0 (or negative) means "replay all retained history" (the pre-limit behavior).
func resolveLimit(flagSet bool, flagVal int, env string) int {
	if flagSet {
		return flagVal
	}
	if n, err := strconv.Atoi(strings.TrimSpace(env)); env != "" && err == nil {
		return n
	}
	return 25
}

// confirmReset asks for interactive confirmation before --reset purges the
// project's streams. It accepts y/yes (case-insensitive); anything else —
// including EOF from a piped or non-TTY stdin — declines, so a purge is never
// triggered by an unattended pipe.
func confirmReset(project string, in io.Reader) bool {
	fmt.Printf("Purge the 4 stream histories for project '%s' (status/report/notify/cmd)? [y/N] ", project)
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	default:
		return false
	}
}

// confirmDelete asks before --delete erases a project. It shows what is about to
// go — key count, agent count, how recently the project was active — because the
// slug alone is a poor thing to judge on: "demo-2574" and "demo" look equally
// disposable until you see one of them was busy a minute ago.
//
// Same accept rule as confirmReset: y/yes, and EOF from a pipe declines.
// The prompt goes to an injectable writer (confirmReset predates this and prints
// straight to stdout): what it says IS the safety feature here, so it is worth a
// test.
func confirmDelete(s bus.ProjectSummary, keys int, now time.Time, out io.Writer, in io.Reader) bool {
	fmt.Fprintf(out, "Delete ALL %d %s for project '%s' (%d agents, last activity %s)?\n",
		keys, textfmt.Plural(keys, "key"), s.Project, s.Agents, lastSeen(s.LastTS, now))
	fmt.Fprint(out, "This is a DEL, not --reset: streams, consumer groups, agents/usage/budget/verdicts, "+
		"pilot and gate leases all go. [y/N] ")
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	default:
		return false
	}
}

// deleteDeps is what busmon --delete reads and runs besides the broker, a
// test's seams: the services removed on this machine, the files option,
// the Projects page's quiet check, the hosts where units remain, the backup
// taken just before the delete, and where it writes.
type deleteDeps struct {
	removeServices func(project string) ([]string, error)
	files          func() (projfiles.Options, error) // nil: both options off
	quiet          func(ctx context.Context, client *bus.Conn, project string) (string, error)
	unitHosts      func(ctx context.Context, client *bus.Conn, project string) ([]unitHosts, error)
	// backup backs project up on the broker the delete deletes from: host
	// is busmon's --host, broker that broker's name (bus.Conn.Broker) ("" archive: made,
	// its path not named).
	backup func(project, host, broker string) (archive string, err error)
	out    io.Writer
}

// realDeleteDeps are busmon --delete's on this machine: the Projects page's
// own checks (realQuiet, remoteUnitHosts) and agentbus backup.
func realDeleteDeps(files func() (projfiles.Options, error)) deleteDeps {
	host, _ := os.Hostname()
	return deleteDeps{removeServices: localServices, files: files, out: os.Stdout,
		quiet: func(ctx context.Context, c *bus.Conn, p string) (string, error) {
			return realQuiet(c, os.Getenv)(ctx, p)
		},
		unitHosts: func(ctx context.Context, c *bus.Conn, p string) ([]unitHosts, error) {
			b, err := bus.Open(c, p)
			if err != nil {
				return nil, err
			}
			inst, recs, err := b.ServiceStates(ctx)
			if err != nil {
				return nil, err
			}
			return remoteUnitHosts(inst, recs, host), nil
		},
		backup: realDeleteBackup(agentbusBeside()),
	}
}

// realDeleteBackup runs agentbus backup --project p, its output shown, and
// names the archive it printed. Its environment carries --host as
// REDIS_HOST, and the broker that environment reaches (bus.ConnectOptions,
// Connect's own rule) must be broker, the one the delete deletes from:
// else nothing runs (reviewer-codex, foureyes: a same-named project on
// the default broker must not stand in for the deleted one's backup).
func realDeleteBackup(bin string) func(project, host, broker string) (string, error) {
	return func(project, host, broker string) (string, error) {
		env := deleteBackupEnv(os.Environ(), host)
		got, err := bus.BrokerOf(envLookup(env), "")
		if err != nil {
			return "", fmt.Errorf("the backup's broker: %v", err)
		}
		if got != broker {
			return "", fmt.Errorf("agentbus backup would reach another broker (%s, not %s)", got, broker)
		}
		var buf bytes.Buffer
		cmd := exec.Command(bin, "backup", "--project", project)
		cmd.Env = env
		cmd.Stdout, cmd.Stderr = io.MultiWriter(os.Stdout, &buf), io.MultiWriter(os.Stderr, &buf)
		if err := cmd.Run(); err != nil {
			return "", err
		}
		return backupArchiveIn(buf.String()), nil
	}
}

// deleteBackupEnv is env with REDIS_HOST set to host (as bus.Connect's
// host overrides it); env as it is when host is "".
func deleteBackupEnv(env []string, host string) []string {
	if host == "" {
		return env
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "REDIS_HOST=") {
			out = append(out, kv)
		}
	}
	return append(out, "REDIS_HOST="+host)
}

// envLookup reads a variable from env ("K=V" entries; the last one wins).
func envLookup(env []string) func(string) string {
	return func(k string) string {
		v := ""
		for _, kv := range env {
			if name, val, ok := strings.Cut(kv, "="); ok && name == k {
				v = val
			}
		}
		return v
	}
}

// deleteProject implements `busmon --delete <project>` under the Projects
// page's rules (projects-admin §5, busmon-cli-flags): a live project is
// refused whatever -y says (its reason, as the page gives it: Z, x or
// agentbus down first), the hosts where its units remain are named, and a
// backup is taken just before the delete; a failed backup deletes nothing.
// The delete itself checks once more in its script (deleteProjectNow). A
// project with no keys is a no-op success: the typo signal (you asked to
// delete 31 keys and were told there are none) without making a repeated
// cleanup script fail. With a files option on, what it would remove is
// printed before the prompt, and removed only after a clean delete
// (projects-admin §5.5), the backup just made kept.
func deleteProject(host, project string, yes bool, in io.Reader, now time.Time, d deleteDeps) error {
	out := d.out
	if out == nil {
		out = os.Stdout
	}
	client, err := bus.Connect(host)
	if err != nil {
		return fmt.Errorf("Redis connection failed: %w", err)
	}
	defer client.Close()
	ctx := context.Background()

	keys, err := bus.ProjectKeys(ctx, client, project)
	if err != nil {
		return err
	}
	seen, err := lookLife(ctx, client, project)
	if err != nil {
		return fmt.Errorf("%w: nothing deleted", err)
	}
	b, err := bus.Open(client, project)
	if err != nil {
		return err
	}
	if len(keys) == 0 && !b.Native() { // a native one still has its file
		fmt.Fprintf(os.Stderr, "no keys for project '%s' — nothing to delete\n", project)
		if seen.State == life.Anothers { // it may be alive on its own broker: its units stay
			id, name := seen.Other()
			fmt.Fprintf(os.Stderr, "this machine keeps the files of a life of %s, %s; if it is over: agentbus -p %s past close %s\n", project, id, project, name)
			return nil
		}
		return reportRemovedServices(project, d.removeServices)
	}
	if d.quiet == nil || d.backup == nil {
		return fmt.Errorf("%s: cannot check that it is quiet or back it up here: nothing deleted", project)
	}
	// The page's check, -y or not: a live project is never deleted from
	// here (busmon-cli-flags item 2). An unknown is never quiet.
	why, err := d.quiet(ctx, client, project)
	if err != nil {
		return fmt.Errorf("cannot check that %s is quiet (%v): nothing deleted", project, err)
	}
	if why != "" {
		return fmt.Errorf("%s is not asleep: %s; nothing deleted", project, why)
	}

	summary, err := bus.ProjectInfo(ctx, client, project)
	if err != nil {
		return err
	}
	var hosts []unitHosts
	if d.unitHosts != nil {
		var herr error
		hosts, herr = d.unitHosts(ctx, client, project)
		switch {
		case herr != nil:
			fmt.Fprintf(out, "warning: the hosts where %s's units remain could not be read (%v): check the other machines after the delete\n", project, herr)
		case len(hosts) > 0:
			fmt.Fprintf(out, "warning: %s's units remain on %s: the delete removes this machine's only; run agentbus --project %s service remove there\n",
				project, unitHostsText(hosts), project)
		}
	}
	here := seen.Deleting()
	if says := here.Says(); says != "" {
		fmt.Fprintf(out, "%s\n", says)
	}
	var fo projfiles.Options
	filesOK := false
	if d.files != nil && !here.Stays() {
		var plan projfiles.Plan
		fo, err = d.files()
		if err == nil {
			plan, err = projfiles.PlanFor(fo)
		}
		fmt.Fprint(out, filesPlanText(project, plan, err))
		filesOK = err == nil
	}
	fmt.Fprintf(out, "A backup of %s is taken just before the delete.\n", project)
	if !yes && !confirmDelete(summary, len(keys), now, out, in) {
		fmt.Fprintln(out, "Cancelled.")
		return nil
	}

	archive, err := d.backup(project, host, client.Broker())
	if err != nil {
		return fmt.Errorf("backup of %s failed (%v): nothing deleted", project, err)
	}
	if archive != "" {
		fmt.Fprintf(out, "Backed up to %s\n", archive)
	} else {
		fo.Backups = false // the new archive cannot be told apart: none goes (§5.5, fail closed)
	}
	fo.KeepArchive = archive

	r, err := deleteProjectNow(ctx, client, project, d.removeServices)
	printRemovedServices(project, r.kinds)
	if err != nil {
		return err
	}
	if len(r.left) > 0 {
		back := cameBack(project, r.keys, r.left)
		if r.says != "" {
			back += "; " + r.says
		}
		return errors.New(back)
	}
	fmt.Fprintf(out, "Deleted %d %s for project '%s'.\n", r.keys, textfmt.Plural(int(r.keys), "key"), project)
	if r.name != "" {
		fmt.Fprintf(out, "On each other machine that served it: agentbus -p %s past close %s, and agentbus -p %s service remove\n", project, r.name, project)
	}
	if len(hosts) > 0 {
		fmt.Fprintf(out, "Units remain on %s: agentbus --project %s service remove there\n", unitHostsText(hosts), project)
	}
	if filesOK && !r.stays {
		done := projfiles.Apply(fo)
		if done.Template != "" {
			fmt.Fprintf(out, "Removed %s\n", done.Template)
		}
		for _, w := range done.Worktrees {
			fmt.Fprintf(out, "Removed worktree %s\n", w)
		}
		for _, a := range done.Archives {
			fmt.Fprintf(out, "Removed %s\n", a)
		}
		if len(done.Errs) > 0 {
			return fmt.Errorf("deleted %s, but %d %s could not be removed: %w", project, len(done.Errs), textfmt.Plural(len(done.Errs), "file"), errors.Join(done.Errs...))
		}
	}
	return nil
}

// filesPlanText is what --delete prints before its prompt with an option on:
// the panel's lines (§5.5).
func filesPlanText(project string, p projfiles.Plan, err error) string {
	if err != nil {
		return "also deleted (settings): ? (" + err.Error() + "): no file will be removed\n"
	}
	var b strings.Builder
	b.WriteString("also deleted (settings):\n")
	for _, l := range p.Lines(project) {
		b.WriteString("  " + l + "\n")
	}
	if p.Empty() {
		b.WriteString("  nothing found on disk\n")
	}
	return b.String()
}

// cameBack is the delete's truth when keys were written after its script
// (projects-admin §5.3): never reported clean.
func cameBack(project string, n int64, left []string) string {
	shown := left
	if len(shown) > 3 {
		shown = shown[:3]
	}
	return fmt.Sprintf("deleted %d %s of %s, but %d %s came back (%s): something of %s still runs; stop it, then delete again",
		n, textfmt.Plural(int(n), "key"), project, len(left), textfmt.Plural(len(left), "key"), strings.Join(shown, ", "), project)
}

// deleteQuiet is the delete script and its re-scan (a test's seam for keys
// that come back).
var deleteQuiet = bus.DeleteProjectIfQuiet

// lookLife says whose files this machine keeps under the name (project-admin
// §2.3); a test's seam: a delete moves and removes files.
var lookLife = func(ctx context.Context, client *bus.Conn, project string) (life.Seen, error) {
	h, err := life.On(project, os.Getenv)
	if err != nil {
		return life.Seen{}, err
	}
	b, err := bus.Open(client, project)
	if err != nil {
		return life.Seen{}, err
	}
	return h.Look(ctx, b)
}

// deletion is what a delete did.
type deletion struct {
	keys  int64
	kinds []string // the services removed on this machine
	left  []string // keys written after the delete: never a clean delete
	stays bool     // the template, the worktrees and the backups stay, whatever the settings say
	says  string   // why, and what became of this machine's files; "" when nothing is to be said
	name  string   // what past close calls the life on another machine
}

// deleteProjectNow is --delete's core with no terminal I/O (projects-admin
// §5.3), the one path busmon --delete and the Projects page share: the
// project's services on this machine first (stopped, they write nothing more,
// and no unit is left to start a project that no longer exists), then every
// {p}:* key in the one change that refuses a live project (bus.DeleteProjectIfQuiet),
// then the keys written meanwhile. A removal that fails deletes nothing.
//
// This machine's files go with the life only when they are its own
// (project-admin §2.4): a delete of another life, or of another copy, takes the
// keys alone, and no unit. One that did not happen puts the services' settings
// back.
func deleteProjectNow(ctx context.Context, client *bus.Conn, project string, removeServices func(string) ([]string, error)) (deletion, error) {
	if !bus.ValidName(project) { // before any removal: the services' env file is a path built from the name (reviewer-codex)
		return deletion{}, fmt.Errorf("invalid project name %q", project)
	}
	seen, err := lookLife(ctx, client, project)
	if err != nil {
		return deletion{}, fmt.Errorf("%w (nothing deleted)", err)
	}
	here := seen.Deleting()
	r := deletion{stays: here.Stays(), says: here.Says()}
	undone := func(err error) error {
		if uerr := here.Undo(); uerr != nil {
			return fmt.Errorf("%w; %v", err, uerr)
		}
		return err
	}
	if err := here.Begin(ctx); err != nil {
		return r, undone(fmt.Errorf("%w (nothing deleted)", err))
	}
	r.name = here.Name()
	if here.Owns() {
		if r.kinds, err = removeLocalServices(project, removeServices); err != nil {
			return r, undone(err)
		}
	}
	// The last check and the DEL in one script; then the keys that came back.
	r.keys, r.left, err = deleteQuiet(ctx, client, project)
	var rescan *bus.RescanError
	switch {
	case err != nil && !errors.As(err, &rescan):
		return r, undone(deleteErr(project, r.keys, r.kinds, err))
	case err != nil || len(r.left) > 0:
		// The keys were deleted, and something may still write: no file moves.
		if here.Owns() {
			r.says = fmt.Sprintf("this machine's files of it have not moved: once nothing of it runs, agentbus -p %s past close %s", project, r.name)
			r.stays = true
		}
		if err != nil {
			return r, fmt.Errorf("%w; %s", deleteErr(project, r.keys, r.kinds, err), r.says)
		}
		return r, nil
	}
	if err := here.Gone(ctx); err != nil {
		return r, fmt.Errorf("deleted %d %s of %s, but this machine's files of it are not all in past/: %w; agentbus -p %s past close %s finishes", r.keys, textfmt.Plural(int(r.keys), "key"), project, err, project, r.name)
	}
	if !r.stays {
		// Its [project.<p>] table of config.toml goes with it (quota settings
		// §2.2): a project deleted keeps no thresholds behind. Keys that came
		// back are no clean delete: the table stays (reviewer-codex).
		if terr := config.RemoveProject(config.Path(os.Getenv), project); terr != nil {
			return r, fmt.Errorf("%s deleted, but its [project.%s] table in config.toml was not removed: %v", project, project, terr)
		}
	}
	return r, nil
}

// deleteErr says what a failed delete did and did not do: never "nothing
// deleted" once the keys are gone (foureyes), and the units removed before.
func deleteErr(project string, n int64, kinds []string, err error) error {
	var refused *bus.DeleteRefusal
	var rescan *bus.RescanError
	var old *bus.OldCopyGone
	switch {
	case err == nil:
		return nil
	case errors.As(err, &rescan): // the keys are gone
		return fmt.Errorf("deleted %d %s of %s, then could not %s: %v", n, textfmt.Plural(int(n), "key"), project, rescan.Next(), rescan.Err)
	case errors.Is(err, bus.ErrOutcomeUnknown):
		return fmt.Errorf("%s: %w; busmon --list shows what remains%s", project, err, removedNote(kinds))
	case errors.As(err, &old):
		return fmt.Errorf("%s: %w (nothing else deleted%s)", project, err, removedNote(kinds))
	case errors.As(err, &refused):
		return fmt.Errorf("%s: %w (nothing deleted%s)", project, err, removedNote(kinds))
	}
	return fmt.Errorf("%s: %w (nothing deleted%s)", project, err, removedNote(kinds)) // nothing was written
}

// removedNote names the units removed before a delete that did not happen.
func removedNote(kinds []string) string {
	if len(kinds) == 0 {
		return ""
	}
	return "; its " + strings.Join(kinds, " and ") + " " + textfmt.Plural(len(kinds), "service") + " here was removed"
}

// removeLocalServices stops and removes the project's services on this
// machine (units and environment file; logs and data stay).
func removeLocalServices(project string, removeServices func(string) ([]string, error)) ([]string, error) {
	if removeServices == nil {
		return nil, nil
	}
	kinds, err := removeServices(project)
	if err != nil {
		return nil, fmt.Errorf("removing the services of %s: %w (nothing deleted; agentbus --project %s service remove)", project, err, project)
	}
	return kinds, nil
}

// reportRemovedServices removes the services and says so (a project with no
// keys left still has its units removed).
func reportRemovedServices(project string, removeServices func(string) ([]string, error)) error {
	kinds, err := removeLocalServices(project, removeServices)
	if err != nil {
		return err
	}
	printRemovedServices(project, kinds)
	return nil
}

func printRemovedServices(project string, kinds []string) {
	if len(kinds) > 0 {
		fmt.Printf("Stopped and removed the %s %s of '%s' on this machine.\n", strings.Join(kinds, " and "), textfmt.Plural(len(kinds), "service"), project)
	}
}

// localServices removes a project's units under this machine's manager.
func localServices(project string) ([]string, error) {
	return removeUnits(project, os.Getenv, func() (service.Manager, error) { return localManager(os.Getenv) })
}

// localManager is this machine's service manager: nil without an error only
// when the person chose none (service.Local).
func localManager(getenv func(string) string) (service.Manager, error) {
	return service.Local(runtime.GOOS, service.CommandRunner(service.ManagerBin(runtime.GOOS, getenv)), getenv)
}

// removeUnits removes project's units under detect's manager, then its
// environment file; a manager that cannot be checked is an error, so the
// delete stops with nothing deleted (reviewer-codex).
func removeUnits(project string, getenv func(string) string, detect func() (service.Manager, error)) ([]string, error) {
	m, err := detect()
	if err != nil {
		return nil, fmt.Errorf("cannot check the services of %s on this machine (%w)", project, err)
	}
	if m == nil {
		return nil, nil
	}
	units, err := m.List()
	if err != nil {
		return nil, err
	}
	paths, err := service.PathsFrom(getenv)
	if err != nil {
		return nil, err
	}
	var done []string
	for _, u := range units {
		if u.Project != project {
			continue
		}
		if err := m.Remove(u.Project, u.Kind); err != nil {
			return done, err
		}
		done = append(done, u.Kind)
	}
	if err := os.Remove(paths.EnvFile(project)); err != nil && !os.IsNotExist(err) {
		return done, err
	}
	return done, nil
}

// listProjects writes the `busmon --list` table to out. A broker with no
// projects reports on stderr and leaves out untouched, so `busmon --list | wc -l`
// counts projects and nothing else.
func listProjects(host string, out io.Writer, now time.Time) error {
	client, err := bus.Connect(host)
	if err != nil {
		return fmt.Errorf("Redis connection failed: %w", err)
	}
	defer client.Close()

	list, err := bus.Projects(context.Background(), client)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(os.Stderr, "no projects on this bus yet")
		return nil
	}
	if hidden, err := bus.Hidden(context.Background(), client); err == nil && len(hidden) > 0 { // Redis that is down has failed above
		fmt.Fprintf(os.Stderr, "warning: what Redis has under the same name looks like another project, which this list hides: %s\n", strings.Join(hidden, ", "))
	}
	_, err = io.WriteString(out, projectTable(list, now))
	return err
}

const (
	staleAfter = 10 * time.Minute

	feedCap = 500 // ACTIVITY lines retained for display + selection

	pollBudget     = 3 * time.Second // deadline for ALL of one tick's reads
	tailRetry      = 2 * time.Second // pause before resuming the feed after a broker error
	requestPoll    = 5               // ticks between follow-up view refreshes
	wakePoll       = 5               // ticks between dispatcher-badge reads (Obligation/Wake/DispatchAlive)
	openThreadScan = 1000            // cmd entries scanned for unanswered exchanges and waiting replies
)

// agentState is what busmon knows about one agent, with the three facts the old
// chip conflated kept apart:
//
//	state/message/stateAt — the last state the agent DECLARED, and when.
//	lastSeen              — the last time it published anything at all. A report
//	                        proves the process is alive; it does not refresh the
//	                        declared state, so the two stamps differ on purpose.
//	armed                 — a live subscribe lease. A lease, not a state.
type agentState struct {
	delivered  string          // its cmd group's last-delivered id (the Requests view's unread/read)
	pendingIDs map[string]bool // its pending list
	deliveryOK bool            // both read on the last dispatcher-facts tick
	state      string
	message    string
	stateAt    time.Time         // when the state above was declared
	answeredAt time.Time         // qualifying human reply after a waiting declaration; display-only
	forYou     bool              // idle, and the message names the person (forYouHint): a hint, never a state
	lastSeen   time.Time         // last activity of any kind on the bus
	gated      int               // open 4-eyes challenges (flag "gate N")
	gates      map[string]string // those challenges, ref → "<challenger>|<summary>" (replaced whole, never mutated)
	armed      bool              // a live subscribe lease exists (flag "armed")
	lag        int64             // unconsumed {p}:cmd entries of the agent's group (detail only)
	pane       string            // the terminal id from the agents hash (detail only)
	waiting    int64             // wake-relevant messages (pending + unread): the queue column
	stale      int               // addressed entries older than the dispatch horizon (flag "stale N")
	gap        bool              // entries may have been trimmed unread (detail only)
	wake       *bus.WakeRecord   // the dispatcher's wake record, nil when none

	pid            int                 // AgentSnapshot.PID (0 = not recorded)
	pidStart       uint64              // AgentSnapshot.PIDStart
	queueKnown     bool                // an Obligation read has succeeded at least once
	queueFailed    bool                // the latest attempted Obligation read failed (or the broker is down)
	queueAt        time.Time           // time of the last successful Obligation read
	ctxRaw         string              // UsageSnapshot.Ctx exactly as read
	ctxFill        *bus.ContextFill    // {p}:context, nil when not published (unknown)
	bg             *bus.Background     // its background work (progress-line §4), nil when none
	bgFailed       bool                // the latest read of it, or of bgTasks, failed: the row says "… ?"
	bgTasks        *bus.BgTasks        // what its hooks said of its background tasks ({p}:bgtasks, background-work-visible step 3), nil when none
	obsBgProcs     int                 // the observation's active non-helper descendants (bg_procs)
	obsBgOldest    time.Time           // the oldest one's first sight by the dispatcher (bg_oldest); zero = none
	obsBgRead      bool                // the observation read the tree (bg_procs_read, dispatch-bg-tasks)
	obsMem         int64               // the observation's mem_bytes: its terminal tree's resident memory (agent-resource-limits §5); 0 none
	obsTopMem      int64               // top_bytes: the tree's largest process's; 0 none
	obsTopPID      int                 // top_pid: that process's pid (its name is read locally only); 0 none
	obsCap         int64               // mem_cap: the agent's share of its holder's memory cap (step 3e); 0 none
	obsCPU         *int                // cpu_pct: the tree's CPU over the dispatcher's window, % of one core; nil unknown
	obsLocal       bool                // a service record names this machine: obsTopPID is a pid here, its name readable (memoryHere's rule)
	registered     bool                // listed in {p}:agents (the conductor only reports: not an @all target)
	provider       string              // whose quota it draws on (AGENT_BUS_PROVIDER at launch)
	client         string              // its client (claude, codex, kimi…), from the launcher
	identSession   string              // the session proved with its process (the U page: counted or not)
	held           bool                // its provider is held by the dispatcher (quota)
	heldUntil      time.Time           // until when, when held
	loginHeld      int64               // its own login hold: the expiry (Unix ms) of hold-login:<agent>, 0 none
	openAsk        int                 // unanswered questions of its open ask
	wip            wipFacts            // its in-flight requests and the project's limit (wip.go), stamped on each poll
	askID          string              // that ask's id
	paused         bool                // the project is paused ({p}:pause holds a record)
	obsBusy        bool                // the dispatcher saw its pane running a turn ({p}:observed)
	auto           bool                // its state was flipped by its client's turn hooks, not declared (auto-state)
	idleHintAfter  time.Duration       // display.idle_hint_after: idle? after this long seen ready (0 = off)
	bgWarnAfter    time.Duration       // display.bg_warn_after: the bgN badge warns once a task is this old (0 = never)
	obsState       string              // the host's status of the terminal at that inspection
	obsAt          time.Time           // when ({p}:observed at, Redis TIME); zero = not observed
	clientUpdate   *bus.ClientUpdate   // a newer client installed than this process runs ({p}:observed update)
	host           hostFacts           // its terminal on a holder: blocked, draft, background skip (hostfacts.go)
	presence       presenceFacts       // what it owes and whether it is required: its presence (presence.go)
	obsSince       time.Time           // first reading of that state (an episode, v0.15)
	obsPrompt      bool                // its pane was seen blocked, fresh: its client asks something
	obsOwnPID      bool                // the observation is of its current process
	obsScreenSince time.Time           // first reading of the current screen (zero: none; agent-screen-blocked §3)
	stuckAfter     time.Duration       // dispatch.stuck_after: an unrecognised screen this long unchanged reads stuck (0 = off)
	swapping       bool                // agentbus swap is replacing it ({p}:swap:<name>, v0.15)
	reloading      bool                // agentbus reload holds the same intent, kind reload (lifecycle part C)
	retiring       bool                // retire --forget holds the same intent, kind retire (pop-auto-retire)
	repairing      bool                // the self-repair watcher holds the same intent, kind self-repair (self-repair spec 4.1)
	popDoneAt      time.Time           // the dispatcher judged this pop done for the episode declared then; zero = not done
	handoff        bool                // a pending declared hand-off ({p}:handoff, lifecycle part A)
	trustFolder    string              // the folder its client's prompt asks to trust, not trusted yet (first-run-trust); "" = none or unknown
	fallback       *bus.FallbackRecord // it runs on a fallback profile ({p}:fallback, v0.15.1)
	helper         *bus.HelperRecord   // its code-intel relay ({p}:helpers, code-intel §8), nil: none recorded
	model          *bus.ModelVerdict   // the last roles doctor verdict ({p}:doctor, v0.15.1)
	judgedAt       time.Time           // the shell's snapshot time (clock); zero in shared's own state
}

// shared is every piece of bus state the polling goroutines publish to the UI.
// One mutex covers all of it: the writers are two background goroutines, the
// reader is the shell's poll command (takeSnapshot, under the lock), and the whole snapshot is
// small enough that finer locking would only buy bugs.
type shared struct {
	mu sync.Mutex
	// The swap ledger read for the notices (busmon-notice): the cursor, and
	// what the polls read since the last pollMsg took it (takeSwapNews).
	swapCur        swapCursor
	swapNews       []bus.SwapEvent
	swapLost       bool
	person         string // busmon's identity, for the "for you" hint; constant
	agents         map[string]*agentState
	pilot          string                        // pilot-lease driver, "" = autonomous
	update         string                        // a newer release tag found by checkForUpdate, "" = none
	codexUpdate    string                        // a newer Codex published, its line (watchCodex), "" = none
	budgets        map[string]bus.BudgetSnapshot // account scope, per provider
	dispatch       string                        // "", "up" or "down"
	missions       string                        // "" (no conductor, nothing loaded), "up" or "down", or a service state
	conductorArmed bool                          // the conductor's receiver lease is live (the Services footer)
	missionRun     *missionRun                   // a change whose missions run (the Services footer), nil none or unread
	svcInst        *bus.ServicesInstall          // the {p}:services marker (nil: no services)
	pause          *bus.PauseRecord              // the project pause (nil: not paused)
	pauseFailed    bool                          // the last pause read failed: pause holds the kept value
	holds          map[string]int64              // provider → reset (Unix s) of its quota hold
	quotaDrain     string                        // the provider whose quota drains the run ({p}:run), "" none; a failed read keeps it
	asks           []bus.Ask                     // agents' questions for people
	asksFailed     bool                          // their last read failed: asks keeps what was known
	personGates    map[string]string             // gates on the person (ref → meta), when the person is no agent
	pace           paceTracker                   // per provider window: rate of use, display only
	svcRecs        map[string]bus.ServiceRecord  // each service's last state
	board          map[string]bus.BoardEntry
	requests       []request                  // tracked requests read from the board
	mergeQ         bus.MergeQueueRecord       // the merge queue's cache (merge-queue), as last read
	mergeQRead     bool                       // the reader can read it: a row may say it is unknown
	mergeQErr      string                     // the last read failed: why
	mergeYes       mergeYeses                 // the person's yeses recorded for its rows (merge_yes.go)
	mergeTrust     mergeTrust                 // whether those records can be believed
	ciHist         map[string]bus.CIHistEntry // {p}:cihist by head, as last read (board-plan-chat-r3 §3.1); a failed read keeps it
	requestsReadAt time.Time                  // when the read that gave requests began (a failed read keeps both)
	threads        []openThread               // cmd exchanges with no answer in retained history
	health         health                     // the MONITOR's own link to the broker
	guardianHealth map[string]guardian.Record
	acl            aclView // the broker ACL drift, from the agentbus beside busmon (aclsync.go)
	guardianNotes  map[string]guardian.Note
	guardianNow    time.Time     // Redis TIME at the last good read
	guardianNowAt  time.Time     // the local clock at that read: guardianNow advances from it
	configNote     string        // non-fatal user configuration issue
	idleHint       time.Duration // display.idle_hint_after, for every agent's idle? flag (auto-state)
	bgWarn         time.Duration // display.bg_warn_after, for every agent's bgN badge (agents-bg-flags)
	stuckAfter     time.Duration // dispatch.stuck_after, for every agent's stuck state (agent-screen-blocked §3)
	cmdHistory     []bus.Event   // bounded retained cmd sample used for waiting/reply correlation
	cmdOldest      time.Time     // oldest event in the retained sample; zero when none
	cmdHistoryOK   bool          // last bounded cmd read succeeded
	lastPollAt     time.Time     // last fully successful snapshot tick
	plan           planState     // the batch's plan (P), derived in pollOnce
	tok            tokState      // the U page's tokens and account history (tokens_view.go)
	tokOpen        bool          // the U page is open: only then are they read (a keyspace SCAN per read)
	tokWasOpen     bool          // it was open at the last poll: a read is due on each opening
	tokAttempt     int           // the tick of the last read attempt, success or not
	// trustOf is the folder a gated client asks about for a prompting agent
	// on this host (first-run-trust, trust_foryou.go); nil: no trust line.
	trustOf func(client, boot string, pid int, start uint64) string
	// ideasOf reads the project's ideas from the broker ({p}:ideas: the Work
	// page's IDEAS and F6, work_ideas.go); nil: no ideas read.
	ideasOf  func() ([]bus.Idea, error)
	ideas    []bus.Idea
	ideasErr bool // the last read failed: IDEAS says so, never "none"
	// notesOf reads the idea notes of the project's checkout on this machine
	// (views-redesign §7 step 1, work_ideas.go); nil: no checkout here.
	notesOf  func() ([]memory.Question, error)
	notes    []memory.Question
	notesErr bool // the last read failed: IDEAS says so too
	// releasesOf reads the release tags and plan files of the project's
	// checkout on this machine (V's release list over the Plan tab, releases.go);
	// nil: no checkout here.
	releasesOf func(context.Context) (releaseData, error)
	// forge is the checkout's forge (delivery.forge and its origin), read
	// once at start: a merge's command names it (plan-lifecycle §A6).
	forge      forge.Forge
	releases   releaseData
	releasesAt time.Time // the last read attempt
	// baseOfferOf computes the delivery base offer of the open project on
	// this machine (deliverybase.go); nil without one. baseOffer is its last
	// read, nil when none.
	baseOfferOf baseOfferReader
	baseOffer   *baseoffer.Offer
	// runStopOf reads run.json on this machine (team_start.go); runStop is
	// the cause of a stop the person made (down, suspend), "" otherwise.
	runStopOf func() string
	runStop   string
	drain     drainView // the holder drain that runs here, or the last one (drain.go)
	// promote is master's open promotion ({p}:promote:open, busmon-future
	// §6.2), read with the asks; nil none. A failed read keeps the last.
	promote *bus.PromoteRecord

	// delivery is single-approval's facts (step 3b): the 7-day provider
	// warning and deliver's one-approval traces, read by readDelivery;
	// sameProviderOf reads the project's delivery.same_provider_ok.
	delivery       deliveryFacts
	sameProviderOf func() string
	// codeIntelRolesOf is the roles code-intel runs for (code_intel.roles,
	// this machine's config): another agent's relay record shows no cell.
	// nil, every record shows.
	codeIntelRolesOf func() map[string]bool
	// lsp is the header's badge's facts (lsp_badge.go), its servers read by
	// lspServersOf.
	lsp          lspFacts
	lspServersOf func() lspFacts
}

func main() {
	opts, set, err := parseFlags(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		os.Exit(2)
	}
	if opts.version {
		fmt.Println("busmon version " + buildinfo.Version)
		return
	}
	if err := applyURL(opts, os.Getenv, os.Setenv); err != nil { // --url: every connection below, and a switched busmon, reach it (busmon-cli-flags item 4)
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(2)
	}
	// The broker user, while broker.acl is on (step 4b): busmon's, unless an
	// agent's identity or process tree makes it agent's (or master's).
	bus.SetConnectEntry(bus.ACLEntryBusmon, agentcaller.AncestorIn)
	flags := settingsFlags{
		LimitSet: set["limit"], Limit: opts.limit, Theme: ifSet(set["theme"], opts.theme), As: ifSet(set["as"], opts.as),
	}
	settings := loadBusmonSettings(os.Getenv, flags)
	dateFormat = settings.DateFormat // every reset busmon writes (quota settings §2.3)
	// --new chooses the project, so like --list it must run before the
	// project-required exit, and before --reset and --delete: a picker never
	// purges or deletes, whatever else is on the line. It needs only the
	// theme, so a bad --as (it writes nothing) cannot stop it.
	if opts.pick {
		os.Exit(runPicker(opts.host, settings.Theme))
	}
	if err := settings.validateIdentity(); err != nil {
		fmt.Fprintf(os.Stderr, "error: --as: %v\n", err)
		os.Exit(1)
	}
	limit := settings.Limit
	setContextKey(settings.ContextKey) // status-summary §4.1
	setEnterSends(settings.EnterSends) // board-plan-k K4
	ctxAlert = bus.ContextAlert(os.Getenv)
	ctxUrgent = bus.ContextUrgent(os.Getenv)
	memWarnAt = config.Machine(os.Getenv).Float("limits.warn_at")
	if _, err := ResolveTheme(settings.Theme, "", "", false, 1<<24); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(2)
	}

	// --list answers "which projects are on this bus?", so it MUST run before the
	// project-required exit below — that error is the very thing it exists to
	// resolve. It also wins over --reset: a read-only query never purges.
	if opts.list {
		if err := listProjects(opts.host, os.Stdout, time.Now()); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// --delete names its own target, so like --list it must not require --project.
	// It also sits above --reset: purging a project's history on the way to
	// deleting the project would be work done twice and a confirmation asked twice.
	if why := refuseDestructive(context.Background(), opts, os.Getenv, agentcaller.Ancestor); why != "" {
		fmt.Fprintf(os.Stderr, "error: %s\n", why)
		os.Exit(1)
	}
	if opts.delete != "" {
		var files func() (projfiles.Options, error) // projects.delete_files and delete_backups (projects-admin §5.5)
		if settings.DeleteFiles || settings.DeleteBackups {
			host, _ := os.Hostname()
			files = func() (projfiles.Options, error) {
				o, err := projectFiles(opts.delete, os.Getenv, host)
				o.Files, o.Backups = settings.DeleteFiles, settings.DeleteBackups
				return o, err
			}
		}
		if err := deleteProject(opts.host, opts.delete, opts.yes, os.Stdin, time.Now(), realDeleteDeps(files)); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// The project (project-switch note §2.5): --project, AGENT_BUS_PROJECT,
	// then the one last used against this broker, when it still has keys.
	project := startProject(opts.project, os.Getenv("AGENT_BUS_PROJECT"), "", nil)
	var client *bus.Conn
	if project == "" {
		if client, err = bus.Connect(opts.host); err == nil {
			last := readLastUsed(lastUsedPath(), client.Broker())
			project = startProject("", "", last, func(p string) (bool, error) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				keys, err := bus.ProjectKeys(ctx, client, p)
				return len(keys) > 0, err
			})
		}
	}
	if project == "" {
		// Nothing names one: the picker's screen opens one here (§2.5); with
		// no terminal to show it, how to name one.
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Fprint(os.Stderr, noProjectText())
			os.Exit(1)
		}
		chosen, code := runOpenHerePick(opts.host, settings.Theme)
		if chosen == "" {
			os.Exit(code)
		}
		os.Exit(openPicked(chosen, opts, set, os.Stderr))
	}
	bus.SetConnectProject(project) // a reviewer's busmon logs in as rev:<project>:<role> (reviewer-acl-user §4)
	// busmon writes as a person, never as an agent: --as, AGENT_BUS_HUMAN / identity.as, then person.name, else "pilot" (loadBusmonSettings).
	self, err := humanIdentity(settings.Identity, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: --as: "+err.Error())
		os.Exit(1)
	}

	if client == nil {
		if client, err = bus.Connect(opts.host); err != nil {
			fmt.Fprintf(os.Stderr, "error: Redis connection failed: %v\n", err)
			os.Exit(1)
		}
	}
	b, err := bus.Open(client, project)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	readArchive(b, project)
	// Last used, at start (a crash or a closed terminal still records it).
	_ = writeLastUsed(lastUsedPath(), client.Broker(), project)
	ctx := context.Background()

	// --reset purges the project's streams before the TUI starts (terminal still
	// in normal mode for the confirmation prompt). XTRIM clears history but keeps
	// consumer groups + armed/pilot/gate leases.
	if opts.reset {
		if !opts.yes && !confirmReset(project, os.Stdin) {
			fmt.Println("Cancelled.")
			os.Exit(0)
		}
		removed, err := b.Purge(ctx, bus.ResetKinds)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: purge failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Purged: %d entries removed.\n", removed)
	}

	_, noColor := os.LookupEnv("NO_COLOR")
	t, err := ResolveTheme(settings.Theme, "", os.Getenv("COLORFGBG"), noColor, terminalColors())
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(2)
	}
	th = t
	renderMode = settings.Rendering // tui-rendering §3 (graphs.go)
	iconMode = settings.Icons       // the Activity feed's person glyph (busmon-human-bell-icons)

	// Everything the background goroutines publish to the shell. Empty until
	// the first tick: an unknown budget stays blank rather than implying 0%
	// used. The monitor's link starts healthy because bus.Connect just pinged it.
	st := projectShared(ctx, b, project, self, settings, os.Getenv)
	cachePath := busmonCachePath(project)
	cache, cacheErr := loadBusmonCache(cachePath, project)
	if cacheErr != nil {
		st.configNote = joinNote(st.configNote, "local busmon cache unavailable")
	}
	tour, tourErr := loadTourMarker(tourMarkerPath()) // the machine's, not the project's: the panels are the same everywhere
	if tourErr != nil {
		st.configNote = joinNote(st.configNote, "tour marker unreadable")
	}
	if settings.UpdateCheck {
		go checkForUpdate(ctx, st)             // at most once a day; silent offline (updates.check, AGENT_BUS_NO_UPDATE_CHECK=1 turns it off)
		go watchCodex(ctx, st, true, b.Agents) // a newer Codex than its agents run (login-updates 4), same opt-out
	}
	go watchHostFacts(ctx, st, b, busmonActivity(project), project) // blocked, draft, background skip on the row (herdr exit 7b2)
	go watchPresence(ctx, st, b)                                    // stopped, lost and why (cleaning-up-agents step 1b)
	aclW := liveACLWatch(os.Getenv)                                 // the broker ACL drift, through the agentbus beside busmon (acl-sync PR 2b)
	go watchACL(ctx, st, aclW, func() string { return aclFingerprint(os.Getenv) })

	drains := realDrainSource(project, os.Getenv) // /drain, and the drain that runs, whoever started it
	if drains != nil {
		go watchDrain(ctx, st, drains.dir)
	}

	// The Elm shell (busmon Charm spec): Update drives everything, View draws
	// the model; the poll runs in its commands, the tail is fed in below.
	shell := newLaunchShell(opts, os.Getenv, shellConfig{ctx: ctx, liveFrom: time.Now(), sound: newSoundOut(os.Getenv), reader: b, w: b, st: st, project: project, self: self, attachDir: attachmentsDir(), opener: realURLOpener(),
		settings: settings, cache: cache, cachePath: cachePath, tour: tour,
		docker: realSvcRunner, holders: realHolders(project), about: withCodexUpdate(realAboutSources(os.Getenv), st), worktrees: realWorktreeSource(project, os.Getenv), brokerHost: opts.host, histDir: historyDirOf(project),
		getenv: os.Getenv, ancestor: agentcaller.Ancestor, flags: flags, retheme: func(name string) (*Theme, error) { // as at the start, with the page's choice
			return ResolveTheme(name, "", os.Getenv("COLORFGBG"), noColor, terminalColors())
		},
		sleepRunner: realSleepRunner(agentbusBeside()), sleepLog: realSleepLog(os.Getenv), sleepWait: realSleepWait(os.Getenv),
		drain: drains, terms: busmonTerms(project), agentbusBin: agentbusBeside(), acl: aclW,
		admin: adminSourceFor(client, os.Getenv, self), native: nativeSourceFor(os.Getenv, self), files: atSourceFor(project, os.Getenv),
		from: opts.from,
		projectHasKeys: func(ctx context.Context, p string) (bool, error) {
			keys, err := bus.ProjectKeys(ctx, client, p)
			return len(keys) > 0, err
		},
		listProjects: func(ctx context.Context) ([]string, error) {
			sums, err := bus.Projects(ctx, client)
			names := make([]string, 0, len(sums))
			for _, s := range sums {
				names = append(names, s.Project)
			}
			return names, err
		}})
	prog := tea.NewProgram(shell, tea.WithContext(ctx))

	// Backfill, then live-tail. With a limit, fetch the last N merged entries up
	// front (fatal on error, while the terminal is still ours) and resume the
	// live tail from the per-stream cursors Recent returns — no replay, no "$"
	// gap. limit <= 0 keeps the original behavior: replay all retained history.
	cursors := map[string]string{}
	var backfill []bus.Event
	if limit > 0 {
		recent, cur, err := b.Recent(ctx, streamKinds, limit)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: backfill failed: %v\n", err)
			os.Exit(1)
		}
		backfill = recent
		for k, v := range cur {
			cursors[k] = v
		}
	}
	handle := func(e bus.Event) {
		cursors[bus.StreamKey(project, e.Kind)] = e.ID
		prog.Send(tailMsg{events: []bus.Event{e}}) // ingested in Update (ingestEvent)
	}
	go func() {
		if len(backfill) > 0 {
			prog.Send(tailMsg{events: backfill, backfill: true})
		}
		replayAll := limit <= 0 // no --limit: replay everything once…
		for {
			var err error
			if replayAll {
				replayAll = false
				err = b.Tail(ctx, "0", streamKinds, handle)
			} else {
				err = b.TailFrom(ctx, cursors, streamKinds, handle) // …then always from where we stopped
			}
			if ctx.Err() != nil {
				return
			}
			// Without this retry the feed dies quietly when the broker goes
			// away; handle keeps `cursors` current, so the resumed tail neither
			// replays nor skips.
			if err != nil {
				st.setHealth(err)
			}
			time.Sleep(tailRetry)
		}
	}()

	final, err := prog.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	if fm, ok := final.(Model); ok && fm.exitNote != "" { // the open project deleted (projects-admin §5.2.3)
		fmt.Println(fm.exitNote)
	}
	if fm, ok := final.(Model); ok && fm.switchTo != "" { // the project switch: save, then re-execute
		os.Exit(finishSwitch(fm, opts, set, os.Stderr))
	}
}

// terminalColors is the terminal's colour depth for ResolveTheme: true colour,
// 256, 16, or none (not a terminal, or NO_COLOR-like environments).
func terminalColors() int {
	switch colorprofile.Detect(os.Stdout, os.Environ()) {
	case colorprofile.TrueColor:
		return 1 << 24
	case colorprofile.ANSI256:
		return 256
	case colorprofile.ANSI:
		return 16
	}
	return 0
}

// noProjectText is what busmon says without a project (stranger-test): how to
// name one, and how to find one.
func noProjectText() string {
	return "error: no project: busmon --project <p> (or AGENT_BUS_PROJECT)\n" +
		"  busmon --list   the broker's projects\n" +
		"  busmon --new    choose one and open it\n"
}

// refuseDestructive refuses --delete and --reset to an agent caller
// (projects-admin §5.4): the shared rule agentbus suspend and resume run.
// Defence in depth, not a boundary: a double fork with the variable cleared
// escapes it.
func refuseDestructive(ctx context.Context, o busmonOpts, getenv func(string) string, ancestor func(context.Context) (string, error)) string {
	switch {
	case o.delete != "":
		return agentcaller.Refuse(ctx, getenv, ancestor, "deleting a project", "busmon")
	case o.reset:
		return agentcaller.Refuse(ctx, getenv, ancestor, "purging a project's streams", "busmon")
	}
	return ""
}

// newShared is the state the background goroutines publish to the shell,
// before the first tick: the person, the settings every agent's judgement
// reads (the idle hint, stuck_after), and a healthy link (bus.Connect just
// pinged it). The project's readers (trust, ideas) are set by the caller.
// projectShared is the shared state main starts with for project: its
// broker's ideas, and this machine's trust line, idea notes and releases
// (wireLocalReaders).
func projectShared(ctx context.Context, b *bus.Bus, project, self string, settings busmonSettings, getenv func(string) string) *shared {
	st := newShared(self, settings)
	st.ideasOf = brokerIdeasOf(ctx, b)
	wireLocalReaders(st, project, getenv)
	return st
}

func newShared(self string, settings busmonSettings) *shared {
	return &shared{
		person:     self,
		agents:     map[string]*agentState{},
		budgets:    map[string]bus.BudgetSnapshot{},
		board:      map[string]bus.BoardEntry{},
		health:     health{ok: true, since: time.Now()},
		configNote: settings.Note,
		idleHint:   settings.IdleHint,
		bgWarn:     settings.BgWarn,
		stuckAfter: settings.StuckAfter,
	}
}
