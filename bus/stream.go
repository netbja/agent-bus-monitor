// Streams transport for the Agent Bus. A Bus value is bound to one project, so
// every key is namespaced {project}:{kind} and projects sharing a broker never
// collide. This file coexists with the legacy pub/sub helpers in bus.go during
// the migration; the binaries are switched over (and the old API removed) in
// later phases.
package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/redisbroker"
	"github.com/redis/go-redis/v9"
)

const streamMaxLen = redisbroker.ActivityEntries

// cmd entry types carried in the {project}:cmd stream "type" field.
const (
	CmdDirective = "directive" // from the coordinator; gated by the pilot lease
	CmdChallenge = "challenge" // from a peer; opens a 4-eyes gate on the target
	CmdReply     = "reply"     // response to a challenge, correlated by ref
	CmdVerdict   = "verdict"   // closes a challenge, correlated by ref

	CmdEscalation = "escalation" // dispatcher: an addressed message went unread too long
	CmdBlocked    = "blocked"    // request block: tells the requester its request is blocked
	CmdComplete   = "complete"   // conductor: every mission of a change revision is integrated (v0.10.1)
	// CmdResolved: dispatcher, wake=no: the escalation named by ref is over
	// (stale-queue-drain §2); field agent names the agent it was about.
	CmdResolved = "resolved"
)

var validCmdTypes = map[string]bool{
	CmdDirective: true, CmdChallenge: true, CmdReply: true, CmdVerdict: true,
	CmdEscalation: true, CmdBlocked: true, CmdComplete: true, CmdAsk: true,
	// CmdResolved is not here: only FencedResolvedOnce and the dispatcher's
	// fenced forget write one (reviewer-codex, stale-queue-drain step 1).
}

// nameRE bounds project slugs and agent names: lowercase, starts with a letter,
// 1–32 chars of [a-z0-9_-]. Replaces the old hardcoded ValidAgents allowlist.
var nameRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// ValidName reports whether s is an acceptable project or agent identifier.
func ValidName(s string) bool { return nameRE.MatchString(s) }

// The entire channel convention: stream key is {project}:{kind}.
func StreamKey(project, kind string) string { return project + ":" + kind }
func PilotKey(project string) string        { return project + ":pilot" }
func GateKey(project, agent string) string  { return project + ":gate:" + agent }
func ArmedKey(project, agent string) string { return project + ":armed:" + agent }
func armedKey(agent string) broker.Key      { return broker.Key("armed:" + agent) }

// AgentsKey is the per-project hash of current agent state ({agent} → JSON
// AgentSnapshot), written by Status and read by `agentbus agents`.
func AgentsKey(project string) string { return project + ":agents" }

// VerdictsKey is the per-project append-only ledger of 4-eyes verdicts
// ({project}:verdicts). Unlike the activity streams it is capped at
// verdictMaxLen() (default 10000) because it is the money-path audit trail.
func VerdictsKey(project string) string { return project + ":verdicts" }

// AgentSnapshot is the cached current state of one agent.
type AgentSnapshot struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	TS      int64  `json:"ts"` // ms since epoch, from the status entry's stream id
	// Auto is AutoTurn when the state was flipped by the client's turn hooks
	// (TurnState), "" when the agent declared it.
	Auto string `json:"auto,omitempty"`
	// DeclTS is the last declaration's time while a flip holds the state (TS
	// is then the flip's): readers of what the agent wrote use DeclaredTS.
	DeclTS  int64  `json:"decl_ts,omitempty"`
	Pane    string `json:"pane,omitempty"`    // AGENTBUS_TERM_ID when the agent runs in a holder terminal
	Session string `json:"session,omitempty"` // CLAUDE_CODE_SESSION_ID: locates the agent's transcript
	// Process identity (§5.2): the agent's foreground pid in its pane and that
	// pid's start time (field 22 of /proc/<pid>/stat), so a recycled pane or a
	// restarted agent is never mistaken for this one. PID 0 = unverified.
	PID      int    `json:"pid,omitempty"`
	PIDStart uint64 `json:"pid_start,omitempty"`
	// BootID is the boot id of the host the proved pid runs on
	// (/proc/sys/kernel/random/boot_id, first-run-trust): pid and start time
	// are ticks since a kernel's boot, so only with it does a reader on
	// another host know the process is not one of its own. It moves with the
	// pid, on a proof only (mergeSnapshot): a proof for the same process from
	// a caller that cannot read it keeps it; empty when unknown.
	BootID   string `json:"boot_id,omitempty"`
	Terminal string `json:"terminal,omitempty"` // the terminal id, display only
	// IdentTS (ms, Redis time) is when the identity was last proved: by a
	// verified status (its stream id) or a bind. Only a newer proof replaces it.
	IdentTS int64 `json:"ident_ts,omitempty"`
	// IdentSession (context-alert) is the session recorded with the last
	// proof: set only when the identity is proved (a status with a pid, or a
	// bind), so an unverified status naming another session never moves it;
	// ProveSession moves it alone for the same process (after /clear), and a
	// status of the same process only fills an empty one.
	// The dispatcher reads the context fill of this session only.
	IdentSession string `json:"ident_session,omitempty"`
	// IdentSessionAt is the stamp of the SessionStart hook whose proof set
	// IdentSession (Unix ns, the hook's clock, lifecycle-1): a later proof
	// writes only with a newer one, so two /clears' provers landing in
	// reverse order leave the newer session. A new process resets it.
	IdentSessionAt int64 `json:"ident_session_at,omitempty"`
	// Client and Provider (v0.13) come from the launcher's AGENT_BUS_CLIENT /
	// AGENT_BUS_PROVIDER: which AI runs the agent, and whose quota it draws on.
	Client   string `json:"client,omitempty"`
	Provider string `json:"provider,omitempty"`
	// Model (v0.15.1) is the launcher's AGENT_BUS_MODEL: the model the running
	// process was started with. It belongs to the identity: only a verified
	// proof (bind, a verified newer status) sets or clears it.
	Model string `json:"model,omitempty"`
	// ClientFP is the launched client's fingerprint (clientfp, JSON), set
	// only with a proof like Model: what the dispatcher compares with the
	// client installed now (client reload spec).
	ClientFP string `json:"client_fp,omitempty"`
	// ClaudeConfigDir is the agent's CLAUDE_CONFIG_DIR as its launched process
	// had it ("" = the default, ~/.claude), set only with a proof like
	// ClientFP: where the dispatcher reads its login expiry (login-updates
	// §3.2). The process's environment is never read for it.
	ClaudeConfigDir string `json:"claude_config_dir,omitempty"`
	// Tier is the launched role's tier in roles.toml ("boot" or "pop",
	// AGENT_BUS_TIER), set only with a proof like Model: what the dispatcher
	// reads to judge a pop's end (pop-auto-retire §6). Empty = never judged.
	Tier string `json:"tier,omitempty"`
	// Endpoint is the [llm.<name>] a local-llm peer resolved from its
	// profile's options.endpoint: the endpoint health llm-endpoint probes for
	// it (R4). Set like Client, by the peer's own status; empty for others.
	Endpoint string `json:"endpoint,omitempty"`
	// EndpointFP fingerprints the URL the peer resolved for Endpoint
	// (peer.EndpointFP), set with it: health says when config.toml changed
	// that URL since the launch.
	EndpointFP string `json:"endpoint_fp,omitempty"`
}

// clientProviders is the fallback when the launcher set no provider: the
// provider whose quota a known client draws on (rolecfg's profile wins).
var clientProviders = map[string]string{"claude-code": "anthropic", "codex": "openai", "kimi-cli": "moonshot", "grok": "xai", "agy": "google"}

