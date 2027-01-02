package bus

import (
	"cmp"
	"context"
	"sync"

	"fmt"
	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/config"
	"slices"
	"sort"
	"strings"
)

// The broker's ACL users (broker-hardening spec, step 4): who connects with
// which user, what commands and which keys it may write. Not enabled yet:
// TestACLInventory checks every command the suite's production callers send
// against these rules (the writer inventory, step 4's first PR), and the
// table is corrected from that result before any user exists on a broker.

// The ACL users, one per role.
const (
	ACLAdmin      = "admin"      // ./setup.sh, backup and restore, run by the person
	ACLMaster     = "master"     // the agent whose identity is master
	ACLDispatcher = "dispatcher" // the services: dispatcher, conductor, holder
	ACLAgent      = "agent"      // every other agent's CLI
	ACLBusmon     = "busmon"     // busmon and the person's own CLI outside agents
	ACLPing       = "ping"       // the compose healthcheck
	ACLObserver   = "observer"   // an observer role's session (observer-role): reads only
	ACLConcierge  = "concierge"  // the concierge (concierge §5.2): every project read, its own project written
)

// ACLRoles is every user, in the spec's order.
var ACLRoles = []string{ACLAdmin, ACLMaster, ACLDispatcher, ACLAgent, ACLBusmon, ACLPing, ACLObserver, ACLConcierge}

// aclMasterOnly are the kinds only master writes (spec §5 Q4, the person's
// answer: as proposed).
var aclMasterOnly = map[string]bool{
	"pilot": true, "plan": true, "plan:facts": true, "plan:ignore": true, "plan:next": true, "mergequeue:dropped": true,
	"merge:used": true, // merge-ready §6: written only by agentbus merge approved, master's verb
	// the retros' rejected list: master's route and unreject write it (security on retro-yes-parser)
	"retros:rejected": true,
	// busmon-future §6.2: master's open promotion, the only source of what
	// the person's promotion dialog shows and binds ({p}:asks is agent-writable)
	"promote:open": true,
	// promote-noperm: the asks whose promotion yes was used, so master
	// consumes a yes without deleting the person's proof
	"promote:used": true,
}

// aclPersonOnly are the kinds only busmon (the person) and admin write: no
// agent, master, the services or the concierge (merge-ready §6,
// reviewer-codex r1): the proof of the person's yes to merge, and to
// updater's drain ask (quiet-update-drain, security F1); the
// person stream, the rejected proposals and the pinned entries (concierge
// §5.3, the spec's aclBusmonOnly), so no agent appends to the person's words.
var aclPersonOnly = map[string]bool{"mergeyes:*": true, "mergequeue:said": true, "mergequeue:asked": true, "drainyes:*": true, "installyes:*": true, "retroyes:*": true, "person": true, "rejected": true, "person:pinned": true,
	// auto-pop §5.2: the person's hold on a pop role, read in the fenced begin
	"pophold":      true,
	"promoteyes:*": true, // busmon-future §6.2: the proof of the person's typed promotion yes
	"modelyes:*":   true, // model-follow §7: the person's typed yes to a new generation or codename
	"guardyes:*":   true, // claude-bp §2.2: the person's typed guardrail word for one merge yes
	"restored":     true, // project-lifecycle §2.5: where a restored project's streams ended; a restore, admin's, writes it
}

// PersonOnly is whether k, a record of a project, is the person's alone to write
// (aclPersonOnly): the native broker asks it, as Redis asks its ACL.
func PersonOnly(k broker.Key) bool {
	kind, _, tail := strings.Cut(string(k), ":")
	return aclPersonOnly[string(k)] || tail && aclPersonOnly[kind+":*"]
}

// AgentsOf are the agents registered in the project that k reaches.
func AgentsOf(ctx context.Context, k broker.Broker) (map[string]AgentSnapshot, error) {
	raw, err := allOf(ctx, k, agentsKey)
	return agentsOf(raw), err
}

