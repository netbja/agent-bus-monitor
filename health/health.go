// Package health defines the deterministic health check catalogue and its
// serializable results. It has no Redis or process dependencies.
package health

import (
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

type Status string

const (
	OK      Status = "ok"
	Warn    Status = "warn"
	Fail    Status = "fail"
	Unknown Status = "unknown"
)

// Definition is static metadata shared by dispatch, the CLI and busmon.
type Definition struct {
	ID          string
	Title       string
	Interval    time.Duration
	Deadline    time.Duration
	Remediation string
	Order       int
	// Where a measured problem goes on busmon's F5 (busmon pages, Health):
	// Person are the statuses only the person can fix, with Command the one
	// command they run; Reasons the evaluator's codes (Outcome.Reason) that
	// are the person's whatever the status, each with its command; every
	// other warn or fail is in hand, dealt with by Handler. A fixed property
	// of the check, its status and its code, never read from its detail.
	Person  []Status
	Command string
	Reasons map[string]string
	Handler string
}

// Place is where a check stands for the person.
type Place string

const (
	PlaceForYou      Place = "for you"      // only the person can fix it
	PlaceInHand      Place = "in hand"      // something already deals with it
	PlaceFine        Place = "fine"         // measured ok
	PlaceNotMeasured Place = "not measured" // no current measurement: never fine
)

// PlaceOf is the place of rec read as status s (its effective status): a
// warn or fail whose reason is one of the check's Reasons is for you,
// whatever the check's usual place.
func (d Definition) PlaceOf(rec Record, s Status) Place {
	if _, ok := d.Reasons[rec.Reason]; ok && rec.Reason != "" && (s == Warn || s == Fail) {
		return PlaceForYou
	}
	return d.Place(s)
}

// CommandOf is the person's command for rec: its reason's, else the check's.
func (d Definition) CommandOf(rec Record) string {
	if c, ok := d.Reasons[rec.Reason]; ok && rec.Reason != "" {
		return c
	}
	return d.Command
}

// Place is the place of status s for this check.
func (d Definition) Place(s Status) Place {
	switch s {
	case OK:
		return PlaceFine
	case Warn, Fail:
		for _, p := range d.Person {
			if p == s {
				return PlaceForYou
			}
		}
		return PlaceInHand
	}
	return PlaceNotMeasured
}

// Catalogue contains only checks in the v0.19.0 release split. Later checks
// such as the canary, scanner and project-defined commands are deliberately
// not registered here.
var Catalogue = []Definition{
	{ID: "services", Title: "Services", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "Inspect the service log; restart only when its restart budget allows. Missions waiting for Git: run git init in the project directory.", Order: 1, Handler: "sentinel",
		Reasons: map[string]string{ // a spent kind has given up: restarting it interrupts nothing
			ReasonBudgetSpent:         "agentbus --project <project> service restart",
			ReasonBudgetSpentDispatch: "agentbus --project <project> service restart dispatch",
			ReasonBudgetSpentMissions: "agentbus --project <project> service restart missions",
			ReasonWaitingGit:          "git init"}},
	{ID: "agent-identity", Title: "Agent identity", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "Re-check agentbus agents and the project's holder terminals; ask the person before acting on an identity conflict.", Order: 2, Handler: "master"},
	{ID: "agent-launch", Title: "Agent launch and identity", Interval: 5 * time.Minute, Deadline: 5 * time.Second, Remediation: "Relaunch through agentbus with the configured role; do not edit a live pane.", Order: 3, Handler: "master"},
	{ID: "model-drift", Title: "Model drift", Interval: 24 * time.Hour, Deadline: 30 * time.Second, Remediation: "Review the result with agentbus roles doctor before changing roles.toml.", Order: 4, Person: []Status{Warn, Fail}, Command: "agentbus roles doctor"},
	{ID: "runaway", Title: "Runaway work", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "Inspect the pane read-only and ask master or the person; never interrupt for this warning.", Order: 5, Handler: "master"},
	{ID: "cmd-delivery", Title: "Cmd delivery", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "Inspect the named consumer group; recover delivery only through its normal consumer.", Order: 6, Handler: "master"},
	{ID: "cmd-targets", Title: "Cmd targets", Interval: 5 * time.Minute, Deadline: 5 * time.Second, Remediation: "Correct the target through the normal sender; do not replay or delete entries automatically.", Order: 7, Handler: "master"},
	{ID: "quota-freshness", Title: "Quota freshness", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "Check provider connectivity; leave hold and release decisions to dispatch.", Order: 8, Handler: "dispatch"},
	{ID: "tracked-secrets", Title: "Tracked secret-like files", Interval: time.Hour, Deadline: 30 * time.Second, Remediation: "Remove the path from version control and rotate any credential that may have been committed.", Order: 9, Person: []Status{Warn, Fail}, Command: "git rm --cached <path>"},
	{ID: "redis-password", Title: "Redis exposure and password", Interval: 5 * time.Minute, Deadline: 5 * time.Second, Remediation: "Restrict Redis to loopback. The historical default password is replaced by the person, when it suits them, with ./setup.sh rotate-redis-password (an install on a fresh broker already gets a random one); an exported REDIS_PASSWORD or REDIS_URL overrides the password file. Sentinel never rotates it.", Order: 10, Person: []Status{Warn, Fail}, Command: "./setup.sh rotate-redis-password"},
	{ID: "service-env", Title: "Service environment permissions", Interval: 5 * time.Minute, Deadline: 5 * time.Second, Remediation: "Recreate the environment file with agentbus up and verify its permissions without printing it.", Order: 11, Person: []Status{Warn, Fail}, Command: "agentbus up <project>"},
	{ID: "installed-versions", Title: "Installed versions", Interval: 24 * time.Hour, Deadline: 30 * time.Second, Remediation: "Review the documented update path and upgrade only to a known-good version.", Order: 12, Person: []Status{Warn, Fail}, Command: "./setup.sh update"},
	{ID: "client-updates", Title: "Client updates", Interval: 5 * time.Minute, Deadline: 5 * time.Second, Remediation: "sentinel reloads the outdated agents (agentbus reload), idle ones only, master last; under propose, or with no sentinel registered, the person is asked through master; under off nothing is reloaded. Never type into a pane.", Order: 14, Handler: "sentinel"},
	{ID: "context", Title: "Context fill", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "The dispatcher told the agent to commit WIP and send master a hand-off; once it declares it, the dispatcher clears it. Escalated (no hand-off at context_urgent or past the deadline): if you are at the desk, interrupt the agent (Esc) and tell it to hand off now. Never type into its pane otherwise.", Order: 15, Handler: "dispatch",
		Reasons: map[string]string{"escalated": "interrupt the agent (Esc) and tell it: hand off now"}},
	{ID: "redis-version", Title: "Redis version", Interval: time.Hour, Deadline: 5 * time.Second, Remediation: "Behind in its major: the person updates the broker when it suits them (docker compose pull redis, then docker compose up -d redis), to the latest release of the same major. A newer major is never a warning: changing major is the person's decision after reading its release notes. Sentinel never restarts or upgrades the broker, it only reports.", Order: 16, Person: []Status{Warn, Fail}, Command: "docker compose pull redis"},
	{ID: "github", Title: "GitHub reachable", Interval: 15 * time.Minute, Deadline: 10 * time.Second, Remediation: "Check your git remote and credentials; try: git ls-remote <your remote URL>. The check measures reachability by SSH and HTTPS from the project's services; it makes no claim about pushing, and never fails.", Order: 17, Person: []Status{Warn, Fail}, Command: "git ls-remote <your remote URL>"},
	// The stall guard (spec 2026-11-01-stall-guard-design.md; judgement in stall.go).
	{ID: "team-stall", Title: "Team stall", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "Every agent is idle with nothing open and work ready in the plan. Sentinel tells master the next ready task; if master cannot act, the person is told. When only your own tasks are ready, read the plan.", Order: 18, Handler: "sentinel",
		Reasons: map[string]string{"waiting-person": "agentbus plan"}},
	{ID: "clear-stall", Title: "Clear after hand-off", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "An agent handed off and was not cleared; the detail gives the dispatcher's reason. When its pane is the one you have focused, switch to another pane and the dispatcher clears it.", Order: 19, Handler: "dispatch",
		Reasons: map[string]string{"pane-focused": "switch focus to another pane"}},
	{ID: "quiet-agent", Title: "Quiet agent", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "A directive reached an agent that has written nothing since; master resends it or asks the agent.", Order: 20, Handler: "master"},
	// The answer guard (board-drift §8; judgement in answerguard.go): no Person, no Reasons, so its warn stays In hand and never rings; the person's one ring is its notice.
	{ID: "agents-lost", Title: "Lost agents", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "An agent without a terminal owes something or is required (cleaning-up-agents §3): the detail names each with its reason. Master brings it back (agentbus pop <role> --resume, or self-repair for a required role) or reassigns what it owns. A stopped agent (optional, owing nothing) and a parked one are never listed.", Order: 40, Handler: "dispatch"},
	{ID: "person-unanswered", Title: "Person unanswered", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "An agent has not answered, on the bus, a directive the person typed to it, past dispatch.answer_after (10m; 0 is off). The dispatcher wakes the agent once with the answer's command; past twice answer_after the person is told once. An answer is a report --to the person or a reply to them; one answer covers every earlier directive. The dispatcher never answers for the agent, never types into its pane, never resends the directive.", Order: 39, Handler: "dispatch"},
	{ID: "idle-implementer", Title: "Idle implementer", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "An implementer (a role with the implement skill) is idle past dispatch.idle_after while a request addressed to it waits, not accepted. Master dispatches the next independent item (no stacked PRs: one PR per step from origin/<base>, the project's delivery base), or tells the implementer why it waits. Never a fail: it wakes master, not sentinel.", Order: 28, Handler: "master"},
	// vt-osc-title (screenunknown.go): an idle agent whose screen reads unknown.
	{ID: "screen-unknown", Title: "Unreadable screen", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "The dispatcher cannot read this idle agent's screen, so it cannot wake it. Attaching redraws the screen (agentbus attach <agent>, then detach); if it comes back, the screen holds something the client's signature does not know: report it with the screen.", Order: 38, Person: []Status{Warn, Fail}, Command: "agentbus attach <agent>"},
	// codex-sandbox-network part 2 (busrefused.go): an agent's bus calls refused by its sandbox.
	{ID: "bus-refused", Title: "Bus calls refused", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "An agent's client sandbox refuses its bus calls (or, on a unix socket, the socket's permissions: the same EACCES): the agentbus CLI printed bus-refused on its screen, so it cannot report, answer or give a verdict. Attach (agentbus attach <agent>) and approve its bus call, or relaunch it on a profile whose sandbox reaches the broker; master tells the person which. The dispatcher only reads the screen: it never approves for the agent.", Order: 41, Person: []Status{Warn, Fail}, Command: "agentbus attach <agent>", Handler: "master"},
	// The reviewers' relay (reviewer-acl-user §3, 2b; judgement in dispatchsvc's relayhealth.go).
	{ID: "relay", Title: "Reviewer relay", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "A reviewer's outbox holds entries the dispatcher's relay has not answered: nothing that reviewer does is applied meanwhile. Check the dispatch service (agentbus --project <project> service status) and its log; never write a reviewer's verdict for it.", Order: 42, Handler: "master"},
	{ID: "idle-master", Title: "Idle master", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "Master is idle past dispatch.master_idle_after with work only it can move: an approved head not delivered, a request addressed to it, or a check-back due. The dispatcher wakes master once per set of items; master moves it, or says why it waits (an ask, agentbus checkback with a new time, or agentbus merge-queue drop for a head that will never be pushed). Woken and idle again as long with the same items, the person is told once. Never a fail.", Order: 36, Handler: "master"},
	// The holder (herdr exit spec 4.4a; judgement in holder.go).
	{ID: "holder", Title: "Holder", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "The project's holder service is installed and no holder answers: every agent it held is gone, sentinel with them, so the fail is the person's (holder hardening H3): start the current build's instance (agentbus --project <project> service start holder), never restart a running one; the desktop is rung once per episode. A warn (holder_restarted) says a holder came back after a crash, names the agents that died with it and how long self-repair's queue takes to bring them back (one relaunch per pause, master first): master follows it; agentbus up or self-repair brings them back. A build that no longer answers (holder build <K> gone, cleaning-up-agents §6.1) names its agents with their presence: a warn when one is lost (master brings it back, agentbus pop <role> --resume, or reassigns what it owns), ok with the line when all stopped.", Order: 33, Person: []Status{Fail}, Command: "agentbus --project <project> service start holder", Handler: "master"},
	{ID: "holder-draining", Title: "Holder draining", Interval: 5 * time.Minute, Deadline: 5 * time.Second, Remediation: "An older build's holder still holds agents after an upgrade (it drains, it is never restarted). They move to the current build when relaunched; nothing is automatic. Past limits.holder_drain_stale_after (6h) it fails, naming the agents still in the old build: agentbus holder drain <project> relaunches them onto the current build, one at a time (agentbus --project <project> reload <agent> for one). Never service restart holder: it restarts the current build and kills its agents. The old build is never stopped by itself (agent-resource-limits §3.2).", Order: 34, Handler: "master"},
	{ID: "holder-memory", Title: "Holder memory", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "The holders and agents (agentbus.slice, or the holder unit before it) use limits.warn_at of their memory cap or more, or the kernel OOM-killed a process in it since the last pass (agent-resource-limits §3.1). At the cap one process is killed, never the holder (OOMPolicy=continue). Look for a runaway: agentbus agents, then the agent's own process; the person may raise limits.holder_memory_max. Unknown: no cgroup (launchd, the supervised holder), no memory cap on this host.", Order: 35, Handler: "master"},
	{ID: "holder-leftovers", Title: "Holder leftovers", Interval: time.Hour, Deadline: 10 * time.Second, Remediation: "An older holder build that no longer runs still has its unit or binary copy: the gc did not remove it. Run agentbus --project <project> service gc; it never touches a running build.", Order: 35, Person: []Status{Warn, Fail}, Command: "agentbus --project <project> service gc"},
	// The plan's safety net (plan-lifecycle §A5; judgement in planstale.go): plan-drift's successor.
	{ID: "plan-stale", Title: "Stale plan", Interval: 10 * time.Minute, Deadline: 10 * time.Second, Remediation: "The loaded plan has had no open task for plan.stale_after (24h), or a release tag vX.Y.0 closed it that long ago, and no draft of the next plan is recorded. Master asks the drafter (the architect) for the next plan: agentbus plan draft, then the person's yes. A recorded draft silences it. The tags are read from the checkout, never fetched. Never a fail: it wakes master once per episode.", Order: 32, Handler: "master"},
	// Claude Code's login expiry (login-updates spec r9 §3.4; read by the dispatcher's loop, dispatch/loginexpiry.go).
	{ID: "login-expiry", Title: "Login expiry", Interval: 5 * time.Minute, Deadline: 5 * time.Second, Remediation: "Each Claude Code agent's login expiry, read by the dispatcher from one field of its config directory's credentials once an hour. A warning is a login that expires within dispatch.login_expiry_warn (3 days; 0 turns warnings off), a fail one that has expired: run /login in that agent's pane. The person is told once per agent and expiry on their channels, never by this check. Unknown gives the reason no expiry was read (no file, not owned, no field…); nothing else of the file is read.", Order: 37, Handler: "dispatch"},
	// The history archive (project-lifecycle §2.2; judgement in the dispatcher's loop, dispatch/history.go).
	{ID: "history", Title: "History archive", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "The dispatcher archives the project's streams in a directory named by the project's id, which it claims on the broker once. A warn is an attempt that failed, with the reason; it tries again every minute and nothing is lost while the streams keep their entries (cmd about a day). A fail is an hour of it: free the disk, or repair the file the reason names. When the broker's rules refuse the claim, the person runs acl sync: busmon's row on Health, or agentbus acl check then agentbus acl sync --all --expect <digest>. A malformed project id is never replaced: something other than the dispatcher wrote it.", Order: 38, Person: []Status{Fail}, Command: "agentbus health history",
		Reasons: map[string]string{"acl": "agentbus acl check"}, Handler: "dispatch"},
	{ID: "review-queue", Title: "Review queue", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "The team is idle while a review is owed: a subject one reviewer approved and another, who reviewed it before, has not (an open gate is gate-owed's). Master re-challenges the reviewer, or records that one approval is enough. Never a fail: it wakes master, not sentinel.", Order: 26, Handler: "master"},
	{ID: "gate-owed", Title: "Gate owed", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "A 4-eyes gate is open past dispatch.quiet_after (no-silent-wait S2). By its reviewer: an idle one gets a waking directive; one the dispatcher retired as done is started again by auto-pop (its caps and the person's hold apply); one working, retired by master or the person, or whose pane is gone is never nudged. Master is woken one period later (agentbus screen, agentbus pop <role>, or agentbus gate close <role> <ref> --note <why>), the person one more period later; a stuck screen or a client prompt is left to its own rule. Never a fail: it wakes master, not sentinel.", Order: 27, Handler: "master"},
	{ID: "pop-waiting", Title: "Role not running", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "Work has waited 10 minutes or more for a role with no live terminal (undelivered-role R2): a tracked request to any role, or a directive, reply or verdict to a pop role. The detail says which role, how much waits and why, when it is known. Master is woken once at 10 minutes (agentbus pop <role>), the person told once at 30, or at 10 when master is not running. Never a fail: the check starts nothing, auto-pop does.", Order: 43, Handler: "master"},
	{ID: "disk", Title: "Disk space", Interval: 5 * time.Minute, Deadline: 10 * time.Second, Remediation: "Free space on the filesystems agent-bus depends on (the broker's data, home, the Go cache, the repository and its worktrees, the temp dir). Look first: du -sh ~/.cache/go-build ~/.npm ~/.cache/pip shows the biggest known caches. Then, your choice: go clean -cache empties the Go build cache, which rebuilds itself. Sentinel never deletes anything: freeing space is the person's act.", Order: 21, Person: []Status{Warn, Fail}, Command: "du -sh ~/.cache/go-build ~/.npm ~/.cache/pip"},
	// The local-llm peer's endpoint (local-llm-peer step 2; judgement in llmendpoint.go).
	{ID: "llm-endpoint", Title: "Local model endpoint", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "A local-llm peer's endpoint gives no answer, an error, or does not serve its model. Start the server (ollama serve, llama-server ...) or pull the model, or fix [llm.<name>] in config.toml; agentbus peer --check <endpoint> asks it. Sentinel restarts nothing here: the server is the person's.", Order: 22, Person: []Status{Warn, Fail}, Command: "agentbus peer --check <endpoint>"},
	// A pop's end (spec 2026-11-03-pop-auto-retire-design.md §7; judgement in popdone.go).
	{ID: "pop-done", Title: "Finished pops", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "A pop finished its work and the dispatcher told master to end it, long ago: master runs the agentbus retire --forget command it was sent, or says why the pop is kept. Never a fail: it wakes nobody.", Order: 23, Handler: "master"},
	// Backups (spec 2026-11-01-backup-design.md; judgement in backup.go).
	{ID: "backup", Title: "Backups", Interval: 15 * time.Minute, Deadline: 10 * time.Second, Remediation: "No recent archive covers the project, the scheduled backup failed, or backup.after_command failed: the detail says which and names the folder read. Run agentbus backup; for a scheduled failure read ~/.local/state/agentbus/backup-last.json and the dispatch service's log. Sentinel never runs a backup or a restore.", Order: 24, Person: []Status{Warn, Fail}, Command: "agentbus backup"},
	// Notifications (spec 2026-11-03-notifications-design.md; judgement in notifications.go).
	{ID: "notifications", Title: "Notifications", Interval: 5 * time.Minute, Deadline: 5 * time.Second, Remediation: "A notification target is missing, refused or failing, notify.toml is open to others, or a source of the project cannot be read so nothing is sent: the detail names the target or the source, never its URL. A fail: notify-last.json (the host state folder) cannot be read at all, so no pass sends; check that folder's permissions and the disk. A damaged notify-last.json (it does not parse) is Unknown: the next pass keeps it as notify-last.json.bad and starts a fresh record. Check with agentbus notifications status, fix notify.toml yourself, then agentbus notifications test. Sentinel never touches notify.toml.", Order: 25, Person: []Status{Warn, Fail}, Command: "agentbus notifications test"},
	// The merge queue (spec 2026-11-05-merge-queue-design.md; judgement in mergequeue.go).
	{ID: "merge-queue", Title: "Merge queue", Interval: 5 * time.Minute, Deadline: 5 * time.Second, Remediation: "Open PRs on an approved head wait for your merge: agentbus merge-queue lists them with their links. Unknown means the dispatch service could not read the forge or git (the reason is said). Never a fail: it wakes nobody.", Order: 27, Person: []Status{Warn, Fail}, Command: "agentbus merge-queue"},
	// The model catalogue (spec 2026-11-08-model-detection-design.md §3.5; judgement in modelcatalogue.go).
	{ID: "model-catalogue", Title: "Model catalogue", Interval: time.Hour, Deadline: 30 * time.Second, Remediation: "A model roles.toml configures is gone or has a newer one listed (newer?: listed, not stated as a successor), a catalogue is older than models.source_max_age, or a provider's read has failed for more than 2 days. Sentinel proposes each finding to master once, with the line to change and its evidence; master asks the person in For you. Nothing changes roles.toml by itself. agentbus models check judges every profile.", Order: 29, Handler: "sentinel"},
	// Broker persistence (herdr exit spec 2026-11-10 §4.7: {p}:resume must survive a reboot; judgement in evaluate.go).
	{ID: "broker-persistence", Title: "Broker persistence", Interval: time.Hour, Deadline: 5 * time.Second, Remediation: "The broker keeps nothing across a restart: neither AOF (appendonly) nor RDB snapshots (save) are on, so a reboot loses every project's state, the resume records ({p}:resume) included, and agents start fresh. Or AOF is on with appendfsync no, so the system decides when the log reaches the disk and a crash may lose recent writes. The shipped docker-compose.yml states appendonly yes, appendfsync everysec and the save schedule in the broker's config, on a named volume: the person restarts the broker from it. On a broker of their own, turn AOF on with fsync every second (CONFIG SET appendonly yes, CONFIG SET appendfsync everysec, then CONFIG REWRITE). Unknown, never a warning, when the broker refuses CONFIG.", Order: 30, Person: []Status{Warn, Fail}, Command: "docker compose up -d redis"},
	// The native broker (spec 2026-12-23-native-broker-design.md §3.1; judgement in nativebroker.go).
	{ID: "service-build", Title: "Service build", Interval: time.Minute, Deadline: 10 * time.Second, Remediation: "The dispatch or missions service of this project runs another build than the installed agentbus (undelivered-role R3). The updater restarts it once the project is quiet and the broker has the installed build's rules; the detail says why it has not, and the restart by hand. Master is woken once an hour after the install. No updater runs under services.manager = none: restart it by hand. Never a fail, and sentinel restarts nothing for it.", Order: 45, Handler: "master"},
	{ID: "native-broker", Title: "Native broker", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "A fail: projects of this machine are on the native broker and it does not answer, so nothing of theirs is read or written. agentbus broker status says what its service does; agentbus broker start starts it. A warn: it runs an older release than this agentbus; agentbus broker restart, which no agent notices. Not used on this machine: every project is on Redis.", Order: 43, Person: []Status{Warn, Fail}, Command: "agentbus broker restart"},
	{ID: "native-files", Title: "Native project files", Interval: time.Hour, Deadline: 60 * time.Second, Remediation: "The files of the projects on the native broker, one <data home>/agentbus/broker/<project>.db each, read whole. A fail: a file does not open, or SQLite finds it damaged. The detail says why. Not permitted, or read-only: give the file and its directory back to this account. Written by a newer agentbus: update this one and restart the broker. Damaged: make no change in it, and restore the project from a backup. A warn: a project takes more than 256 MiB; the detail names its largest records. Tasks stay until agentbus board drop, and audit.retention and bus.verdict_max bound their journals. The file a restore replaced goes by itself after 14 days. Nothing is refused for size.", Order: 44, Person: []Status{Warn, Fail}, Command: "agentbus broker status"},
	// Self-repair (spec 2026-11-09-self-repair-watcher-design.md 5; judgement in selfrepair.Health).
	{ID: "self-repair", Title: "Self-repair", Interval: time.Minute, Deadline: 5 * time.Second, Remediation: "The self-repair watcher's view of the template's agents, read by the dispatch service. Shadow mode (development mode only) acts on nothing: a warning names the agent it would relaunch and why, and the ledger (agentbus swaps) keeps a would-relaunch line per death. A warning also says relaunches are held (the holder not answering, a provider unreachable or held) or a terminal does not settle. In on mode (the default) the dispatch service starts a dead agent anew on the holder, resumed, master first, and tells master; a fail is a relaunch that failed its proof (no retry for that death) or a crash loop (nothing more until agentbus self-repair reset <agent>), both escalated to master and rung on the desktop; sentinel only annotates it and tells master, never retries.", Order: 31, Handler: "master"},
}

func Definitions() []Definition {
	out := append([]Definition(nil), Catalogue...)
	sort.Slice(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}

// Retired are the checks removed from the catalogue, each with what
// replaced it: agentbus health names one once, for one release, so a script
// or a habit that asks for it learns why it is gone (plan-lifecycle §A5).
var Retired = map[string]string{"plan-drift": "plan-stale"}

// RetiredLine is the line that names a retired check, "" for any other id.
func RetiredLine(id string) string {
	if by, ok := Retired[id]; ok {
		return id + ": replaced by " + by
	}
	return ""
}

func ByID(id string) (Definition, bool) {
	for _, d := range Catalogue {
		if d.ID == id {
			return d, true
		}
	}
	return Definition{}, false
}

// Record is one measured check result. Timestamps are Unix milliseconds from
// Redis TIME; Detail must contain only bounded, non-secret facts.
type Record struct {
	ID          string `json:"id"`
	Status      Status `json:"status"`
	Detail      string `json:"detail,omitempty"`
	ObservedAt  int64  `json:"observed_at"`
	Since       int64  `json:"since"`
	Fingerprint string `json:"fingerprint"`
	Reason      string `json:"reason,omitempty"` // the evaluator's Outcome.Reason, one of the check's Reasons
}

type Transition struct {
	ID          string `json:"id"`
	Previous    Status `json:"previous,omitempty"`
	Status      Status `json:"status"`
	Target      string `json:"target,omitempty"`
	At          int64  `json:"at"`
	Fingerprint string `json:"fingerprint"`
	StreamID    string `json:"stream_id,omitempty"`
}

type Note struct {
	ID     string `json:"id"`
	Author string `json:"author"`
	At     int64  `json:"at"`
	Text   string `json:"text"`
}

// sensitiveText: a credential-looking name followed by a value (as a word, or
// glued to a prefix as in REDIS_PASSWORD or PGPASSWORD, or an env-style name
// ending in _KEY, _PASS or _PWD),
// any URL scheme with userinfo, a private key block, the known token prefixes.
var sensitiveText = regexp.MustCompile(`(?i)(\b[a-z0-9_]*(?:password|passwd|token|secret|api[_-]?key|authorization)\b["']?\s*[:=]\s*\S+|\b[a-z0-9]+(?:_[a-z0-9]+)*_(?:key|pass|pwd)\b["']?\s*[:=]\s*\S+|-----BEGIN [A-Z ]*PRIVATE KEY-----|\b[a-z][a-z0-9+.-]*://[^/\s:@]*:[^/\s@]+@|\b(?:sk-ant-|gh[pousr]_|github_pat_|xox[baprs]-)[A-Za-z0-9_-]{12,})`)

// authScheme finds Bearer or Basic with a candidate token after it; the token
// counts only if it reads as one (bearerToken), so prose passes.
var authScheme = regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+([A-Za-z0-9._~+/=-]{8,})`)

// bearerToken: 16 characters or more, or a digit or one of ._~+= in it.
// "Basic authentication" and "basic end-to-end" (letters joined by - or /)
// are prose; "dXNlcjpwYXNzd29yZA==" is a credential.
func bearerToken(tok string) bool {
	return len(tok) >= 16 || strings.ContainsAny(tok, "0123456789._~+=")
}

// Sensitive reports whether s carries a common credential shape. Best effort:
// a secret in a shape not listed passes.
func Sensitive(s string) bool {
	if sensitiveText.MatchString(s) {
		return true
	}
	for _, m := range authScheme.FindAllStringSubmatch(s, -1) {
		if bearerToken(m[1]) {
			return true
		}
	}
	return false
}

// Redacted replaces a whole field that Redact judges sensitive.
const Redacted = "[redacted]"

// Redact returns s unchanged, or Redacted on any credential shape: the whole
// field, never the matched span, which would leave the rest of the secret.
func Redact(s string) string {
	if Sensitive(s) {
		return Redacted
	}
	return s
}

// SafeText rejects control characters, oversized text and common credential
// shapes before details or notes are persisted or displayed. Callers should
// prefer fixed diagnostic phrases and never pass command output or file data.
func SafeText(s string) bool {
	runes := []rune(s)
	if len(runes) > 600 || Sensitive(s) {
		return false
	}
	for _, r := range runes {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return false
		}
	}
	return true
}

// EffectiveStatus maps absent or stale measurements to unknown. A measurement
// is stale after two check intervals.
func EffectiveStatus(r Record, nowMS int64, interval time.Duration) Status {
	if r.ID == "" || r.ObservedAt <= 0 || interval <= 0 || nowMS-r.ObservedAt >= interval.Milliseconds()*2 {
		return Unknown
	}
	switch r.Status {
	case OK, Warn, Fail, Unknown:
		return r.Status
	default:
		return Unknown
	}
}