// ProviderFor is provider, else the fallback for client, else "".
func ProviderFor(client, provider string) string {
	if provider != "" {
		return provider
	}
	return clientProviders[client]
}

// AgentIdent is the ambient identity an agent's own process already knows about
// itself. The CLI reads it from the environment on every status publish — the
// agent never types it, so it cannot drift or be forgotten. Grouped in a struct
// (rather than more positional params) because this list grows: each new field
// is one more thing a reader can learn about an agent for free.
type AgentIdent struct {
	Pane       string // AGENTBUS_TERM_ID
	Session    string // CLAUDE_CODE_SESSION_ID
	PID        int    // agent's foreground pid in its terminal (0 = unknown)
	PIDStart   uint64 // that pid's start time, /proc/<pid>/stat field 22
	BootID     string // the host's boot id (dispatch.BootID), "" when unknown
	Terminal   string // the terminal id, display only
	Client     string // AGENT_BUS_CLIENT
	Provider   string // AGENT_BUS_PROVIDER
	Model      string // AGENT_BUS_MODEL (v0.15.1)
	ClientFP   string // AGENT_BUS_CLIENT_FP (client reload spec)
	Tier       string // AGENT_BUS_TIER (pop-auto-retire)
	Endpoint   string // a local-llm peer's resolved endpoint name
	EndpointFP string // and its URL's fingerprint
	// ClaudeConfigDir is CLAUDE_CONFIG_DIR (login-updates §3.2), "" = default.
	ClaudeConfigDir string
}

// Verdict is one entry in the {project}:verdicts ledger. Subject keys the review
// target (e.g. "pr:25"); Author is the agent under review and Reviewer the agent
// issuing the verdict. Ref optionally links to a challenge thread. TS is the ms
// timestamp derived from the stream id.
type Verdict struct {
	ID           string `json:"id"`
	Subject      string `json:"subject"`
	Author       string `json:"author"`
	Reviewer     string `json:"reviewer"`
	Decision     string `json:"decision"` // approve | reject
	Message      string `json:"message,omitempty"`
	Full         string `json:"full,omitempty"`
	TextComplete string `json:"text_complete,omitempty"`
	Ref          string `json:"ref,omitempty"`
	TS           int64  `json:"ts"`
	// AuthorProvider and ReviewerProvider (additive): the providers the two
	// agents ran on when the verdict was written, empty when unknown. Read
	// only to say "same provider"; the roll-up ignores them.
	AuthorProvider   string `json:"author_provider,omitempty"`
	ReviewerProvider string `json:"reviewer_provider,omitempty"`
	// Head (forge-delivery, additive) is the full commit SHA the reviewer
	// read (verdict --head); empty when not named. The roll-up ignores it;
	// only agentbus deliver requires it, on its newest independent approve.
	Head string `json:"head,omitempty"`
	// Findings (code-intel-suggest §4.1, additive): a reject's kinds, from
	// FindingKinds in its order; none on an approve, an inconclusive, or an
	// entry written before the rule or by a raw XADD.
	Findings []string `json:"findings,omitempty"`
}

