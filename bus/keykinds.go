package bus

import (
	"strings"
	"time"
)

// KeyClass is what a backup does with a project key (backup spec, "Record
// keys and runtime keys"): a record is restored, a runtime key is archived
// but restored only with --with-runtime.
type KeyClass int

const (
	// KeyUnknown is a key under the project's prefix that bus/ never writes
	// (a foreign suffix on a shared broker): archived like a runtime key,
	// never restored by default.
	KeyUnknown KeyClass = iota
	KeyRecord
	KeyRuntime
)

func (c KeyClass) String() string {
	switch c {
	case KeyRecord:
		return "record"
	case KeyRuntime:
		return "runtime"
	}
	return "unknown"
}

// keyKinds classifies every key kind bus/ writes, "{p}:<kind>", a ":*" kind
// for a dynamic tail ("gate:*" is {p}:gate:<agent>).
// TestEveryWrittenKeyKindIsClassified fails on a kind written in bus/ and
// missing here, so a new key is classified when it is added.
//
// The leases, intents and observations (pilot, dispatch, conductor,
// receiver:*, armed:*, swap:*, observed, context, health:daily) all expire,
// so a backup skips them anyway; they are runtime for the day one does not.
// missionops and its results are the conductor's operator queue: replaying
// it would re-run old operations, so runtime.
var keyKinds = map[string]KeyClass{
	"status": KeyRecord, "report": KeyRecord, "notify": KeyRecord, "cmd": KeyRecord,
	"verdicts": KeyRecord, "board": KeyRecord, "asks": KeyRecord, "ideas": KeyRecord, "retros": KeyRecord, "retros:rejected": KeyRecord,
	"plan": KeyRecord, "plan:facts": KeyRecord, "plan:ignore": KeyRecord, "plan:unplanned": KeyRecord, "plan:next": KeyRecord, "plan:draft": KeyRecord, "gate:*": KeyRecord, "swaps": KeyRecord,
	"health": KeyRecord, "health:log": KeyRecord, "health:notes": KeyRecord, "quota:hist": KeyRecord,
	"change:*": KeyRecord, "missions:*": KeyRecord, "checks": KeyRuntime, // checks: each agent's last check-gate run (claude-bp §1.1)
	"resume": KeyRecord, // how each agent resumes: it must outlive a reboot (herdr exit 4.7)
	"park":   KeyRecord, // a parked agent resumes on demand (cleaning-up-agents §4): it outlives a reboot, as resume
	"events": KeyRecord, // the terminal timeline (herdr exit 6.5): history, like the activity streams
	// self-repair's crash loops and resets (step 7): a crash loop holds until a
	// person or master resets it, so it outlives a restore as the ledger does.
	"selfrepair": KeyRecord,
	// auto-pop (§4, §5.2): the person's hold must outlive a restore, and the
	// budget with it, or a restore would reset what an agent may cause.
	"pophold": KeyRecord, "autopop": KeyRecord,
	// the audit trail (audit spec §3): who did what, kept 90 days, survives a reset.
	"audit": KeyRecord,
	// a head master withdrew (master-idle §3.1): a decision, kept by a
	// restore so the guard does not ask again; pruned after 72 h.
	"mergequeue:dropped": KeyRecord,
	// the person's verbatim onboarding answers (onboarding §5.5): the words
	// outlive the cmd stream's roll; the architect writes them (init keep).
	"onboarding:answers": KeyRecord,
	// the person's merge yeses already used (merge-ready §6): kept by a
	// restore, so a used yes never passes twice; trimmed after a day.
	"merge:used": KeyRecord,
	// the proof of each typed merge yes (merge-ready §6): busmon's alone, a day.
	"mergeyes:*": KeyRuntime,
	// the guardrail proof beside a typed merge yes (claude-bp §2.2): busmon's alone, a day.
	"guardyes:*": KeyRuntime,
	// the proof of the person's typed yes to a drain ask (quiet-update-drain,
	// security F1): busmon's alone, kept while the drain is pending.
	"drainyes:*": KeyRuntime,
	// the proof of the person's typed yes to a code-intel install ask
	// (code-intel §10, step 3b): busmon's alone, the ask's retention.
	"installyes:*": KeyRuntime,
	// the proof of the person's typed yes to a retro row, with the digest of
	// the question shown (retro-peer-approval §6.4): busmon's alone, the
	// ask's retention.
	"retroyes:*": KeyRuntime,
	// master's open promotion and the proof of the person's typed yes to it
	// (busmon-future §6.2): master's and busmon's alone; a promotion is
	// proposed again after a restore, never carried.
	"promote:open": KeyRuntime, "promoteyes:*": KeyRuntime,
	// the asks whose promotion yes was used (promote-noperm): master's alone,
	// kept as long as the proof lives; runtime like the proof it stands for.
	"promote:used": KeyRuntime,
	// a follow profile's records (model-follow §4, §7): the person's typed yes
	// to a proposal (busmon's alone) and the id its launch last followed; a
	// restore keeps both, so a profile does not fall back to its floor.
	"modelyes:*": KeyRecord, "modelfollow:*": KeyRecord,
	// the concierge's (concierge §5.3, §5.4): the person's typed lines, the
	// remember proposals the person rejected, the entries pinned past the
	// stream's trim; busmon's alone (aclPersonOnly), kept by a restore.
	"person": KeyRecord, "rejected": KeyRecord, "person:pinned": KeyRecord,
	// the project's identity (project-lifecycle §2.1): a restored project is
	// the same project, and finds its archive.
	"project-id": KeyRecord,
	// which putting of it this is (project-admin §2.3): each restore draws its
	// own, so none ever comes back.
	"project-copy": KeyRuntime,
	// a restored project's mark (RestoredKey): what it says of the streams
	// holds after another restore too.
	"restored": KeyRecord,

	"losable":  KeyRuntime, // the merge-queue pass's finding (cleaning-up-agents §3.1 item 5): fresh for 15 min
	"services": KeyRuntime, "agents": KeyRuntime, "wake:*": KeyRuntime, "handoff": KeyRuntime,
	"checkback": KeyRuntime, // an agent's own reminder (master-idle §4): what is in flight now
	"run":       KeyRuntime, // the run budget's count (run-budget §2): a lost one starts a new run with a new baseline
	"held":      KeyRuntime, // what a held agent had (run-budget §4): beside {p}:quota's hold, which is runtime too
	"hostops":   KeyRuntime, // the relay's directives by id (herdr exit §4.2): accepted, then their outcome
	"quota":     KeyRuntime, "pause": KeyRuntime, "fallback": KeyRuntime, "usage": KeyRuntime,
	"budget": KeyRuntime, "tokens": KeyRuntime, "tokens:q15": KeyRuntime, "archive-id": KeyRuntime, "sessions": KeyRuntime, "doctor": KeyRuntime,
	"pilot": KeyRuntime, "dispatch": KeyRuntime, "conductor": KeyRuntime, "receiver:*": KeyRuntime,
	"armed:*": KeyRuntime, "outbox:*": KeyRuntime, "outbox:*:result": KeyRuntime, "inbox:*": KeyRuntime, "swap:*": KeyRuntime, "observed": KeyRuntime, "context": KeyRuntime,
	"health:daily": KeyRuntime, "notified": KeyRuntime, "mergequeue": KeyRuntime, "ci": KeyRuntime, "conflicts": KeyRuntime, "mergequeue:due": KeyRuntime, "mergequeue:said": KeyRuntime, "mergequeue:asked": KeyRuntime, "missionops": KeyRuntime, "missionops:results": KeyRuntime,
	// helpers: each agent's code-intel relay (code-intel §8), rewritten at its next start;
	// ciuse:<day>: its calls that day (code-intel-finish G3), kept 45 days by EXPIRE NX.
	"seen": KeyRuntime, "background:*": KeyRuntime, "bgtasks:*": KeyRuntime, "helpers": KeyRuntime, "ciuse:*": KeyRuntime,
	"reboot": KeyRuntime, // the dispatcher's verdict on this boot (reboot-resume §3): judged again after a restore
	// claude-bp §6: the CI history per head (history, like quota:hist: a
	// restore keeps it) and the mining window's start (a lost one starts a
	// new window).
	"cihist": KeyRecord, "mining": KeyRuntime,
}

