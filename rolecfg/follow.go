package rolecfg

import (
	"context"
	"fmt"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/models"
)

// Profiles that follow their model's line (model-follow §4, §5; step 2):
// the accepted model from the floor and the two records, and what a launch
// runs from the table. The decision is pure; the launch reads the records
// from the project's bus and writes the audit line and the modelfollow
// record there (step 3, launch.go's followLaunch).

// ModelYes is {p}:modelyes:<profile>: the person's typed yes to a
// proposal, bound to the floor it was made over (§4 input 2).
type ModelYes = bus.ModelYes

// ModelFollow is {p}:modelfollow:<profile>: the last followed id, bound to
// the floor and base it was followed from (§4 input 3).
type ModelFollow = bus.ModelFollow

// FollowRecords are a profile's two records; nil for none.
type FollowRecords struct {
	Yes    *ModelYes
	Follow *ModelFollow
}

// FollowOutcome is §6's audit outcome; "" when nothing moved.
type FollowOutcome string

const (
	FollowFollowed FollowOutcome = "followed"
	FollowHeld     FollowOutcome = "held"
	FollowStale    FollowOutcome = "stale"
	FollowFallback FollowOutcome = "fallback"
	FollowRefused  FollowOutcome = "refused"
)

// FollowDecision is what a launch of a follow profile does: Run, the id it
// runs ("" on fallback or refused); Base and Accepted, §4's; Proposal, the
// line-newer id a person may confirm; Detail, the audit line's; Record, the
// modelfollow record to write (on followed only).
type FollowDecision struct {
	Run, Base, Accepted, Proposal string
	Outcome                       FollowOutcome
	Detail                        string
	Record                        *ModelFollow
}

// DecideFollow is §4 and §5 for a profile whose floor is floor at provider:
// base is a valid yes (made over today's floor, well-formed), else the
// floor; accepted is a valid followed id (today's floor and base, and it
// follows the base), else the base. A record that does not hold is
// ignored, so a planted one names only what the rule would follow anyway.
// A table that cannot say (nil, failed, old) runs the accepted id: stale.
// hasFallback says the role has a fallback profile, for a gone accepted id
// with nothing that follows it.
func DecideFollow(floor string, rec FollowRecords, tbl *models.Table, provider string, hasFallback bool, now time.Time) FollowDecision {
	d := FollowDecision{Base: floor}
	if y := rec.Yes; y != nil && y.Floor == floor && models.WellFormed(y.ID, floor) {
		d.Base = y.ID
	}
	d.Accepted = d.Base
	if f := rec.Follow; f != nil && f.Floor == floor && f.Base == d.Base && models.Follows(d.Base, f.ID) {
		d.Accepted = f.ID
	}
	a := d.Accepted
	var fol models.Follow
	fresh := false
	var p *models.Provider
	if tbl != nil {
		fol, fresh = tbl.Follow(provider, a, now)
		p, _ = tbl.Fresh(provider, now)
	}
	if !fresh {
		d.Run, d.Outcome, d.Detail = a, FollowStale, "stale: ran "+a
		return d
	}
	d.Proposal = fol.Proposal
	_, listed := p.Find(a)
	gone := !listed && !p.Partial
	switch {
	case fol.Follows != "":
		d.Run, d.Outcome, d.Detail = fol.Follows, FollowFollowed, a+" → "+fol.Follows
		if gone {
			d.Detail += " (" + a + " gone)"
		}
		d.Record = &ModelFollow{ID: fol.Follows, Floor: floor, Base: d.Base}
	case !gone:
		d.Run = a
		if fol.Proposal != "" {
			d.Outcome, d.Detail = FollowHeld, fmt.Sprintf("held %s (%s: %s)", a, fol.Proposal, proposalWhy(a, fol.Proposal))
		}
	case a != d.Base && baseListed(p, d.Base):
		d.Run, d.Outcome, d.Detail = d.Base, FollowHeld, "held: "+a+" gone, ran "+d.Base
	default:
		d.Outcome = FollowRefused
		if hasFallback {
			d.Outcome = FollowFallback
		}
		d.Detail = string(d.Outcome) + ": " + a + " gone"
		if fol.Proposal != "" {
			d.Detail += ", only " + fol.Proposal + " listed"
		}
	}
	return d
}

func baseListed(p *models.Provider, id string) bool {
	_, ok := p.Find(id)
	return ok
}

// proposalWhy says what a proposal changes: a new generation, else a new
// codename (line-newer of the same generation never follows only then).
func proposalWhy(a, n string) string {
	pa, _ := models.SplitID(a)
	pn, _ := models.SplitID(n)
	if pa.Generation != pn.Generation {
		return "new generation"
	}
	return "new codename"
}

