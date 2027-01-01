// Package bus holds the shared conventions of the Agent Bus: connection,
// message sanitisation, and transport-neutral constants. Both the busmon TUI
// and the agentbus CLI import it so the conventions live in exactly one place.
// The Streams transport is in stream.go; this file holds only the primitives
// that survive the pub/sub cutover.
package bus

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/redis/go-redis/v9"
)

// Report kinds carried in the report stream "kind" field.
const (
	ReportNote = "note" // intentional, agent-authored report → relayed verbatim
	ReportAuto = "auto" // Stop-hook safety-net summary → LLM-gated (phase 2)
)

// ProtocolVersion is the bus wire-protocol version stamped on every subscribe
// JSON event (subEvent "v"). It labels the current subscribe contract as v1.
// Bump it ONLY on a breaking change to that contract — a field removed, renamed,
// or repurposed, or a change in an existing field's semantics. Additive fields
// within a version are non-breaking and must not bump it.
const ProtocolVersion = 1

// capFiles are the settings files the writers' caps read below the env: the
// process's config.toml, read per call so a writer follows the file without a
// restart. A test binary reads none, so the person's own file never changes a
// test (TestCapsReadConfigTOML replaces it).
var capFiles = func() []*config.File {
	if inTestBinary() {
		return nil
	}
	return []*config.File{config.Load(config.Path(os.Getenv), "config.toml")}
}

// inTestBinary is testing.Testing, a variable so a test can pin the real branch.
var inTestBinary = testing.Testing

// reportMaxLen resolves the report rune cap: AGENT_BUS_REPORT_MAX if it parses
// to a positive int, else config.toml's bus.report_max, else 500. Read per call so it stays
// settable from tests and per-process env.
func reportMaxLen() int {
	return config.Resolver{Getenv: os.Getenv, Files: capFiles()}.Int("bus.report_max")
}

// verdictMaxLen resolves the verdict-ledger cap: AGENT_BUS_VERDICT_MAX if it
// parses to a positive int, else config.toml's bus.verdict_max, else 10000. The ledger is the
// money-path audit trail, so it is capped far higher than the 1000-entry
// activity streams — low volume, but we keep ~all of it.
func verdictMaxLen() int {
	return config.Resolver{Getenv: os.Getenv, Files: capFiles()}.Int("bus.verdict_max")
}

var ValidStates = map[string]bool{
	"working": true, "idle": true, "blocked": true, "done": true,
	"waiting": true, // waiting for a person's decision: busmon rings for its open ask, and shows only its words without one
}

type silentLogger struct{}

func (silentLogger) Printf(context.Context, string, ...interface{}) {}

// The go-redis logger is global. Set it before any client goroutine exists;
// changing it on every Connect races with previously opened client pools.
func init() { redis.SetLogger(silentLogger{}) }

// Connect resolves a broker the way agent_bus.py does: REDIS_URL takes
// precedence, otherwise REDIS_HOST/PORT (defaults localhost:6380) with the
// password from REDIS_PASSWORD, else the password file (PasswordFile), else
// AgentBus2025!. A non-empty host overrides REDIS_HOST. It pings before
// returning so callers fail fast instead of inside the first command; on a host
// with native projects, which need no Redis, the others' Open does it.
func Connect(host string) (*Conn, error) {
	return ConnectContext(context.Background(), host)
}

// IsBrokerURL reports whether ConnectOptions reads host as a URL: the one test,
// so that whoever takes a URL from a person refuses the ones it would not see
// (redis.ParseURL takes unix:/path too).
func IsBrokerURL(host string) bool { return strings.Contains(host, "://") }

