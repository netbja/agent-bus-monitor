package bus

import (
	"context"
	"fmt"
	"os"
	"strconv"

	"github.com/netbja/agent-bus-monitor/config"
)

// CapKind is a body's cap (context-economy §7.1): bus.cap_<kind>, in bytes
// of UTF-8, below the hard limits (CmdMaxRunes, bus.report_full_max).
type CapKind string

const (
	CapChallenge CapKind = "challenge" // challenge
	CapVerdict   CapKind = "verdict"   // verdict: the cmd and the ledger's text
	CapReport    CapKind = "report"    // a report's full text
	CapDirective CapKind = "directive" // cmd, request send, reply
)

// CapWarn receives the line CheckBody warns: agentbus prints it on stderr;
// nil (busmon, the services) prints nothing. Set once at start.
var CapWarn func(line string)

type composedKey struct{}

// Composed marks ctx as carrying a text agentbus composes itself (a notice,
// a resume, a delivery record): never capped (§7.1). The code path that
// composes sets it; no field or name a caller passes does.
func Composed(ctx context.Context) context.Context {
	return context.WithValue(ctx, composedKey{}, true)
}

func isComposed(ctx context.Context) bool {
	v, _ := ctx.Value(composedKey{}).(bool)
	return v
}

// CheckBody measures body against kind's cap, label naming the type in the
// line. person is true only on the code paths that write the person's own
// entry (human=yes), and a composed ctx is exempt too. Under bus.caps = warn
// (step 4) a body past its cap is sent and CapWarn gets one line; the error is
// for enforce, which step 8 adds.
func CheckBody(ctx context.Context, kind CapKind, label, body string, person bool) error {
	if person || isComposed(ctx) {
		return nil
	}
	r := config.Resolver{Getenv: os.Getenv, Files: capFiles()}
	if r.String("bus.caps") == "off" {
		return nil
	}
	limit := r.Int("bus.cap_" + string(kind))
	if n := len(body); n > limit && CapWarn != nil {
		CapWarn(fmt.Sprintf("%s: %s bytes, over the %s cap (bus.cap_%s). Put lists and logs in a report or a file and name it.",
			label, GroupThousands(n), GroupThousands(limit), kind))
	}
	return nil
}

// GroupThousands writes n with a comma every three digits: 5,120.
func GroupThousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// cmdCaps are the cmd types a cap applies to (§7.1). An escalation, a
// blocked or complete notice and an ask are not: agentbus composes the
// first three, and an ask's definition has its own limits.
var cmdCaps = map[string]CapKind{
	CmdChallenge: CapChallenge, CmdVerdict: CapVerdict, CmdDirective: CapDirective, CmdReply: CapDirective,
}
