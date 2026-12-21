package codeintel

// A call's outcome, for the counters (code-intel-finish G3): answered,
// no-symbol, or refused:<reason>, reason one of Reasons. The bus keeps one
// field per agent, tool and outcome, so the words are a closed set: never
// the refusal's text.
const (
	OutcomeAnswered = "answered"
	OutcomeNoSymbol = "no-symbol" // the symbol named, or at the position, does not exist
	OutcomeRefused  = "refused:"
	// ToolUnknown is how a call to a tool the relay does not offer is
	// counted: the client's name never reaches the key.
	ToolUnknown = "unknown"
)

// Reasons are the refusals' words: the relay's own checks, in its order,
// then the pool's.
var Reasons = []string{
	"identity", // the launch is not verified
	"tool",     // a tool this role is not offered
	"args",     // the arguments' shape
	"worktree", // the path is in no worktree, or the list is unreadable
	"revision", // the worktree's revision unreadable
	"owner",    // a rename outside the agent's own task worktree
	"no-backend",
	"position", // the file or the position, checked before any backend
	"memory",   // the memory guard refused the start
	"start",    // the backend did not start
	"query",    // the backend has no such request, or the symbol is ambiguous
	"backend",  // the backend answered an error, or failed
}

// noSymbol is the refusal of a symbol that does not exist: counted as
// no-symbol, not as a refusal.
type noSymbol string

func (n noSymbol) Error() string { return string(n) }

// refuseAs is a refusal counted under reason.
func refuseAs(reason, text string) result {
	r := refuse(text)
	r.outcome = OutcomeRefused + reason
	return r
}