// dayKinds are the kinds whose tail is a day, 2006-01-02, not a name.
var dayKinds = map[string]bool{"ciuse": true}

func validDay(s string) bool {
	_, err := time.Parse("2006-01-02", s) // two-digit month and day, a real date
	return err == nil
}

// ClassOf classifies key as project's: its class and the kind that matched
// ("" and KeyUnknown for a key not under "project:" or of no known kind). An
// exact kind wins over a ":*" one ("health:log" is not "health" nor a tail),
// and a ":*" kind takes one ValidName segment only ("gate:coder", never
// "gate:coder:x"), or for a day kind one UTC date ("ciuse:2026-12-21"), or for
// bgtasks an agent and its process ("bgtasks:coder:42-7").
func ClassOf(project, key string) (KeyClass, string) {
	rest, ok := strings.CutPrefix(key, project+":")
	if !ok || rest == "" {
		return KeyUnknown, ""
	}
	if c, ok := keyKinds[rest]; ok {
		return c, rest
	}
	// A tail is one segment, a valid name (an agent, a role, a change), as
	// bus/ writes it: a nested or malformed one is foreign (reviewer-codex).
	// A day kind's tail is a UTC date instead (dayKinds), a background tasks
	// record's an agent and its process (BgTasksKey).
	_, _, bg := ParseBgTasksKey(project, key)
	if head, tail, ok := strings.Cut(rest, ":"); ok && (ValidName(tail) || dayKinds[head] && validDay(tail) || bg) {
		if c, ok := keyKinds[head+":*"]; ok {
			return c, head + ":*"
		}
	}
	return KeyUnknown, ""
}
