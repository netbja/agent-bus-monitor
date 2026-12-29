package bus

import (
	"context"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
)

// A follow profile's two records (model-follow §4, §7; step 3). Both are
// hashes keyed by the profile, read together by the launch:
//   - {p}:modelyes:<profile> = id, floor, by, at, said: the person's typed
//     yes to a proposal, bound to the floor it was made over; busmon's typed
//     dialog writes it (step 4), and only busmon and admin may (aclPersonOnly);
//   - {p}:modelfollow:<profile> = id, floor, base: the last followed id,
//     written by the launch on followed; agent-writable, so its reader (the
//     rolecfg decision) ignores any record the rule would not have followed.
// Nothing here judges a record: the decision does, against today's floor.

// ModelYes is the part of {p}:modelyes:<profile> the decision reads.
type ModelYes struct {
	ID, Floor string
}

// ModelFollow is {p}:modelfollow:<profile>.
type ModelFollow struct {
	ID, Floor, Base string
}

// ModelYesKey is {p}:modelyes:<profile>.
func ModelYesKey(project, profile string) string { return project + ":modelyes:" + profile }

// ModelFollowKey is {p}:modelfollow:<profile>.
func ModelFollowKey(project, profile string) string { return project + ":modelfollow:" + profile }

func modelProfile(profile string) error {
	if !ValidName(profile) {
		return fmt.Errorf("model records: profile %q is not a name", profile)
	}
	return nil
}

// ModelRecords reads profile's yes and followed id, nil for a record that
// is not there (no id field).
func (b *Bus) ModelRecords(ctx context.Context, profile string) (*ModelYes, *ModelFollow, error) {
	if err := modelProfile(profile); err != nil {
		return nil, nil, err
	}
	got, err := b.records(ctx, []broker.Read{
		broker.Fields(b.record(ModelYesKey(b.project, profile)), "id", "floor"),
		broker.Fields(b.record(ModelFollowKey(b.project, profile)), "id", "floor", "base"),
	})
	if err != nil {
		return nil, nil, err
	}
	var yes *ModelYes
	if v := got.Found[0].Fields; v["id"] != "" {
		yes = &ModelYes{ID: v["id"], Floor: v["floor"]}
	}
	var fol *ModelFollow
	if v := got.Found[1].Fields; v["id"] != "" {
		fol = &ModelFollow{ID: v["id"], Floor: v["floor"], Base: v["base"]}
	}
	return yes, fol, nil
}

// PutModelFollow records the id profile's launch followed, over its floor
// and base (§6: on followed only).
func (b *Bus) PutModelFollow(ctx context.Context, profile string, f ModelFollow) error {
	if err := modelProfile(profile); err != nil {
		return err
	}
	k := b.record(ModelFollowKey(b.project, profile))
	_, err := b.k.Apply(ctx, broker.Change{Writes: []broker.Write{
		broker.Put(k, broker.T("id"), broker.T(f.ID)), broker.Put(k, broker.T("floor"), broker.T(f.Floor)), broker.Put(k, broker.T("base"), broker.T(f.Base)),
	}})
	return err
}

// ModelFollowAudit is §6's line of a follow profile's launch: actor the
// role, target the profile; outcome is the decision's (followed, held,
// stale, fallback, refused), the entry's own refused only when the launch
// is (the audit's outcomes are ok, refused, failed); detail names it.
func ModelFollowAudit(role, profile, outcome, detail string) AuditEntry {
	o := AuditOK
	if outcome == "refused" {
		o = AuditRefused
	}
	return AuditEntry{Action: "model-follow", Actor: role, Target: profile, Outcome: o, Detail: detail}
}