// ValidHead: a full commit SHA, lower hex, 40 (SHA-1) or 64 (SHA-256) characters.
func ValidHead(h string) bool {
	if len(h) != 40 && len(h) != 64 {
		return false
	}
	for _, c := range h {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// ValidCommitID: a commit id a request may record, 7 to 64 lower hex digits
// (request done --commit takes 7 to 40; a full SHA-256 is 64).
func ValidCommitID(c string) bool {
	if len(c) < 7 || len(c) > 64 {
		return false
	}
	for _, r := range c {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// UsageKey is the per-project hash of latest agent usage snapshots ({agent} →
// JSON UsageSnapshot), written by `agentbus usage` (the status-line tee) and read
// by busmon / the master. Separate from AgentsKey: a different writer and cadence.
func UsageKey(project string) string { return project + ":usage" }

const usageKey broker.Key = "usage"

// UsageSnapshot is one agent's latest readout: what IT is doing (model, context
// fill). Account-wide numbers do NOT belong here — see BudgetSnapshot. Weekly /
// Session / Reset are retained for the old status-line tee, which wrote the
// account's numbers into every agent's row; new writers leave them empty.
type UsageSnapshot struct {
	Model    string `json:"model,omitempty"`
	Ctx      string `json:"ctx,omitempty"`
	Provider string `json:"provider,omitempty"` // anthropic | openai | moonshot | …
	Source   string `json:"source,omitempty"`   // transcript | statusline
	Weekly   string `json:"weekly,omitempty"`   // deprecated: account-scope, use Budgets
	Session  string `json:"session,omitempty"`  // deprecated: account-scope, use Budgets
	Reset    string `json:"reset,omitempty"`    // deprecated: account-scope, use Budgets
	TS       int64  `json:"ts"`
	// LastTool and LastToolTS (additive, no-silent-wait S2a): the name of the
	// agent's last tool call in its transcript, and that turn's time (Unix
	// ms); never its input. LastTool "" with LastToolTS set: a name that was
	// not readable. A reader revalidates the name: the hash is agent-writable.
	LastTool   string `json:"last_tool,omitempty"`
	LastToolTS int64  `json:"last_tool_ts,omitempty"`
}

// BudgetKey is the per-project hash of provider budget snapshots ({provider} →
// JSON BudgetSnapshot).
//
// Scope is the ACCOUNT, not the agent: a session/weekly window belongs to the
// subscription every agent draws on, so five agents on one account share one
// number. Writing it per-agent (as the old status-line tee did) stored five
// copies of the same figure and made a stale copy look like a per-agent fact.
// One writer publishes one row per provider; UsageKey stays per-agent.
func BudgetKey(project string) string { return project + ":budget" }

const budgetKey broker.Key = "budget"

// BudgetSnapshot is one provider's account-level budget window. Percentages are
// "how much of the window is consumed" (0-100); resets are RFC3339. Extra
// carries provider-specific gauges (e.g. per-model weekly splits) so a new
// provider needs no schema change.
type BudgetSnapshot struct {
	Provider     string             `json:"provider"`
	SessionPct   float64            `json:"session_pct,omitempty"`
	SessionReset string             `json:"session_reset,omitempty"`
	WeeklyPct    float64            `json:"weekly_pct,omitempty"`
	WeeklyReset  string             `json:"weekly_reset,omitempty"`
	Extra        map[string]float64 `json:"extra,omitempty"`
	Source       string             `json:"source,omitempty"` // where the reader got it
	TS           int64              `json:"ts"`
	// v0.13 (additive): every window of the provider, how fresh the reading
	// is, and whether it is unknown or unlimited. Readers of the legacy
	// percent fields above get them only when a 5h / 7d window exists.
	Windows     []BudgetWindow `json:"windows,omitempty"`
	ObservedAt  int64          `json:"observed_at,omitempty"`
	CollectedAt int64          `json:"collected_at,omitempty"`
	Unknown     bool           `json:"unknown,omitempty"`
	Unlimited   bool           `json:"unlimited,omitempty"`
}

// BudgetWindow is one usage window of a provider (quota.Window on the bus).
type BudgetWindow struct {
	Name       string  `json:"name"`
	UsedPct    float64 `json:"used_pct"`
	ResetsAt   int64   `json:"resets_at"`
	Minutes    int     `json:"minutes,omitempty"`
	ObservedAt int64   `json:"observed_at,omitempty"` // this window's own observation (Unix ms)
}

// Event is a parsed stream entry. Which fields are populated depends on Kind.
type Event struct {
	ID           string // redis stream entry id
	Project      string
	Kind         string // status | report | notify | cmd
	Agent        string // status/report: the author; an escalation (cmd): the agent it is about
	From         string // notify/cmd: the sender
	Target       string // cmd: the addressed agent
	State        string // status: working|idle|blocked|waiting|done
	RKind        string // report: note|auto
	Type         string // cmd: directive|challenge|reply|verdict|escalation|blocked
	Ref          string // cmd: correlation id
	Message      string // status/report/notify text, or the cmd command
	TextComplete string // yes, no, or empty (legacy unknown)
	Task         string // optional tracked board task
	ExpiresAt    int64  // optional command deadline, Unix ms
	Delivery     string // transport disposition, never acceptance
	Recovered    bool   // possible duplicate from pending recovery
	Attempt      int64  // Redis delivery attempt count
	Full         string // report: full retained text (empty unless it differs from the preview)
	To           string // report: its addressees (report --to), comma-separated, field "to" (additive); "" for none
	NoWake       bool   // cmd: field wake=no — delivered, but never worth waking the target
	Human        bool   // cmd/notify: field human=yes — written by a person (busmon), not an agent
	// Typed: field typed=yes, text the person typed (person-memory §4.3.1):
	// busmon's directive and broadcast, an ask's answer. human=yes alone
	// also marks texts agentbus composes in the person's name.
	Typed bool
	Said  string // cmd: an ask answer's field said, the person's own words (the label chosen or the text)
	QID   string // cmd: an ask answer's field qid, the question it answers (retro §5)
	// Needs: field needs on a report and its notices, NeedsAnswer or
	// NeedsRead: the sender says the person must act (triage-dedupe §3);
	// "" for none, and for any other value read.
	Needs string
	// Intent: field intent on a person's entry (status-summary §4.3):
	// IntentNote, IntentQuestion, IntentUnknown for any other value
	// present; "" only when absent. See Actionable.
	Intent  string
	Context string // field context, a chip's <kind>:<id> (ValidContext); "" otherwise
	DraftBy string // field draft_by, the agent that drafted a reply the person sent (a name); "" otherwise
	For     string // notify: field for — ForPerson marks a dispatcher notice meant for the person (additive)
	Stale   bool   // set by drain only: entry older than the horizon
	AgeS    int64  // set by drain only: entry age in seconds

	RawActions string // report: field actions as written; Actions() reads it (status-summary §5.4)
}

// ParseEntry turns a raw stream entry into an Event. The kind is derived from
// the stream-key suffix ({project}:{kind}); fields are read per kind. This is
// the Streams analog of the legacy Parse in bus.go.
func ParseEntry(streamKey, id string, fields map[string]string) Event {
	project, kind := splitStreamKey(streamKey)
	e := Event{ID: id, Project: project, Kind: kind, TextComplete: fields["text_complete"], Task: fields["task"]}
	e.ExpiresAt, _ = strconv.ParseInt(fields["expires_at"], 10, 64)
	e.NoWake = fields["wake"] == "no"
	e.Human = fields["human"] == "yes"
	e.Typed = fields["typed"] == "yes"
	e.Said = fields["said"]
	e.QID = fields["qid"]
	e.For = fields["for"]
	if n := fields["needs"]; ValidNeeds(n) {
		e.Needs = n
	}
	e.Intent = intentOf(fields)
	if c := fields["context"]; ValidContext(c) {
		e.Context = c
	}
	if d := fields["draft_by"]; ValidName(d) {
		e.DraftBy = d
	}
	switch kind {
	case "status":
		e.Agent, e.State, e.Message = fields["agent"], fields["state"], fields["message"]
	case "report":
		e.Agent, e.RKind, e.Message, e.Full = fields["agent"], fields["kind"], fields["message"], fields["full"]
		e.To = addressees(fields["to"])
		e.RawActions = fields["actions"]
	case "notify":
		e.From, e.Message = fields["from"], fields["message"]
	case "cmd":
		e.From, e.Target, e.Type, e.Ref, e.Message =
			fields["from"], fields["target"], fields["type"], fields["ref"], fields["command"]
		e.Agent = fields["agent"] // an escalation's: the agent it is about (FencedEscalation)
	}
	return e
}

// splitStreamKey splits {project}:{kind} on the last colon. Project slugs never
// contain a colon (see nameRE), so this is unambiguous.
func splitStreamKey(key string) (project, kind string) {
	if i := strings.LastIndex(key, ":"); i >= 0 {
		return key[:i], key[i+1:]
	}
	return "", key
}

// Bus is a project-scoped handle over the Streams transport. Construct it with
// Open; every operation is namespaced to the project.
type Bus struct {
	r       *redis.Client
	project string
	// k is the project's data through the broker interface; the families not
	// converted yet still use r (broker-interface spec §8).
	k      broker.Broker
	native bool // the project is on the native broker: r reaches nothing
	// approvalArchive reads an ask's archived replies (SetApprovalArchive);
	// nil: the cmd stream alone.
	approvalArchive ApprovalArchive
	// entryArchive reads a cmd entry for a request's --ref
	// (SetEntryArchive); nil: the cmd stream alone.
	entryArchive EntryArchive
	// mergeACL replaces MergeACLEnforced (SetMergeACLCheck, tests); nil: the
	// broker's own answer.
	mergeACL func(context.Context) error
}

// Open binds a client to a project. The project is required and must be a valid
// slug — there is no global default namespace (that was the old collision bug).
func Open(r *redis.Client, project string) (*Bus, error) {
	if !ValidName(project) {
		return nil, fmt.Errorf("invalid project %q (want %s)", project, nameRE)
	}
	return &Bus{r: r, project: project, k: redisbroker.New(r, project)}, nil
}

var errRedisRule = errors.New("this rule still needs Redis, and the project is on the native broker")

// OpenNative binds a client to project on the native broker, through k, at
// address. As on Redis, a project that is not there is one with no record.
func OpenNative(k broker.Broker, project, address string) (*Bus, error) {
	if !ValidName(project) {
		return nil, fmt.Errorf("invalid project %q (want %s)", project, nameRE)
	}
	r := redis.NewClient(&redis.Options{Addr: address, MaxRetries: -1,
		Dialer: func(context.Context, string, string) (net.Conn, error) { return nil, errRedisRule }})
	return &Bus{r: r, project: project, k: maybeAbsent{k}, native: true}, nil
}

// on is project's records on the same broker, b's own or another's.
func (b *Bus) on(project string) broker.Broker {
	if project == b.project {
		return b.k
	}
	return redisbroker.New(b.r, project)
}

// Project returns the project this Bus is bound to.
func (b *Bus) Project() string { return b.project }

// add XADDs to {project}:{kind} with an approximate length cap so no stream
// grows unbounded, and returns the new entry ID.
func (b *Bus) add(ctx context.Context, kind string, values map[string]interface{}) (string, error) {
	return b.r.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamKey(b.project, kind),
		MaxLen: streamMaxLen,
		Approx: true,
		Values: values,
	}).Result()
}

// addVoidingHandoff appends to a stream and, in the same transaction, deletes
// agent's hand-off record (lifecycle-2): work or a report after a hand-off is
// not covered by it, and the void must not depend on a dispatcher pass seeing
// the state in between.
func (b *Bus) addVoidingHandoff(ctx context.Context, kind, agent string, values map[string]interface{}) (string, error) {
	var add *redis.StringCmd
	_, err := b.r.TxPipelined(ctx, func(p redis.Pipeliner) error {
		add = p.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, kind), MaxLen: streamMaxLen, Approx: true, Values: values})
		p.HDel(ctx, HandoffKey(b.project), agent)
		return nil
	})
	if err != nil {
		return "", err
	}
	return add.Result()
}

