package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/redis/go-redis/v9"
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

// lastInboxCopy is the cmd_id of role's newest inbox entry, "" for an empty
// inbox.
func (b *Bus) lastInboxCopy(ctx context.Context, role string) (string, error) {
	es, err := b.r.XRevRangeN(ctx, InboxKey(b.project, role), "+", "-", 1).Result()
	if err != nil || len(es) == 0 {
		return "", err
	}
	id, _ := es[0].Values["cmd_id"].(string)
	if !validStreamID(id) {
		return "", fmt.Errorf("relay: %s's last inbox entry %s has no cmd_id", role, es[0].ID)
	}
	return id, nil
}

// inboxStart is where an empty inbox begins: after the role's subscribe
// group's last read on {p}:cmd when it has one (what it has not read yet is
// copied), else after the stream's newest entry.
func (b *Bus) inboxStart(ctx context.Context, role string) (string, error) {
	stream := StreamKey(b.project, "cmd")
	groups, err := b.r.XInfoGroups(ctx, stream).Result()
	if err != nil && !strings.Contains(err.Error(), "no such key") {
		return "", err
	}
	for _, g := range groups {
		if g.Name == role {
			return g.LastDeliveredID, nil
		}
	}
	es, err := b.r.XRevRangeN(ctx, stream, "+", "-", 1).Result()
	if err != nil {
		return "", err
	}
	if len(es) == 0 {
		return "0-0", nil
	}
	return es[0].ID, nil
}

// FillInbox copies role's {p}:cmd entries after scanned (the last cmd id
// the caller examined; "" from the inbox's last copy) into its inbox, under
// the lease token. It returns the last cmd id examined and the number
// copied; ErrNotHolder without the lease, nothing written.
func (b *Bus) FillInbox(ctx context.Context, token, role, scanned string) (string, int, error) {
	if !ValidName(role) {
		return scanned, 0, fmt.Errorf("relay: invalid role %q", role)
	}
	last, err := b.lastInboxCopy(ctx, role)
	if err != nil {
		return scanned, 0, err
	}
	from := last
	if scanned != "" && (from == "" || idLess(from, scanned)) {
		from = scanned
	}
	if from == "" {
		if from, err = b.inboxStart(ctx, role); err != nil {
			return scanned, 0, err
		}
	}
	es, err := b.r.XRangeN(ctx, StreamKey(b.project, "cmd"), "("+from, "+", inboxBatch).Result()
	if err != nil {
		return scanned, 0, err
	}
	if len(es) == 0 {
		return from, 0, nil
	}
	var mine []redis.XMessage
	for _, e := range es {
		if t, _ := e.Values["target"].(string); t == role {
			mine = append(mine, e)
		}
	}
	n, err := b.copyToInbox(ctx, token, role, last, mine)
	if err != nil {
		return scanned, 0, err
	}
	return es[len(es)-1].ID, n, nil
}

// fillInbox: KEYS[1] the lease, KEYS[2] the inbox; ARGV[1] the token,
// ARGV[2] the cmd_id of the inbox's last entry as read ("" empty), ARGV[3]
// the cap, ARGV[4] the copies (JSON lists of field, value). The inbox's
// last cmd_id must still be ARGV[2], else "moved".
var fillInbox = redis.NewScript(fenceCheck + `
local last = redis.call('XREVRANGE', KEYS[2], '+', '-', 'COUNT', 1)
local had = ''
if #last > 0 then
  local f = last[1][2]
  for i = 1, #f, 2 do if f[i] == 'cmd_id' then had = f[i + 1] end end
end
if had ~= ARGV[2] then return 'moved' end
local n = 0
for _, fv in ipairs(cjson.decode(ARGV[4])) do
  redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[3], '*', unpack(fv))
  n = n + 1
end
return n`)

// copyToInbox appends es (cmd entries) to role's inbox when its last
// cmd_id is still last.
func (b *Bus) copyToInbox(ctx context.Context, token, role, last string, es []redis.XMessage) (int, error) {
	copies := make([][]string, 0, len(es))
	for _, e := range es {
		fields := make([]string, 0, len(e.Values))
		for f := range e.Values {
			if f != "cmd_id" {
				fields = append(fields, f)
			}
		}
		sort.Strings(fields)
		fv := []string{"cmd_id", e.ID}
		for _, f := range fields {
			fv = append(fv, f, fmt.Sprint(e.Values[f]))
		}
		copies = append(copies, fv)
	}
	if len(copies) == 0 {
		// Nothing to copy: still fenced, so a dispatcher without the lease
		// learns it here too.
		held, err := b.HoldsDispatch(ctx, token)
		if err != nil {
			return 0, err
		}
		if !held {
			return 0, ErrNotHolder
		}
		return 0, nil
	}
	raw, err := json.Marshal(copies)
	if err != nil {
		return 0, err
	}
	res, err := fillInbox.Run(ctx, b.r, []string{DispatchKey(b.project), InboxKey(b.project, role)}, token, last, InboxMaxLen, string(raw)).Result()
	if err := notHolder(err); err != nil {
		return 0, err
	}
	if res == "moved" {
		return 0, errInboxMoved
	}
	n, ok := res.(int64)
	if !ok {
		return 0, fmt.Errorf("relay: inbox fill answered %v", res)
	}
	return int(n), nil
}