// ConnectOptions is how Connect resolves its broker, from getenv and host:
// REDIS_URL first, else host (or REDIS_HOST, else localhost) on REDIS_PORT
// (else 6380) with the password Connect uses. A host that is a URL
// (IsBrokerURL: agentbus --url) comes before REDIS_URL, without REDIS_PASSWORD
// (with broker.acl on, ConnectAsContext then logs in as the ACL user, whose
// password that broker is sent); it is a parameter, so that nothing puts it in the process
// environment, which the services keep. With another process's
// environment, it says which broker that process reaches (busmon
// --delete's backup must back up the broker it deletes from).
func ConnectOptions(getenv func(string) string, host string) (*redis.Options, error) {
	or := func(k, def string) string {
		if v := getenv(k); v != "" {
			return v
		}
		return def
	}
	url := getenv("REDIS_URL")
	if IsBrokerURL(host) {
		url = host // agentbus --url
	}
	if url != "" {
		opt, err := redis.ParseURL(url)
		if err != nil {
			return nil, err
		}
		opt.ContextTimeoutEnabled = true
		return opt, nil
	}
	if host == "" {
		host = or("REDIS_HOST", "localhost")
	}
	pw, err := resolvePassword(getenv)
	if err != nil {
		return nil, err
	}
	return &redis.Options{ContextTimeoutEnabled: true, Addr: host + ":" + or("REDIS_PORT", "6380"), Password: pw}, nil
}

// ConnectContext is Connect with its PING bounded by ctx (up-broker-ready: up
// gives a broker that is starting a budget, and a hung one must not outlast it).
func ConnectContext(ctx context.Context, host string) (*Conn, error) {
	return ConnectEnvContext(ctx, os.Getenv, host)
}

// ConnectEnvContext is ConnectContext with another process's environment: a
// unit's own settings name the broker that it serves (project-admin §2.3).
func ConnectEnvContext(ctx context.Context, getenv func(string) string, host string) (*Conn, error) {
	if host == "" && RedisOff(getenv) {
		return withoutRedis(getenv), nil
	}
	user, err := connectUser(ctx, getenv) // "" while broker.acl is off (step 4b)
	if err != nil {
		return nil, err
	}
	return connectAs(ctx, getenv, host, user)
}

// OpenEnv is ConnectEnvContext and Open for a caller that knows no broker:
// the project's bus, and what ends its connection.
func OpenEnv(ctx context.Context, getenv func(string) string, host, project string) (*Bus, func(), error) {
	r, err := ConnectEnvContext(ctx, getenv, host)
	if err != nil {
		return nil, nil, err
	}
	b, err := Open(r, project)
	if err != nil {
		r.Close()
		return nil, nil, err
	}
	return b, func() { r.Close() }, nil
}

// Address is the broker's, without its user and password.
func (b *Bus) Address() string {
	o := b.r.Options()
	if o.DB != 0 {
		return fmt.Sprintf("%s?db=%d", o.Addr, o.DB)
	}
	return o.Addr
}

// ConnectAsContext is ConnectContext logged in as user, an ACL user of
// broker-hardening step 4b, with the password of its own file
// (UserPasswordFile); "" is ConnectContext, the default user. A user with no
// password file is an error, never the default user instead.
func ConnectAsContext(ctx context.Context, host, user string) (*Conn, error) {
	return connectAs(ctx, os.Getenv, host, user)
}