// Status publishes an agent's state to the {project}:status stream. pane is the
// agent's AGENTBUS_TERM_ID (empty outside a terminal); it is stored in the {project}:agents
// snapshot only, never in the status stream.
func (b *Bus) Status(ctx context.Context, agent, state, message string, who AgentIdent) (string, error) {
	if !ValidName(agent) {
		return "", fmt.Errorf("invalid agent %q", agent)
	}
	if !ValidStates[state] {
		return "", fmt.Errorf("invalid state %q (working|idle|blocked|waiting|done)", state)
	}
	if relayed, err := b.relayedFor(agent); relayed || err != nil {
		if err != nil {
			return "", err
		}
		return "", relayStatus(ctx, b, state, message, who)
	}
	values := map[string]interface{}{"agent": agent, "state": state, "message": message}
	var id string
	var err error
	if state == "idle" { // what an agent declares right after its hand-off: the record stands
		id, err = b.add(ctx, "status", values)
	} else {
		id, err = b.addVoidingHandoff(ctx, "status", agent, values)
	}
	if err != nil {
		return "", err
	}
	// Best-effort current-state cache for `agentbus agents` (and later slices).
	// The stream is the source of truth; a failed HSET only means a briefly
	// stale cache, so it must not fail a status publish that already landed.
	ms, _ := splitID(id)
	snapshot := AgentSnapshot{State: state, Message: message, TS: ms, Pane: who.Pane, Session: who.Session,
		PID: who.PID, PIDStart: who.PIDStart, BootID: who.BootID, Terminal: who.Terminal, Client: who.Client, Provider: who.Provider, Model: who.Model, ClientFP: who.ClientFP, ClaudeConfigDir: who.ClaudeConfigDir, Tier: who.Tier, Endpoint: who.Endpoint, EndpointFP: who.EndpointFP}
	_ = b.putSnapshot(ctx, agent, snapshot, false) // keeps a bound identity (ident.go)
	// Best-effort too: give the agent a consumer group at the 24h horizon floor
	// so commands sent before its first subscribe are not lost to a "$" start.
	// A failure only delays group creation to the first subscribe.
	_ = b.EnsureGroup(ctx, agent, DefaultHorizon)
	return id, nil
}

// Report publishes a curated report to the {project}:report stream. The one-line
// preview (SanitizeReportMessage, ≤500) is what listen/busmon render; the full
// text (SanitizeReportFull, keeps newlines, ≤8000) is retained in a `full` field
// only when it carries more than the preview, so `agentbus reports <id>` can
// restore fidelity without flooding the flat viewers. Oversize/invalid UTF-8
// is rejected before publishing; new retained text is exact, not sanitized.
func (b *Bus) Report(ctx context.Context, agent, kind, message string) (string, error) {
	return b.report(ctx, agent, kind, message, "", "", "", nil)
}

func (b *Bus) report(ctx context.Context, agent, kind, message, to, needs, task string, actions []ReportAction) (string, error) {
	if !ValidName(agent) {
		return "", fmt.Errorf("invalid agent %q", agent)
	}
	if task != "" && !ValidName(task) {
		return "", fmt.Errorf("invalid task %q", task)
	}
	if !ValidNeeds(needs) {
		return "", fmt.Errorf("needs %q: answer or read", needs)
	}
	if err := ValidateText(message, reportFullMax()); err != nil {
		return "", err
	}
	if err := CheckBody(ctx, CapReport, "report", message, false); err != nil {
		return "", err
	}
	preview := SanitizeReportMessage(message)
	values := map[string]interface{}{"agent": agent, "kind": kind, "message": preview, "text_complete": "yes"}
	if message != preview {
		values["full"] = message
	}
	if to != "" {
		values["to"] = to
	}
	if needs != "" {
		values["needs"] = needs
	}
	if task != "" {
		values["task"] = task
	}
	if len(actions) > 0 {
		raw, err := encodeReportActions(actions)
		if err != nil {
			return "", err
		}
		values["actions"] = raw
	}
	return b.addVoidingHandoff(ctx, "report", agent, values)
}

// ReportTo is Report naming its addressees (report --to) on the entry
// itself, field "to", comma-separated: what a reader shows as the report's
// recipients (busmon-reply-target). Each must be a valid name; none writes
// no field, as Report.
func (b *Bus) ReportTo(ctx context.Context, agent, kind, message string, to []string) (string, error) {
	return b.ReportNeeds(ctx, agent, kind, message, to, "")
}

// What a report needs from the person (triage-dedupe §3): an answer, or a
// read. Only these are written; a report with neither is Activity only.
const (
	NeedsAnswer = "answer"
	NeedsRead   = "read"
)

// ValidNeeds is "" or one of the two values.
func ValidNeeds(s string) bool { return s == "" || s == NeedsAnswer || s == NeedsRead }

// ReportNeeds is ReportTo with field needs (report --needs): the sender
// says the person must answer or read it; "" writes no field. Any other
// value is refused before anything is written.
func (b *Bus) ReportNeeds(ctx context.Context, agent, kind, message string, to []string, needs string) (string, error) {
	return b.ReportTask(ctx, agent, kind, message, to, needs, "")
}

// ReportTask is ReportNeeds naming the tracked request it reports on
// (report --task, board-drift §4), field task; "" writes no field. The
// caller checks the request first (CheckReportTask) and notes it after
// (NoteRequest), with the id this returns.
func (b *Bus) ReportTask(ctx context.Context, agent, kind, message string, to []string, needs, task string) (string, error) {
	return b.ReportActions(ctx, agent, kind, message, to, needs, task, nil)
}

// ReportActions is ReportTask with up to ReportActionsMax suggested actions
// (report --action, status-summary §5.4), field actions; none writes no
// field. An action of no known kind, or more than the limit, is refused
// before anything is written.
func (b *Bus) ReportActions(ctx context.Context, agent, kind, message string, to []string, needs, task string, actions []ReportAction) (string, error) {
	for _, t := range to {
		if !ValidName(t) {
			return "", fmt.Errorf("invalid addressee %q", t)
		}
	}
	return b.report(ctx, agent, kind, message, strings.Join(to, ","), needs, task, actions)
}

// ReportNotice is the directive report --to sends one addressee, its ref
// the report's id, carrying the report's needs (subscribe shows it).
func (b *Bus) ReportNotice(ctx context.Context, from, target, reportID, text, needs string) (string, error) {
	if !ValidNeeds(needs) {
		return "", fmt.Errorf("needs %q: answer or read", needs)
	}
	var extra map[string]interface{}
	if needs != "" {
		extra = map[string]interface{}{"needs": needs}
	}
	// composed from the report, which is capped itself (§7.1)
	return b.cmd(Composed(ctx), from, target, CmdDirective, reportID, text, extra)
}

// Notify broadcasts a message on the {project}:notify stream. from is advisory
// (the announcing identity); it is not validated.
func (b *Bus) Notify(ctx context.Context, from, message string) (string, error) {
	return b.add(ctx, "notify", map[string]interface{}{"from": from, "message": message})
}

// Cmd appends an addressed entry to the shared {project}:cmd stream. typ is one
// of CmdDirective/CmdChallenge/CmdReply/CmdVerdict; ref correlates a challenge
// with its replies and verdict (empty for fire-and-forget directives).
func (b *Bus) Cmd(ctx context.Context, from, target, typ, ref, command string) (string, error) {
	return b.cmd(ctx, from, target, typ, ref, command, nil)
}

// CmdNoWake is Cmd plus the field wake=no: the entry is delivered normally but
// a dispatcher never wakes the target for it.
func (b *Bus) CmdNoWake(ctx context.Context, from, target, typ, ref, command string) (string, error) {
	return b.cmd(ctx, from, target, typ, ref, command, map[string]interface{}{"wake": "no"})
}

