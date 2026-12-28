package bus

import (
	"context"
	"errors"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The inbox fill (reviewer-acl-user §2, §3, PR 2b): a reviewer's ACL user
// may not consume {p}:cmd (an ACL cannot restrict a group name: it could
// read and ack master's group), so the relay copies each {p}:cmd entry
// addressed to the role into {p}:inbox:<role>, which only its owner
// consumes. Each copy carries the cmd entry's id as cmd_id: the next fill
// resumes after the last one, and the owner's delivery marks are copied
// back to the request by it. Every copy is fenced by the dispatcher's lease
// and re-checks the inbox's last cmd_id, so an entry is copied once.

// InboxMaxLen caps an inbox as {p}:cmd is capped.
const InboxMaxLen = streamMaxLen

// inboxBatch bounds one fill's read of {p}:cmd.
const inboxBatch = 200

// errInboxMoved: the inbox's last copy is not the one this fill read; the
// next pass reads again.
var errInboxMoved = errors.New("relay: the inbox moved since it was read")

// FillInbox copies role's {p}:cmd entries after scanned (the last cmd id
// the caller examined; "" from the inbox's last copy) into its inbox, under
// the lease token. It returns the last cmd id examined and the number
// copied; ErrNotHolder without the lease, nothing written.
func (b *Bus) FillInbox(ctx context.Context, token, role, scanned string) (string, int, error) {
	if !ValidName(role) {
		return scanned, 0, fmt.Errorf("relay: invalid role %q", role)
	}
	got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.Tail(inboxKey(role)), broker.Reader(cmdKey, role), broker.Tail(cmdKey))
	if err != nil {
		return scanned, 0, err
	}
	inbox := got.Found[1]
	switch {
	case !leaseIs(got.Found[0], token):
		return scanned, 0, ErrNotHolder
	case inbox.Last != nil && !validStreamID(inbox.Last.Fields["cmd_id"]):
		return scanned, 0, fmt.Errorf("relay: %s's last inbox entry %s has no cmd_id", role, inbox.Last.ID)
	}
	from := scanned
	if inbox.Last != nil && (from == "" || idLess(from, inbox.Last.Fields["cmd_id"])) {
		from = inbox.Last.Fields["cmd_id"]
	}
	if from == "" {
		from = inboxStart(got.Found[2], got.Found[3])
	}
	es, err := b.k.Read(ctx, broker.ReadRequest{After: []broker.From{{Journal: cmdKey, ID: from}}, Limit: inboxBatch})
	if err != nil {
		return scanned, 0, err
	}
	if len(es) == 0 {
		return from, 0, nil
	}
	n, err := b.copyToInbox(ctx, token, role, inbox.Rev, es)
	if err != nil {
		return scanned, 0, err
	}
	return es[len(es)-1].ID, n, nil
}

// inboxStart is where an empty inbox begins: after the last entry of {p}:cmd that
// the role's subscribe handed out, when it has a reader there (what it has not
// read yet is copied), else after the newest.
func inboxStart(reader, cmd broker.Found) string {
	switch {
	case reader.Cursor != "":
		return reader.Cursor
	case cmd.Last != nil:
		return cmd.Last.ID
	}
	return "0-0"
}

// copyToInbox appends those of es (cmd entries) addressed to role to its inbox,
// while the inbox is still at rev, else errInboxMoved.
func (b *Bus) copyToInbox(ctx context.Context, token, role string, rev broker.Rev, es []broker.Entry) (int, error) {
	k := inboxKey(role)
	var copies []broker.Write
	for _, e := range es {
		if e.Fields["target"] == role {
			e.Fields["cmd_id"] = e.ID
			copies = append(copies, appendActivity(k, e.Fields))
		}
	}
	if len(copies) == 0 {
		return 0, nil
	}
	err := b.fenced(ctx, token, broker.Change{Guards: []broker.Guard{broker.Unchanged(k, rev)}, Writes: copies})
	if errors.Is(err, broker.ErrConflict) {
		return 0, errInboxMoved
	}
	if err != nil {
		return 0, err
	}
	return len(copies), nil
}