// aclDispatcherOnly are the leases and records the services' fenced scripts
// own; master writes missionops too (ACLRules).
var aclDispatcherOnly = map[string]bool{
	"dispatch": true, "conductor": true, "ci": true, "conflicts": true, "mergequeue": true, "mergequeue:due": true,
	"missionops": true, "missionops:results": true, "run": true, "reboot": true,
	"plan:unplanned": true, // plan-lifecycle §A3: the merge-queue pass writes it
	"autopop":        true, // auto-pop §4, §7: the budget, failure streak, last end and decisions
	"tokens:q15":     true, // usage overview PR1: the tokens pass's 15-minute buckets, no agent writes them
	"archive-id":     true, // the archive's id a dispatcher before project-lifecycle writes
	"project-id":     true, // project-lifecycle §2.6: the project's identity, claimed once under the lease
	"project-copy":   true, // project-admin §2.3: which putting of the project on a broker this is
	"cihist":         true, // claude-bp §6: the CI pass writes the history under the lease
	"mining":         true, // claude-bp §6: the mining window, the health loop's fenced wake
	// reviewer-acl-user §2: the relay answers in a reviewer's result hash and
	// fills its inbox, so no agent forges either
	"outbox:*:result": true, "inbox:*": true,
}

// aclReviewerOnly are the kinds a reviewer user writes and the dispatcher's
// relay reads and acks: no agent, master or concierge writes them, or the
// relay would stamp an agent's entry with the reviewer's name
// (reviewer-acl-user §2). busmon and admin keep ~*.
var aclReviewerOnly = map[string]bool{"outbox:*": true}

// ACLRules is role's ACL SETUSER rules, without its password: its commands,
// then its keys. Writable kinds come from keyKinds, so a new kind is
// writable by every data role until it is listed as master- or
// dispatcher-only.
func ACLRules(role string) []string {
	data := []string{"+@all", "-@dangerous"}
	switch role {
	case ACLAdmin:
		return []string{"+@all", "-flushall", "-flushdb", "-shutdown", "-debug", "-module", "~*"}
	case ACLMaster:
		// missionops too: master queues the conductor's operations (ACL answer
		// d); the dispatcher's conductor reads and trims them. plan:unplanned
		// too: master's sort is recorded on the item (plan-lifecycle §A3, Q4).
		// mergequeue:due too: master's agentbus deliver marks the merge queue
		// due (merge-popup-setting); an agent's user still may not (#1118)
		return append(append(data, "+info", "%R~*"), aclWrites(aclExcept(aclDispatcherOnly, "missionops", "plan:unplanned", "mergequeue:due"), aclPersonOnly, aclReviewerOnly)...)
	case ACLDispatcher:
		// mergequeue:dropped too: the merge queue's pass prunes a drop past
		// MergeDropKeep (the inventory: internal/dispatchsvc mergeQueueChore.pass)
		return append(append(data, "+info", "+config|get", "+memory|usage", "%R~*"), aclWrites(aclExcept(aclMasterOnly, "mergequeue:dropped"), aclPersonOnly)...)
	case ACLAgent:
		return append(append(data, "%R~*"), aclWrites(aclMasterOnly, aclDispatcherOnly, aclPersonOnly, aclReviewerOnly)...)
	case ACLBusmon:
		return append(data, "+info", "+config|get", "+memory|usage", "~*")
	case ACLPing:
		return []string{"-@all", "+ping"}
	case ACLConcierge:
		// concierge §5.2: every key read (the observer's %R~*), writes only
		// to its host project's kinds, never another project's cmd stream,
		// board or lease, nor the person's kinds there.
		return append(append(data, "%R~*"), aclProjectWrites(ConciergeProject, aclMasterOnly, aclDispatcherOnly, aclPersonOnly, aclReviewerOnly)...)
	case ACLObserver:
		// observer-role (the person, 2026-11-25): every key read, nothing
		// written, no script; -@dangerous after the grants takes KEYS and the
		// connection's admin subcommands back; TIME (not in @read) for the
		// reads that date what they read: board, request, health (foureyes).
		return []string{"-@all", "+@read", "+@connection", "-@dangerous", "+time", "%R~*"}
	}
	return nil
}