// CmdNoWakeTTL is CmdNoWake plus expires_at = Redis TIME + ttl (Unix ms): once
// past it, delivery turns the entry into a payload-less "expired" event. It is
// for signals that are only meaningful to the session they were sent to —
// shutdown — so a later session draining the queue is never stopped by them.
func (b *Bus) CmdNoWakeTTL(ctx context.Context, from, target, typ, ref, command string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		return "", fmt.Errorf("invalid ttl %v", ttl)
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return "", err
	}
	return b.cmd(ctx, from, target, typ, ref, command, map[string]interface{}{
		"wake": "no", "expires_at": strconv.FormatInt(now.Add(ttl).UnixMilli(), 10),
	})
}

func (b *Bus) cmd(ctx context.Context, from, target, typ, ref, command string, extra map[string]interface{}) (string, error) {
	if err := ValidateText(command, CmdMaxRunes); err != nil {
		return "", err
	}
	// §7.1: a challenge, a verdict, a directive or a reply is capped; the
	// person's entry is the one bus writes with human=yes (HumanCmd,
	// TypedCmdIntent, HumanClose, the report actions, the merge yes), never
	// a field a caller passes: extra is built inside bus only.
	if kind, ok := cmdCaps[typ]; ok {
		if err := CheckBody(ctx, kind, typ, command, extra["human"] == "yes"); err != nil {
			return "", err
		}
	}
	if !ValidName(target) {
		return "", fmt.Errorf("invalid target %q", target)
	}
	if !validCmdTypes[typ] {
		return "", fmt.Errorf("invalid cmd type %q", typ)
	}
	values := map[string]interface{}{
		"from": from, "target": target, "type": typ, "ref": ref, "command": command, "text_complete": "yes",
	}
	for k, v := range extra {
		values[k] = v
	}
	return b.add(ctx, "cmd", values)
}

// AppendVerdict records one verdict in the {project}:verdicts ledger and returns
// the new entry id. It writes unconditionally — including self-approvals
// (reviewer == author) — so the audit trail is complete; the independence rule
// is enforced only at read time by the roll-up. The cap is verdictMaxLen().
func (b *Bus) AppendVerdict(ctx context.Context, v Verdict) (string, error) {
	if err := v.validate(); err != nil {
		return "", err
	}
	if err := CheckBody(ctx, CapVerdict, "verdict", v.Message, false); err != nil {
		return "", err
	}
	values := map[string]interface{}{}
	for k, val := range verdictValues(v) {
		values[k] = val
	}
	id, err := b.r.XAdd(ctx, &redis.XAddArgs{
		Stream: VerdictsKey(b.project),
		MaxLen: int64(verdictMaxLen()),
		Approx: true,
		Values: values,
	}).Result()
	if err != nil {
		return id, err
	}
	// The audit line (audit step 2): approve, reject or inconclusive, fixed parts only.
	detail := "on " + v.Author + "'s work"
	if v.Head != "" {
		detail += ", head " + v.Head[:8]
	}
	b.AuditAfter(ctx, AuditEntry{Action: v.Decision, Actor: v.Reviewer, Target: v.Subject, Ref: id, Outcome: AuditOK, Detail: detail})
	return id, nil
}

// validate is AppendVerdict's checks, the relay's too.
func (v Verdict) validate() error {
	if !ValidName(v.Author) {
		return fmt.Errorf("invalid author %q", v.Author)
	}
	if !ValidName(v.Reviewer) {
		return fmt.Errorf("invalid reviewer %q", v.Reviewer)
	}
	if v.Subject == "" {
		return fmt.Errorf("verdict subject required")
	}
	if v.Decision != "approve" && v.Decision != "reject" && v.Decision != Inconclusive {
		return fmt.Errorf("verdict decision must be approve, reject or inconclusive")
	}
	if v.Decision == Inconclusive && strings.TrimSpace(v.Message) == "" {
		return fmt.Errorf("an inconclusive verdict needs its cause: what could not run, and why")
	}
	if err := ValidateText(v.Message, reportFullMax()); err != nil {
		return err
	}
	if v.Head != "" && !ValidHead(v.Head) {
		return fmt.Errorf("verdict head must be a full commit SHA (40 or 64 lower-case hex characters)")
	}
	if v.Decision != "reject" {
		if len(v.Findings) > 0 {
			return fmt.Errorf("%s", errFindingsNotReject)
		}
		return nil
	}
	_, err := checkFindings(v.Findings)
	return err
}

// verdictValues are a ledger entry's fields.
func verdictValues(v Verdict) map[string]string {
	values := map[string]string{
		"subject": v.Subject, "author": v.Author, "reviewer": v.Reviewer,
		"decision": v.Decision, "message": SanitizeReportMessage(v.Message), "ref": v.Ref,
		"full": v.Message, "text_complete": "yes",
		"author_provider": v.AuthorProvider, "reviewer_provider": v.ReviewerProvider,
	}
	if v.Head != "" {
		values["head"] = v.Head
	}
	if kinds, err := checkFindings(v.Findings); err == nil && v.Decision == "reject" {
		values["findings"] = encodeFindings(kinds) // the list's order, each once
	}
	return values
}

// Verdicts returns ledger entries oldest→newest (XRANGE is ascending, which the
// CLI roll-up relies on). If subject != "", only entries for that subject are
// returned; subject == "" returns the whole ledger.
func (b *Bus) Verdicts(ctx context.Context, subject string) ([]Verdict, error) {
	msgs, err := b.r.XRange(ctx, VerdictsKey(b.project), "-", "+").Result()
	if err != nil {
		return nil, err
	}
	out := make([]Verdict, 0, len(msgs))
	for _, m := range msgs {
		f := toStringMap(m.Values)
		if subject != "" && f["subject"] != subject {
			continue
		}
		ms, _ := splitID(m.ID)
		out = append(out, Verdict{
			ID: m.ID, Subject: f["subject"], Author: f["author"],
			Reviewer: f["reviewer"], Decision: f["decision"],
			Message: f["message"], Full: f["full"], TextComplete: f["text_complete"], Ref: f["ref"], TS: ms,
			AuthorProvider: f["author_provider"], ReviewerProvider: f["reviewer_provider"], Head: f["head"],
			Findings: readFindings(f["findings"]),
		})
	}
	return out, nil
}

// VerdictsAfter returns at most count ledger entries newer than the id
// after ("" = from the start), oldest first: an incremental read, so a poller
// never re-reads entries (and their full texts) it already holds.
func (b *Bus) VerdictsAfter(ctx context.Context, after string, count int64) ([]Verdict, error) {
	start := "-"
	if after != "" {
		start = "(" + after
	}
	msgs, err := b.r.XRangeN(ctx, VerdictsKey(b.project), start, "+", count).Result()
	if err != nil {
		return nil, err
	}
	out := make([]Verdict, 0, len(msgs))
	for _, m := range msgs {
		f := toStringMap(m.Values)
		ms, _ := splitID(m.ID)
		out = append(out, Verdict{ID: m.ID, Subject: f["subject"], Author: f["author"], Reviewer: f["reviewer"],
			Decision: f["decision"], Message: f["message"], Ref: f["ref"], TS: ms, Head: f["head"],
			AuthorProvider: f["author_provider"], ReviewerProvider: f["reviewer_provider"], Findings: readFindings(f["findings"])})
	}
	return out, nil
}