func connectAs(ctx context.Context, getenv func(string) string, host, user string) (*Conn, error) {
	opt, err := ConnectOptions(getenv, host)
	if err != nil {
		return nil, err
	}
	given := opt.Password // the broker's own, before the ACL user's replaces it (Conn.given)
	if user != "" {
		path, read := UserPasswordFile(getenv, user), ReadPassword
		if project, role, ok := ParseReviewerUser(user); ok { // its own file alone, checked (reviewer-acl-user §5)
			path, read = ReviewerPasswordFile(getenv, project, role), ReadReviewerPassword
		}
		if path == "" {
			return nil, fmt.Errorf("broker user %q: no home for its password file", user)
		}
		pw, err := read(path)
		if err != nil {
			return nil, fmt.Errorf("broker user %q: %w (broker.acl is on: ./setup.sh acl on writes the users' passwords)", user, err)
		}
		opt.Username, opt.Password = user, pw
	}
	// Record the peer each connection reaches (PeerAddr), dialing with
	// go-redis's own dialer over opt. NewClient clones opt and sets its
	// defaults on the clone, which this dialer never sees, so the dial
	// timeout default is set here first: over TCP the pool's per-attempt
	// context would bound the dial anyway, but a TLS dial ignores it. The
	// dialer is complete before NewClient, which may dial at once (a pool
	// with min_idle_conns dials from its own goroutines).
	if opt.DialTimeout == 0 {
		opt.DialTimeout = 5 * time.Second // go-redis's own default
	}
	rec := &atomic.Value{}
	if opt.Dialer == nil {
		opt.Dialer = recordingDialer(rec, redis.NewDialer(opt))
	}
	client := redis.NewClient(opt)
	installACLRecorder(client) // a no-op unless built with -tags aclrecord (aclrecord.go)
	c := &Conn{r: client, given: given, peer: rec, native: nativeHostOf(getenv, host)}
	if c.native.any() {
		c.unasked = true
	} else if err := client.Ping(ctx).Err(); err != nil {
		client.Close()
		return nil, err
	}
	return c, nil
}

// SanitizeReportMessage strips control characters — the line-based `agentbus
// listen` consumer breaks on embedded newlines — collapses runs of whitespace,
// and truncates to the resolved cap so a report stays one bounded line.
func SanitizeReportMessage(s string) string {
	mapped := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	out := strings.Join(strings.Fields(mapped), " ")
	if max := reportMaxLen(); len([]rune(out)) > max {
		out = strings.TrimSpace(string([]rune(out)[:max])) + "…"
	}
	return out
}

// reportFullMax resolves the retained-full-text cap: AGENT_BUS_REPORT_FULL_MAX if
// it parses to a positive int, else config.toml's bus.report_full_max, else 8000. Read per call,
// mirroring reportMaxLen.
func reportFullMax() int {
	return config.Resolver{Getenv: os.Getenv, Files: capFiles()}.Int("bus.report_full_max")
}

// SanitizeReportFull is the fidelity-preserving companion to
// SanitizeReportMessage: it keeps newlines and tabs (multi-line structure
// survives) but maps every other control rune to a space (safe to print), does
// NOT collapse internal whitespace, and truncates to reportFullMax() runes with a
// trailing … . Stored in the report entry's `full` field, read by
// `agentbus reports <id>`.
func SanitizeReportFull(s string) string {
	mapped := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if max := reportFullMax(); len([]rune(mapped)) > max {
		mapped = strings.TrimSpace(string([]rune(mapped)[:max])) + "…"
	}
	return mapped
}

// MessageLimits describes this writer's limits; stream caps are approximate,
// not a time-based durability promise. The board has no automatic retention.
type MessageLimits struct {
	StreamEntries  int    `json:"stream_entries_approx"`
	VerdictEntries int    `json:"verdict_entries_approx"`
	PreviewRunes   int    `json:"preview_runes"`
	FullRunes      int    `json:"full_runes"`
	CmdRunes       int    `json:"cmd_runes"`
	BoardRetention string `json:"board_retention"`
}

const CmdMaxRunes = 65536

func Limits() MessageLimits {
	return MessageLimits{streamMaxLen, verdictMaxLen(), reportMaxLen(), reportFullMax(), CmdMaxRunes, "until explicit board drop or project deletion"}
}

// ValidateText rejects before publishing; no accepted full body is clipped.
func ValidateText(s string, max int) error {
	if !utf8.ValidString(s) {
		return fmt.Errorf("message is not valid UTF-8")
	}
	if n := utf8.RuneCountInString(s); n > max {
		return fmt.Errorf("message has %d runes; limit is %d (not published)", n, max)
	}
	return nil
}