// aclWrites is a read-write pattern for every kind none of except lists,
// any project: "~*:board", "~*:gate:*". Not "%W~": Redis wants one pattern
// to grant every flag a key needs, and a script's keys need read and write,
// so "%R~*" beside "%W~*:board" would refuse every fenced script.
func aclWrites(except ...map[string]bool) []string {
	var out []string
	for kind := range keyKinds {
		skip := false
		for _, e := range except {
			skip = skip || e[kind]
		}
		if !skip {
			out = append(out, "~*:"+kind)
		}
	}
	sort.Strings(out)
	return out
}

// aclProjectWrites is aclWrites for one project's keys only:
// "~concierge:board", "~concierge:gate:*".
func aclProjectWrites(project string, except ...map[string]bool) []string {
	out := aclWrites(except...)
	for i, p := range out {
		out[i] = "~" + project + ":" + strings.TrimPrefix(p, "~*:")
	}
	return out
}

// aclVerbs are the agent CLI's functions whose user is not the caller's
// identity, each from its own guard or doc: the dispatcher's own steps the
// CLI holds, the person's verbs (refused in an agent's environment, so the
// person's CLI: busmon), backup and restore (admin), and the deliverers'.
var aclVerbs = map[string][]string{
	"cmd/agentbus.parkStop":     {ACLDispatcher}, // the dispatcher's stop of a parking agent: only its config calls it
	"cmd/agentbus.popEnd":       {ACLDispatcher}, // the dispatcher's own end of a done pop: only withPopEnd's dispatch config calls it
	"cmd/agentbus.serviceRun":   {ACLDispatcher}, // the services' runner
	"cmd/agentbus.runDispatch":  {ACLDispatcher},
	"cmd/agentbus.runBackup":    {ACLAdmin},  // refuses an agent's environment (backupcmd.go); list writes nothing
	"cmd/agentbus.runRestore":   {ACLAdmin},  // refuses an agent's environment (restorecmd.go)
	"cmd/agentbus.planPriority": {ACLBusmon}, // refuseAgentForPriority
	"cmd/agentbus.planWrite":    {ACLMaster}, // refusePlanWrite: master's and the person's (answer b)
	"cmd/agentbus.runRun":       {ACLBusmon}, // run reset, its one write, refuses an agent
	"cmd/agentbus.runCI":        {ACLBusmon}, // ci reset, its one write, refuses an agent
	"cmd/agentbus.retroRoute":   {ACLMaster}, // runRetroPlus: master's act, any other caller is refused
	"cmd/agentbus.runMergeDrop": {ACLMaster}, // deliverRoleCheck: the deliverers (master; docs is question e)
	"cmd/agentbus.runMerge":     {ACLMaster}, // merge approved: refused to any caller but master (mergecmd.go)
	"cmd/agentbus.runPromote":   {ACLMaster}, // promote propose|approved: refused to any caller but master (promotecmd.go)
}

// aclExcept is set without kinds.
func aclExcept(set map[string]bool, kinds ...string) map[string]bool {
	out := map[string]bool{}
	for k, v := range set {
		out[k] = v && !slices.Contains(kinds, k)
	}
	return out
}

// ACLRoleOf is the users a recorded caller connects as (spec step 4,
// "Choosing the user"), from its chain of frames, innermost first; nil when
// nothing decides (a library called only from its own tests):
//  1. a process's own package anywhere in the chain, in this order: the
//     services (internal/dispatchsvc, whose backup chore runs backup/ as
//     dispatcher), busmon, setup, and backup/ with no CLI frame (the
//     CLI's backup and restore are its verbs, below);
//  2. the outermost agent CLI function aclVerbs names;
//  3. the service packages (dispatch, mission, holder) with no CLI frame
//     outside them: their own tests stand for the service;
//  4. the agent CLI: agent, and master too when it ran as master.
func ACLRoleOf(chain []string, identity string) []string {
	in := map[string]bool{}
	for _, f := range chain {
		in[pkgOf(f)] = true
	}
	switch { // the process first: the dispatcher's own backup chore connects as dispatcher
	case in["internal/dispatchsvc"]:
		return []string{ACLDispatcher}
	case in["cmd/busmon"]:
		return []string{ACLBusmon}
	case in["setup"], in["backup"] && !in["cmd/agentbus"]:
		return []string{ACLAdmin}
	}
	cli := in["cmd/agentbus"]
	for i := len(chain) - 1; i >= 0; i-- {
		if roles, ok := aclVerbFor(chain[i]); ok {
			return roles
		}
	}
	if cli {
		if identity == ACLMaster {
			return []string{ACLAgent, ACLMaster}
		}
		return []string{ACLAgent}
	}
	for _, f := range chain {
		switch pkgOf(f) {
		case "dispatch", "mission", "holder":
			return []string{ACLDispatcher}
		}
	}
	return nil
}