// VerdictsSince returns at most count ledger entries written from ms (Unix
// ms) on, oldest first, providers included: a read by time (busmon's 7-day
// provider warning, single-approval §4.8).
func (b *Bus) VerdictsSince(ctx context.Context, ms int64, count int64) ([]Verdict, error) {
	return b.VerdictsAfter(ctx, strconv.FormatInt(ms-1, 10)+"-"+strconv.FormatUint(math.MaxUint64, 10), count)
}

// Thread returns every {project}:cmd entry belonging to thread threadID,
// oldest→newest (XRANGE is ascending). An entry belongs iff its ref == threadID,
// or its id == threadID (the root), or threadID is a bare <ms> (all digits) and
// the entry's id has the prefix threadID+"-". Scan-and-filter over the capped cmd
// stream, like Verdicts; reads with XRANGE only, so no consumer-group cursors are
// touched. An unknown thread yields an empty (non-nil) slice, not an error.
func (b *Bus) Thread(ctx context.Context, threadID string) ([]Event, error) {
	key := StreamKey(b.project, "cmd")
	msgs, err := b.r.XRange(ctx, key, "-", "+").Result()
	if err != nil {
		return nil, err
	}
	bareMS := isAllDigits(threadID)
	out := make([]Event, 0, len(msgs))
	for _, m := range msgs {
		e := ParseEntry(key, m.ID, toStringMap(m.Values))
		if e.Ref == threadID || e.ID == threadID || (bareMS && strings.HasPrefix(e.ID, threadID+"-")) {
			out = append(out, e)
		}
	}
	return out, nil
}

// isAllDigits reports whether s is non-empty and only ASCII digits (a bare <ms>
// stream-id prefix). Used by Thread to accept a millisecond cursor without its
// "-<seq>" suffix, mirroring subscribe --since.
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Tail blocks reading the given stream kinds from lastID onward (use "0" to
// replay history), invoking fn per event until ctx is cancelled. It is
// read-only: a plain XREAD never touches consumer-group cursors, so observers
// (busmon) don't compete with agents reading cmd via WatchCmd.
//
// fn is called synchronously on Tail's goroutine — it must not block (queue the
// work and return). Pass "0" or an explicit ID rather than "$" for multi-kind
// tails: with several streams, "$" can miss entries that arrive between the
// per-poll re-evaluation of "$" on each stream.
func (b *Bus) Tail(ctx context.Context, lastID string, kinds []string, fn func(Event)) error {
	if len(kinds) == 0 {
		return fmt.Errorf("tail: no stream kinds given")
	}
	start := make(map[string]string, len(kinds))
	for _, k := range kinds {
		start[StreamKey(b.project, k)] = lastID
	}
	return b.TailFrom(ctx, start, kinds, fn)
}

// TailFrom is Tail with a per-stream start cursor: start maps a full stream key
// ({project}:{kind}) to the ID to read after. A kind whose key is absent (or
// maps to "") defaults to "0" — replays nothing for an empty stream now, yet
// catches every future entry, which avoids the "$" gap (entries arriving between
// a backfill and the live subscribe). busmon pairs this with Recent: backfill
// the last N merged entries, then live-tail from the cursors Recent returned so
// nothing is replayed and nothing is missed. The fn-must-not-block contract is
// the same as Tail.
func (b *Bus) TailFrom(ctx context.Context, start map[string]string, kinds []string, fn func(Event)) error {
	if len(kinds) == 0 {
		return fmt.Errorf("tail: no stream kinds given")
	}
	keys := make([]string, len(kinds))
	ids := make(map[string]string, len(kinds))
	for i, k := range kinds {
		keys[i] = StreamKey(b.project, k)
		if id := start[keys[i]]; id != "" {
			ids[keys[i]] = id
		} else {
			ids[keys[i]] = "0"
		}
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		res, err := b.r.XRead(ctx, &redis.XReadArgs{
			Streams: append(append([]string{}, keys...), idList(keys, ids)...),
			Block:   time.Second,
		}).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) {
				continue // block timeout, no new entries
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		for _, s := range res {
			for _, m := range s.Messages {
				ids[s.Stream] = m.ID
				fn(ParseEntry(s.Stream, m.ID, toStringMap(m.Values)))
			}
		}
	}
}

// Recent returns the last n entries merged across the given stream kinds, in
// chronological order (oldest→newest, ready to render top→bottom), plus a cursor
// map {streamKey: newest ID} for every non-empty stream. The cursors are meant
// to seed TailFrom so the live tail resumes exactly after the backfill with no
// replay; empty streams are intentionally absent (TailFrom defaults them to
// "0"). Entries are read with XREVRANGE COUNT n per stream — read-only, no
// consumer-group cursors touched, like Tail.
func (b *Bus) Recent(ctx context.Context, kinds []string, n int) ([]Event, map[string]string, error) {
	cursors := make(map[string]string, len(kinds))
	var all []Event
	for _, k := range kinds {
		key := StreamKey(b.project, k)
		msgs, err := b.r.XRevRangeN(ctx, key, "+", "-", int64(n)).Result()
		if err != nil {
			return nil, nil, err
		}
		if len(msgs) > 0 {
			cursors[key] = msgs[0].ID // XREVRANGE is newest-first, so [0] is this stream's latest
		}
		for _, m := range msgs {
			all = append(all, ParseEntry(key, m.ID, toStringMap(m.Values)))
		}
	}
	sort.Slice(all, func(i, j int) bool { return idLess(all[i].ID, all[j].ID) })
	if len(all) > n {
		all = all[len(all)-n:] // keep the n most recent across all streams
	}
	return all, cursors, nil
}

// Reports returns the n most recent {project}:report entries in chronological
// order (oldest→newest), each with Full populated when the report retained a full
// text. Read-only (XREVRANGE then reversed) — no consumer-group cursors touched,
// like Recent/Verdicts.
func (b *Bus) Reports(ctx context.Context, n int) ([]Event, error) {
	key := StreamKey(b.project, "report")
	msgs, err := b.r.XRevRangeN(ctx, key, "+", "-", int64(n)).Result()
	if err != nil {
		return nil, err
	}
	out := make([]Event, 0, len(msgs))
	for i := len(msgs) - 1; i >= 0; i-- { // XREVRANGE is newest-first; yield oldest→newest
		out = append(out, ParseEntry(key, msgs[i].ID, toStringMap(msgs[i].Values)))
	}
	return out, nil
}

// ReportByID returns the single {project}:report entry with the given id, or an
// error if no such entry exists.
func (b *Bus) ReportByID(ctx context.Context, id string) (Event, error) {
	e, ok, err := b.EntryByID(ctx, "report", id)
	if err == nil && !ok {
		err = fmt.Errorf("no report %q", id)
	}
	return e, err
}

// EntryByID is the entry id of the project's kind stream (cmd, report,
// notify...), ok false when the stream no longer holds it.
func (b *Bus) EntryByID(ctx context.Context, kind, id string) (Event, bool, error) {
	key := StreamKey(b.project, kind)
	msgs, err := b.r.XRange(ctx, key, id, id).Result()
	if err != nil || len(msgs) == 0 {
		return Event{}, false, err
	}
	return ParseEntry(key, msgs[0].ID, toStringMap(msgs[0].Values)), true, nil
}

// Purge clears the given stream kinds with XTRIM MAXLEN 0 and returns the total
// number of entries removed. XTRIM keeps the streams' consumer groups (so cmd
// at-least-once delivery is unaffected) and never touches the project's
// armed/pilot/gate keys — it only drops the visible history. Trimming a
// nonexistent stream removes nothing and is not an error.
func (b *Bus) Purge(ctx context.Context, kinds []string) (int64, error) {
	var total int64
	for _, k := range kinds {
		removed, err := b.r.XTrimMaxLen(ctx, StreamKey(b.project, k), 0).Result()
		if err != nil {
			return total, err
		}
		total += removed
	}
	return total, nil
}

// idLess orders two Redis stream IDs ("<ms>-<seq>") numerically. A string
// compare is wrong: "10-0" sorts before "9-0" lexicographically.
func idLess(a, b string) bool {
	ams, aseq := splitID(a)
	bms, bseq := splitID(b)
	if ams != bms {
		return ams < bms
	}
	return aseq < bseq
}

// IDTime is a stream id's time; zero for a ref that is not one (no
// millisecond part above 0). The readers that date an entry by its id use it
// (attention, busmon, agentbus summary).
func IDTime(id string) time.Time {
	ms, _, _ := strings.Cut(id, "-")
	n, err := strconv.ParseInt(ms, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(n)
}

// splitID parses a stream ID into its millisecond and sequence components;
// unparseable parts become 0.
func splitID(id string) (ms, seq int64) {
	s := id
	if i := strings.IndexByte(id, '-'); i >= 0 {
		s = id[:i]
		seq, _ = strconv.ParseInt(id[i+1:], 10, 64)
	}
	ms, _ = strconv.ParseInt(s, 10, 64)
	return ms, seq
}

// WatchCmd is the compatibility adapter. Callback completion is a technical
// delivery boundary only. Use WatchCmdDelivery to propagate output failures.
func (b *Bus) WatchCmd(ctx context.Context, agent, consumer, floor string, fn func(Event) bool) error {
	var unavailable error
	err := b.WatchCmdDelivery(ctx, agent, consumer, floor, func(e Event) (bool, error) {
		if e.Delivery == "missing" || e.Delivery == "expired" {
			unavailable = fmt.Errorf("command %s %s: no actionable payload", e.ID, e.Delivery)
			return true, nil
		}
		return fn(e), nil
	})
	if err != nil {
		return err
	}
	return unavailable
}

// aboveFloor reports whether id is strictly newer than floor. An empty or "0"
// floor is "no floor" — every entry passes. floor must be a full stream id
// ("<ms>-<seq>") or "" / "0"; the CLI normalizes a bare "<ms>" before calling.
func aboveFloor(floor, id string) bool {
	if floor == "" || floor == "0" {
		return true
	}
	return idLess(floor, id)
}

// ServerFloor returns the Redis server's current time as a stream-id floor
// "<ms>-0". A subscriber with no explicit --since starts here, so it sees only
// commands published from now on and never replays archived backlog.
func (b *Bus) ServerFloor(ctx context.Context) (string, error) {
	t, err := b.r.Time(ctx).Result()
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(t.UnixMilli(), 10) + "-0", nil
}

// Pilot sets (or renews — they are the same SET) the project's pilot lease to
// driver with a TTL. The coordinator calls this on an interval while it has budget;
// stopping = letting workers fall back to autonomous mode. driver must be
// non-empty: "" is PilotDriver's "no lease / autonomous" sentinel, so an empty
// driver would be an unreadable lease.
func (b *Bus) Pilot(ctx context.Context, driver string, ttl time.Duration) error {
	if driver == "" {
		return fmt.Errorf("pilot driver must not be empty")
	}
	return b.r.Set(ctx, PilotKey(b.project), driver, ttl).Err()
}

// ReleasePilot drops the lease immediately (explicit hand-off to autonomous).
// Safe to call when no lease is held — DEL of a missing key is a no-op.
func (b *Bus) ReleasePilot(ctx context.Context) error {
	return b.r.Del(ctx, PilotKey(b.project)).Err()
}

// PilotDriver returns the current driver, or "" if no lease is held — "" means
// autonomous mode (the coordinator is out of budget or down).
func (b *Bus) PilotDriver(ctx context.Context) (string, error) {
	v, err := b.r.Get(ctx, PilotKey(b.project)).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	return v, err
}

// Arm records a legacy subscribe presence lease for agent: a TTL'd key
// {project}:armed:{agent} whose value is the listening consumer/host. The TTL
// is the subscriber's idle window, so the lease self-expires if the subscriber
// crashes — busmon's "listening" badge clears with no cleanup logic. This is
// observability only; callers must not gate command delivery on it. Upgraded
// subscribers instead own ReceiverKey; ArmedAgents observes both generations.
func (b *Bus) Arm(ctx context.Context, agent, consumer string, ttl time.Duration) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	return b.r.Set(ctx, ArmedKey(b.project, agent), consumer, ttl).Err()
}

// Disarm clears agent's presence lease (called when subscribe exits). Safe to
// call when no lease is held — DEL of a missing key is a no-op.
func (b *Bus) Disarm(ctx context.Context, agent string) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	return b.r.Del(ctx, ArmedKey(b.project, agent)).Err()
}