// ModelTable is the machine's model table, as a follow profile's launch and
// swap read it. Tests replace it.
var ModelTable = func() (*models.Table, error) {
	return models.Load(models.CachePath())
}

// ResolveFollow decides p's launch from the machine's table and rec, p's
// records: a table that cannot be read is one that cannot say (stale).
func ResolveFollow(p Profile, rec FollowRecords, hasFallback bool) FollowDecision {
	tbl, err := ModelTable()
	if err != nil {
		tbl = nil
	}
	return DecideFollow(p.Model, rec, tbl, p.Provider, hasFallback, time.Now())
}

// FollowStore is the project's bus as a follow profile's launch uses it
// (step 3): its records, and its trail. *bus.Bus is one.
type FollowStore interface {
	ModelRecords(ctx context.Context, profile string) (*bus.ModelYes, *bus.ModelFollow, error)
	PutModelFollow(ctx context.Context, profile string, f bus.ModelFollow) error
	AuditAfter(ctx context.Context, e bus.AuditEntry)
}

// OpenFollowStore opens project's bus for a follow profile's launch, and
// its close. Only a follow profile's launch opens it. Tests replace it.
var OpenFollowStore = func(project string) (FollowStore, func(), error) {
	r, err := bus.Connect("")
	if err != nil {
		return nil, nil, err
	}
	b, err := bus.Open(r, project)
	if err != nil {
		r.Close()
		return nil, nil, err
	}
	return b, func() { r.Close() }, nil
}

// followTimeout bounds each of a launch's reads and writes on the bus.
const followTimeout = 5 * time.Second

// StoreRecords reads a profile's records from st, none when st is nil or
// the read fails (the decision then starts from the floor): doctor's and
// swap's reader, as the launch's (ConfiguredModel).
func StoreRecords(ctx context.Context, st FollowStore) func(profile string) FollowRecords {
	return func(profile string) FollowRecords {
		rec, _ := readRecords(ctx, st, profile)
		return rec
	}
}

func readRecords(ctx context.Context, st FollowStore, profile string) (FollowRecords, error) {
	if st == nil {
		return FollowRecords{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, followTimeout)
	defer cancel()
	y, f, err := st.ModelRecords(ctx, profile)
	if err != nil {
		return FollowRecords{}, err
	}
	return FollowRecords{Yes: y, Follow: f}, nil
}

// AuditDetail is d's audit detail: its Detail, which names the outcome
// first; a followed one is only "a → c", so it is said.
func (d FollowDecision) AuditDetail() string {
	if d.Outcome == FollowFollowed {
		return string(FollowFollowed) + " " + d.Detail
	}
	return d.Detail
}

// ConfiguredModel is what a launch of role on p would run now, read from
// tbl (nil: a table that cannot say), so doctor and swap judge what the
// launch decides (foureyes r1 F1): the profile it runs, its Model the id:
// a pinned model as declared; a tier resolved within its family; a follow
// profile's decision from its records; on its fallback
// outcome, the role's first fallback profile (its provider too), decided
// with no fallback of its own. An empty Model with why when the launch
// would run none (a tier the table cannot resolve, a refused follow).
// recs are a profile's records, as the launch reads them (nil: none).
func (m *Manifest) ConfiguredModel(role string, p Profile, tbl *models.Table, now time.Time, recs func(profile string) FollowRecords) (Profile, string) {
	return m.configuredModel(role, p, tbl, now, recs, true)
}

func (m *Manifest) configuredModel(role string, p Profile, tbl *models.Table, now time.Time, recs func(string) FollowRecords, mayFall bool) (Profile, string) {
	switch {
	case p.Tier != "":
		p.Model = ""
		if tbl != nil {
			if r, ok := tbl.ResolveFamily(p.Provider, p.Tier, p.Family, now); ok {
				p.Model = r.ID
				return p, ""
			}
		}
		return p, "the model table cannot resolve tier " + p.Tier
	case p.Follow != "":
		fallbacks := m.Fallbacks(role)
		var rec FollowRecords
		if recs != nil {
			rec = recs(p.Profile)
		}
		d := DecideFollow(p.Model, rec, tbl, p.Provider, mayFall && len(fallbacks) > 0, now)
		p.Model = d.Run
		if d.Run != "" {
			return p, ""
		}
		if d.Outcome == FollowFallback {
			fb, err := m.ResolveWith(role, fallbacks[0])
			if err != nil {
				return p, err.Error()
			}
			return m.configuredModel(role, fb, tbl, now, recs, false)
		}
		return p, d.Detail
	}
	return p, ""
}