// aclVerbFor is frame's entry in aclVerbs, a method value's
// ("cmd/agentbus.restoreBroker.Restore") by its function.
func aclVerbFor(frame string) ([]string, bool) {
	for name, roles := range aclVerbs {
		if frame == name || strings.HasPrefix(frame, name+".") {
			return roles, true
		}
	}
	return nil, false
}

// pkgOf is a frame's package: "dispatch" of "dispatch.(*loop).put",
// "cmd/agentbus" of "cmd/agentbus.main".
func pkgOf(frame string) string {
	slash := strings.LastIndex(frame, "/")
	if dot := strings.Index(frame[slash+1:], "."); dot >= 0 {
		return frame[:slash+1+dot]
	}
	return frame
}

// ACLEntry is how a process came to the broker (step 4b): it, with the
// process's identity and ancestry, fixes the user it logs in as.
type ACLEntry int

const (
	ACLEntryCLI     ACLEntry = iota // agentbus, any command but the ones below
	ACLEntryService                 // agentbus service run, the holder service
	ACLEntryBusmon                  // busmon
	ACLEntryAdmin                   // ./setup.sh, agentbus backup and restore
)

// ACLUserFor is the user a process logs in as once broker.acl is on (spec
// step 4b): the services as dispatcher when neither an identity nor a
// registered agent among their ancestors says otherwise (else the CLI's
// rule); setup, backup and restore as admin,
// from a person's shell only (refused when identity is set or ancestor, the
// registered agent among the process's ancestors, is not ""); busmon and the
// CLI by identity, after the process-tree check: a process under a
// registered agent other than master is agent whatever it claims, master's
// own tree and master's identity are master, the person's shell is busmon.
func ACLUserFor(entry ACLEntry, identity, ancestor string) (string, error) {
	switch entry {
	case ACLEntryService:
		// The service manager's launch has no registered agent among its
		// ancestors and no identity (the services' env file drops
		// AGENT_BUS_AGENT, service/env.go): only it is dispatcher. Any other is
		// whoever the CLI's rule names: an agent running service run by hand,
		// or its child that outlived it with its identity (reviewer-codex).
		if identity == "" && ancestor == "" {
			return ACLDispatcher, nil
		}
	case ACLEntryAdmin:
		if identity != "" || ancestor != "" {
			return "", fmt.Errorf("the admin user is the person's: not from an agent (%s)", cmp.Or(identity, ancestor))
		}
		return ACLAdmin, nil
	}
	switch {
	case ancestor != "" && ancestor != ACLMaster: // under another agent: never more than agent
		return ACLAgent, nil
	case identity == ACLMaster || ancestor == ACLMaster && identity == "":
		return ACLMaster, nil
	case identity != "":
		return ACLAgent, nil
	}
	return ACLBusmon, nil
}

// connectEntry is the process's entry for Connect's user (SetConnectEntry):
// the CLI's, with no ancestry check, until main says otherwise.
var connectEntry struct {
	sync.Mutex
	entry     ACLEntry
	ancestor  func(context.Context) (string, error)
	observer  func(string) bool // the launcher's manifest's observers (SetObservers); nil none known
	deliverer func(string) bool // its roles with delivers = true (SetDeliverers); nil none known
	project   string            // the process's project (SetConnectProject): a reviewer user's name needs it
}

// SetDeliverers is main's statement of which roles its manifest lets
// deliver (delivers = true): such a role is never a reviewer
// (reviewer-acl-user §4).
func SetDeliverers(isDeliverer func(role string) bool) {
	connectEntry.Lock()
	defer connectEntry.Unlock()
	connectEntry.deliverer = isDeliverer
}