// ArmedAgents returns agent→consumer for every agent with a live presence
// lease, including upgraded receiver leases. Used by busmon to render the listening badge. Keys that expire between
// the SCAN and the GET are skipped.
func (b *Bus) ArmedAgents(ctx context.Context) (map[string]string, error) {
	out := make(map[string]string)
	for _, kind := range []string{"armed", "receiver"} {
		prefix := b.project + ":" + kind + ":"
		var cursor uint64
		for {
			keys, next, err := b.r.Scan(ctx, cursor, prefix+"*", 100).Result()
			if err != nil {
				return out, err
			}
			for _, k := range keys {
				v, err := b.r.Get(ctx, k).Result()
				if errors.Is(err, redis.Nil) {
					continue
				}
				if err != nil {
					return out, err
				}
				if kind == "receiver" {
					if i := strings.LastIndexByte(v, ':'); i >= 0 {
						v = v[:i]
					}
				}
				out[strings.TrimPrefix(k, prefix)] = v
			}
			if next == 0 {
				break
			}
			cursor = next
		}
	}
	return out, nil
}

// CmdLag returns XINFO GROUPS lag: unread entries in the ENTIRE shared cmd
// stream, including other targets, excluding pending entries. It is not a count
// of addressed requests, accepted work, or unfinished actions. -1 means unknown.
// A missing stream returns an empty map.
func (b *Bus) CmdLag(ctx context.Context) (map[string]int64, error) {
	groups, err := b.r.XInfoGroups(ctx, StreamKey(b.project, "cmd")).Result()
	out := make(map[string]int64, len(groups))
	if err != nil {
		if strings.Contains(err.Error(), "no such key") {
			return out, nil // stream not created yet → no groups, no lag
		}
		return out, err
	}
	for _, g := range groups {
		out[g.Name] = g.Lag
	}
	return out, nil
}

// OpenChallenge records an unresolved 4-eyes challenge gating agent: a hash
// field ref → meta ("<challenger>|<summary>"). The agent must not proceed while
// any challenge is open. There is deliberately no TTL — a safety gate is closed
// only by an explicit verdict (ResolveChallenge), never by silent expiry. Both
// ref and meta are required: ref keys the challenge, meta is its audit trail.
// agent is not re-validated here (the key is derived, not broadcast); the caller
// — typically the cmd-stream handler — is expected to have validated it upstream.
func (b *Bus) OpenChallenge(ctx context.Context, agent, ref, meta string) error {
	if ref == "" {
		return fmt.Errorf("challenge ref required")
	}
	if meta == "" {
		return fmt.Errorf("challenge meta required (audit trail)")
	}
	// The gate opens in one change with the check that neither side is being
	// swapped (v0.15 §6.1.3): an intent written a moment before is honoured.
	challenger, _, _ := strings.Cut(meta, "|")
	c := broker.Change{Writes: []broker.Write{broker.Put(gateKey(agent), broker.T(ref), broker.T(meta))}}
	for _, side := range []string{agent, challenger} {
		if ValidName(side) { // no other can be a role, hence swapped
			c.Guards = append(c.Guards, broker.Absent(swapKey(side)))
		}
	}
	_, err := b.k.Apply(ctx, c)
	if errors.Is(err, broker.ErrConflict) {
		return beingSwapped(agent + " or " + challenger)
	}
	return err
}

