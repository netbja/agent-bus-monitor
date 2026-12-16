package bus

import (
	"context"
	"fmt"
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
	pipe := b.r.Pipeline()
	y := pipe.HMGet(ctx, ModelYesKey(b.project, profile), "id", "floor")
	f := pipe.HMGet(ctx, ModelFollowKey(b.project, profile), "id", "floor", "base")
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, nil, err
	}
	str := func(v any) string { s, _ := v.(string); return s }
	var yes *ModelYes
	if v := y.Val(); str(v[0]) != "" {
		yes = &ModelYes{ID: str(v[0]), Floor: str(v[1])}
	}
	var fol *ModelFollow
	if v := f.Val(); str(v[0]) != "" {
		fol = &ModelFollow{ID: str(v[0]), Floor: str(v[1]), Base: str(v[2])}
	}
	return yes, fol, nil
}

// PutModelFollow records the id profile's launch followed, over its floor
// and base (§6: on followed only).
func (b *Bus) PutModelFollow(ctx context.Context, profile string, f ModelFollow) error {
	if err := modelProfile(profile); err != nil {
		return err
	}
	return b.r.HSet(ctx, ModelFollowKey(b.project, profile), "id", f.ID, "floor", f.Floor, "base", f.Base).Err()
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