// SetConnectProject is main's statement of the project this process works
// in: a reviewer's user is rev:<project>:<role>.
func SetConnectProject(project string) {
	connectEntry.Lock()
	defer connectEntry.Unlock()
	connectEntry.project = project
}

// Reviewers is broker.reviewers as Connect reads it (reviewer-acl-user §4),
// and the roles it drops, each with why: master, the concierge, an observer
// and a role that delivers are never reviewers.
func Reviewers(getenv func(string) string, isObserver, isDeliverer func(string) bool) (map[string]bool, []string) {
	var names []string
	for _, r := range strings.Split(config.Machine(getenv).String("broker.reviewers"), ",") {
		if r = strings.TrimSpace(r); r != "" {
			names = append(names, r)
		}
	}
	return reviewersFrom(names, isObserver, isDeliverer)
}

func reviewersFrom(names []string, isObserver, isDeliverer func(string) bool) (map[string]bool, []string) {
	keep := map[string]bool{}
	var dropped []string
	for _, r := range names {
		switch {
		case r == ACLMaster, r == ConciergeAgent:
			dropped = append(dropped, r+" (never a reviewer)")
		case isObserver != nil && isObserver(r):
			dropped = append(dropped, r+" (an observer)")
		case isDeliverer != nil && isDeliverer(r):
			dropped = append(dropped, r+" (it delivers)")
		default:
			keep[r] = true
		}
	}
	return keep, dropped
}

// SetObservers is main's statement of which identities its manifest
// declares observers (rolecfg, kind = "observer"): such an identity connects
// as the observer user (observer-role). bus cannot read the manifest itself.
func SetObservers(isObserver func(identity string) bool) {
	connectEntry.Lock()
	defer connectEntry.Unlock()
	connectEntry.observer = isObserver
}

// aclUserOf is aclUserIn with no reviewer named.
func aclUserOf(entry ACLEntry, identity, ancestor string, isObserver func(string) bool) (string, error) {
	return aclUserIn(entry, identity, ancestor, "", isObserver, nil)
}

// aclUserIn is ACLUserFor narrowed to the least rights the process may
// have: an identity isObserver names, or a process under a registered
// observer whatever identity it claims (reviewer-codex), logs in as
// observer; else a process under a registered reviewer whatever it claims,
// as that reviewer's user in project (reviewer-acl-user §4; refused with no
// project), and a reviewer identity with no registered ancestor as the
// project's anonymous reviewer, rev:<p>:- (reads only: a claimed name proves
// nothing, security on reviewer-acl-cli 3a); else under the concierge, the
// concierge's. The admin entry stays refused to any of them.
func aclUserIn(entry ACLEntry, identity, ancestor, project string, isObserver func(string) bool, reviewers map[string]bool) (string, error) {
	user, err := ACLUserFor(entry, identity, ancestor)
	if err != nil {
		return user, err
	}
	// An observer's tree first: read-only whatever it claims, the concierge's
	// identity included (the least rights; reviewer-codex on concierge-1a).
	if isObserver != nil && (identity != "" && isObserver(identity) || ancestor != "" && isObserver(ancestor)) {
		return ACLObserver, nil
	}
	// A reviewer's tree, proven by the ancestry alone: a reviewer user is not
	// a subset of agent's (it writes the reviewer's outbox, which the relay
	// stamps with the reviewer's name), so another agent claiming it keeps
	// its own user (security on reviewer-acl-build, (c)), and a claim with no
	// registered ancestor reads only (security on reviewer-acl-cli 3a: an
	// agent of another project, whose ancestry a reviewer's read cannot
	// see, would otherwise write as the reviewer).
	role := reviewerRole(reviewers, ancestor)
	if role == "" && ancestor == "" && reviewerRole(reviewers, identity) != "" {
		role = ReviewerAnonymous
	}
	if role != "" {
		if !ValidName(project) {
			return "", fmt.Errorf("%s is a reviewer: its broker user needs the project (--project)", role)
		}
		return ReviewerUser(project, role), nil
	}
	// Anything under the registered concierge, whatever it claims: its own
	// user, every project read, its project alone written (concierge §5.2).
	// Proven by the ancestry, never by AGENT_BUS_AGENT alone, which the caller
	// sets (the person and master, quoting reviewer-codex, on b896511b).
	if ancestor == ConciergeAgent {
		return ACLConcierge, nil
	}
	return user, nil
}