// ResolveChallenge closes the challenge identified by ref (the verdict step). It
// errors if no such challenge is open, so a verdict carrying a stale or mistyped
// ref fails loudly instead of silently "resolving" a gate that was never set.
func (b *Bus) ResolveChallenge(ctx context.Context, agent, ref string) error {
	n, err := b.r.HDel(ctx, GateKey(b.project, agent), ref).Result()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("no open challenge %q for agent %q", ref, agent)
	}
	return nil
}

// OpenChallenges returns ref→meta for every unresolved challenge gating agent.
// A non-empty result means the agent is gated. An ungated agent yields an empty
// (non-nil) map, not an error.
func (b *Bus) OpenChallenges(ctx context.Context, agent string) (map[string]string, error) {
	return b.r.HGetAll(ctx, GateKey(b.project, agent)).Result()
}

// Agents returns the cached current state of every agent that has published a
// status, agent → snapshot. Unparseable fields are skipped. The cache can lag
// the stream slightly (the HSET in Status is best-effort).
func (b *Bus) Agents(ctx context.Context) (map[string]AgentSnapshot, error) {
	var raw map[string]string
	var err error
	if b.native {
		var s broker.Snapshot
		if s, err = b.k.Get(ctx, broker.All("agents")); err == nil {
			raw = s.Found[0].Fields
		}
	} else {
		raw, err = b.r.HGetAll(ctx, AgentsKey(b.project)).Result()
	}
	if err != nil {
		return nil, err
	}
	return agentsOf(raw), nil
}

func agentsOf(raw map[string]string) map[string]AgentSnapshot {
	out := make(map[string]AgentSnapshot, len(raw))
	for agent, v := range raw {
		var s AgentSnapshot
		if json.Unmarshal([]byte(v), &s) == nil {
			out[agent] = s
		}
	}
	return out
}

// SetUsage overwrites an agent's usage snapshot in the {project}:usage hash.
func (b *Bus) SetUsage(ctx context.Context, agent string, snap UsageSnapshot) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	if relayed, err := b.relayedFor(agent); relayed || err != nil {
		if err != nil {
			return err
		}
		return relayRecord(ctx, b, "usage", "snapshot", snap)
	}
	return setRow(ctx, b, usageKey, agent, snap)
}

// FencedSetUsage publishes a service-collected snapshot only while the caller
// holds the project's dispatch lease. The broker's time is the persisted timestamp.
func (b *Bus) FencedSetUsage(ctx context.Context, token, agent string, snap UsageSnapshot) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent")
	}
	row, err := broker.ObjectOf(snap)
	if err != nil {
		return err
	}
	row["ts"] = broker.Now()
	err = b.fenced(ctx, token, broker.Change{
		Guards: []broker.Guard{broker.FieldPresent(servicesKey, ServicesInstalledField)},
		Writes: []broker.Write{broker.Put(usageKey, broker.T(agent), row.JSON())},
	})
	if failed(err, 1) {
		return ErrProjectNotInstalled
	}
	return err
}

// Usage returns agent → latest usage snapshot. Unparseable fields are skipped.
func (b *Bus) Usage(ctx context.Context) (map[string]UsageSnapshot, error) {
	return readRows[UsageSnapshot](ctx, b, usageKey)
}

// SetBudget overwrites a provider's account budget in the {project}:budget hash.
func (b *Bus) SetBudget(ctx context.Context, provider string, snap BudgetSnapshot) error {
	if !ValidName(provider) {
		return fmt.Errorf("invalid provider %q", provider)
	}
	snap.Provider = provider
	return setRow(ctx, b, budgetKey, provider, snap)
}

// Budgets returns provider → latest account budget. Unparseable fields are skipped.
func (b *Bus) Budgets(ctx context.Context) (map[string]BudgetSnapshot, error) {
	return readRows[BudgetSnapshot](ctx, b, budgetKey)
}

// idList returns the per-key cursor IDs in the same order as keys (XREAD wants
// all keys followed by all IDs).
func idList(keys []string, ids map[string]string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = ids[k]
	}
	return out
}

// toStringMap narrows redis stream field values (interface{}) to strings.
func toStringMap(v map[string]interface{}) map[string]string {
	out := make(map[string]string, len(v))
	for k, val := range v {
		if s, ok := val.(string); ok {
			out[k] = s
		}
	}
	return out
}

// HumanCmd is a directive written by a person from busmon: the entry carries
// human=yes, so agents (subscribe's "human") and every busmon tell it apart
// from an agent's directive. It wakes the target like any addressed entry.
func (b *Bus) HumanCmd(ctx context.Context, from, target, command string) (string, error) {
	if !ValidName(from) {
		return "", fmt.Errorf("invalid sender %q", from)
	}
	return b.cmd(ctx, from, target, CmdDirective, "", command, map[string]interface{}{"human": "yes"})
}

// TypedCmd is a directive the person typed in busmon: HumanCmd's entry plus
// typed=yes, the mark person-memory reads as the person's own words (spec
// 2026-11-21-person-memory-design §4.3.1). Only busmon's input line and
// compose window write it; a text agentbus composes in the person's name
// goes through HumanCmd.
func (b *Bus) TypedCmd(ctx context.Context, from, target, command string) (string, error) {
	if !ValidName(from) {
		return "", fmt.Errorf("invalid sender %q", from)
	}
	return b.TypedCmdIntent(ctx, from, target, command, "", "")
}

// HumanClose answers a cmd thread on a person's behalf to close it: a reply
// (human=yes) on ref, addressed to whoever opened the thread, that never
// wakes anyone. The thread's history stays; it is no longer open.
func (b *Bus) HumanClose(ctx context.Context, from, target, ref, message string) (string, error) {
	if !ValidName(from) {
		return "", fmt.Errorf("invalid sender %q", from)
	}
	if ref == "" {
		return "", fmt.Errorf("no thread to close")
	}
	return b.cmd(ctx, from, target, CmdReply, ref, message, map[string]interface{}{"human": "yes", "wake": "no"})
}

// PersonNotice is a person's own CLI telling them something they must act
// on (for=person: busmon marks it unread), e.g. a suspend that could not be
// cancelled cleanly.
func (b *Bus) PersonNotice(ctx context.Context, from, message string) (string, error) {
	if !ValidName(from) {
		return "", fmt.Errorf("invalid sender %q", from)
	}
	return b.add(ctx, "notify", map[string]interface{}{"from": from, "message": message, "human": "yes", "for": ForPerson})
}

// TypedNotify is a broadcast the person typed in busmon (human=yes,
// typed=yes): nobody reads it and nothing wakes for it, which busmon says
// before sending one.
func (b *Bus) TypedNotify(ctx context.Context, from, message string) (string, error) {
	if !ValidName(from) {
		return "", fmt.Errorf("invalid sender %q", from)
	}
	return b.add(ctx, "notify", map[string]interface{}{"from": from, "message": message, "human": "yes", "typed": "yes"})
}

// addressees is a report's "to" field with every part that is no valid name
// dropped: a reader shows it, so a hand-written field never carries a
// control sequence there.
func addressees(raw string) string {
	var out []string
	for _, t := range strings.Split(raw, ",") {
		if ValidName(t) {
			out = append(out, t)
		}
	}
	return strings.Join(out, ",")
}