// reviewerRole is name when reviewers names it, else "".
func reviewerRole(reviewers map[string]bool, name string) string {
	if name != "" && reviewers[name] {
		return name
	}
	return ""
}

// SetConnectEntry is main's statement of how this process came to the
// broker (step 4b): Connect then logs in, while broker.acl is on, as the user
// ACLUserFor names from entry, AGENT_BUS_AGENT and ancestor, the registered
// agent among the process's ancestors ("" none, or no ancestry on this host;
// an error: unknown). nil ancestor: none known.
func SetConnectEntry(entry ACLEntry, ancestor func(context.Context) (string, error)) {
	connectEntry.Lock()
	defer connectEntry.Unlock()
	connectEntry.entry, connectEntry.ancestor = entry, ancestor
}

// resolvingAncestry marks the context of the ancestry's own Connect
// (agentcaller.Ancestor reads the agents through Connect): connectUser then
// answers agent, which reads every key, instead of asking for the ancestry
// again.
type resolvingAncestry struct{}

// connectUser is the user Connect logs in as: "" while broker.acl is off.
// An ancestry that cannot be read refuses the admin entry, and otherwise
// gives the least rights the identity claims: a declared observer reads, the
// concierge's identity gets its user, anyone else (the CLI, busmon) agent.
func connectUser(ctx context.Context, getenv func(string) string) (string, error) {
	if config.Machine(getenv).String("broker.acl") != "on" {
		return "", nil
	}
	connectEntry.Lock()
	entry, ancestorOf, isObserver, isDeliverer, project := connectEntry.entry, connectEntry.ancestor, connectEntry.observer, connectEntry.deliverer, connectEntry.project
	connectEntry.Unlock()
	reviewers, _ := Reviewers(getenv, isObserver, isDeliverer)
	id := getenv("AGENT_BUS_AGENT")
	reviewerUser := func(role string) (string, error) {
		if !ValidName(project) {
			return "", fmt.Errorf("broker.reviewers names reviewers: this process's broker user needs the project (--project)")
		}
		return ReviewerUser(project, role), nil
	}
	if ctx.Value(resolvingAncestry{}) != nil {
		if id != "" && isObserver != nil && isObserver(id) {
			return ACLObserver, nil // an observer's ancestry read reads only, like the rest of it
		}
		if reviewers[id] { // a reviewer's ancestry read: its own user, never agent (reviewer-acl-user §4)
			return reviewerUser(id)
		}
		return ACLAgent, nil // the ancestry's own read of the agents: never asks again; AGENT_BUS_AGENT names no concierge

	}
	ancestor := ""
	if ancestorOf != nil {
		a, err := ancestorOf(context.WithValue(ctx, resolvingAncestry{}, true))
		switch {
		case err != nil && entry == ACLEntryAdmin:
			return "", fmt.Errorf("the admin user is the person's: cannot check this process's ancestry: %w", err)
		case err != nil && len(reviewers) > 0: // fails closed: the project's anonymous reviewer, reads only (reviewer-acl-user §4)
			return reviewerUser(ReviewerAnonymous)
		case err != nil: // unknown ancestry: the least rights the identity claims, never agent's over them (security on concierge-1a)
			switch {
			case id != "" && isObserver != nil && isObserver(id):
				return ACLObserver, nil
			case id == ConciergeAgent: // its user is a subset of agent's: the env's word only narrows
				return ACLConcierge, nil
			}
			return ACLAgent, nil
		}
		// "<project>/<agent>" (AncestorIn): a reviewer registered in another
		// project proves nothing here, and gets this project's anonymous
		// reviewer (reads only); a bare name is the agent's, as before.
		if ap, name, ok := strings.Cut(a, "/"); ok {
			if reviewers[name] && ap != project {
				if _, err := ACLUserFor(entry, id, name); err != nil {
					return "", err // the admin entry's refusal first (foureyes on 3a r2)
				}
				return reviewerUser(ReviewerAnonymous)
			}
			a = name
		}
		ancestor = a
	}
	return aclUserIn(entry, id, ancestor, project, isObserver, reviewers)
}
