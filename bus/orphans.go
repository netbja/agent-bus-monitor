package bus

import (
	"context"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
)

// Orphan requests (cleaning-up-agents §8.3, §8.4, step 4b): the merge
// queue's pass closes a gone owner's request on the delivery link agentbus
// deliver recorded, and blocks a lost owner's request no link closes. Each
// write is one fenced script that re-checks what the pass read: the
// request's state and owner, the owner's registration in {p}:agents (pid,
// pid_start and ts, or still absent: a respawn between the read and the
// write is another owner) and, for a close, the link recorded.

// MergedOpenMark is the {p}:quota mark of §8.4's flag to master, its
// episode the head that merged: one directive per request and head.
func MergedOpenMark(task string) string { return "merged-open:" + task }

// OwnerRead is the owner's registration as the pass read it: absent, or
// its pid, the pid's start and the snapshot's ts.
type OwnerRead struct {
	Absent   bool
	PID      int
	PIDStart uint64
	TS       int64
}

// OwnerReadOf is the read of snaps' entry for owner.
func OwnerReadOf(snaps map[string]AgentSnapshot, owner string) OwnerRead {
	s, ok := snaps[owner]
	if !ok {
		return OwnerRead{Absent: true}
	}
	return OwnerRead{PID: s.PID, PIDStart: s.PIDStart, TS: s.TS}
}

func (o OwnerRead) args() []any {
	if o.Absent {
		return []any{"1", "0", "0", "0"}
	}
	return []any{"0", strconv.Itoa(o.PID), strconv.FormatUint(o.PIDStart, 10), strconv.FormatInt(o.TS, 10)}
}

// ownerLua: same_owner(key, owner, i) is whether {p}:agents' entry for owner
// is still the one ARGV[i..i+3] read (absent, pid, pid_start, ts).
// pid_start is compared as its digits, never through cjson's float (a macOS
// start has 16 digits).
const ownerLua = `
local function same_owner(key,owner,i)
 local sraw=redis.call('HGET',key,owner)
 if ARGV[i]=='1' then return not sraw end
 if not sraw then return false end
 local ok,s=pcall(cjson.decode,sraw)
 if not ok or type(s)~='table' then return false end
 local start=string.match(sraw,'"pid_start":(%d+)[,}]') or '0'
 return tostring(s.pid or 0)==ARGV[i+1] and start==ARGV[i+2] and string.format('%.0f',tonumber(s.ts) or 0)==ARGV[i+3]
end
`

// requestMergedDeliveryScript: KEYS lease, board, events, audit, agents.
// ARGV token, task, state, owner, the owner read (5-8), pr, head, base,
// events maxlen, then the audit block (13-24).
var requestMergedDeliveryScript = redis.NewScript(auditLua + ownerLua + `
if redis.call('GET',KEYS[1])~=ARGV[1] then return 'not-holder' end
local raw=redis.call('HGET',KEYS[2],ARGV[2]);if not raw then return '' end
local e=cjson.decode(raw);local r=e.request
if type(r)~='table' or e.state~=ARGV[3] or r.target~=ARGV[4] or r.review_more then return '' end
local d=r.delivered
if type(d)~='table' or d.head~=ARGV[10] or tostring(tonumber(d.pr) or 0)~=ARGV[9] or d.base~=ARGV[11] then return '' end
if not same_owner(KEYS[5],ARGV[4],5) then return '' end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
local c={head=ARGV[10],base=ARGV[11],via='delivery',owner_gone=true,from=ARGV[3]}
if tonumber(ARGV[9])>0 then c.pr=tonumber(ARGV[9]) end
r.closed_on_merge=c
r.responded_at=now
e.state='done'
e.updated=math.floor(now/1000)
redis.call('HSET',KEYS[2],ARGV[2],cjson.encode(e))
redis.call('XADD',KEYS[3],'MAXLEN','~',ARGV[12],'*','kind','request-merged','agent',ARGV[4],'term','','by','dispatch','detail',ARGV[2]..' delivery '..ARGV[10])
audit_fenced(KEYS[4],13,'')
return 'closed'`)

// FencedRequestMergedDelivery closes task, owned by owner, on its delivery
// link l, which merged (§8.3: the pass judged its pull request, or its head
// in local mode), its owner gone. It writes nothing, and says false, when
// the request is no longer in state, owned by owner, without review_more
// and holding l, or when the owner's registration is no longer read. It
// writes closed_on_merge {head, base, via: delivery, pr, owner_gone, from}, done,
// responded_at from TIME, one request-merged event and no reply.
func (b *Bus) FencedRequestMergedDelivery(ctx context.Context, token, task, state, owner string, read OwnerRead, l DeliveredLink) (bool, error) {
	if !ValidName(task) || !ValidName(owner) || !ValidHead(l.Head) || l.Base == "" || l.PR < 0 || (state != "accepted" && state != "review") {
		return false, fmt.Errorf("request merged: invalid task, owner, state or link")
	}
	line := fencedAudit(AuditEntry{Action: "merge", Actor: "dispatch", Target: task, Outcome: AuditOK,
		Detail: fmt.Sprintf("head %s into %s, request %s closed, its owner %s gone (delivery, PR #%d)", l.Head[:8], l.Base, task, owner, l.PR)})
	args := append([]any{token, task, state, owner}, read.args()...)
	args = append(args, strconv.Itoa(l.PR), l.Head, l.Base, eventsMaxLen)
	args = append(args, line...)
	v, err := requestMergedDeliveryScript.Run(ctx, b.r, []string{DispatchKey(b.project), BoardKey(b.project), EventsKey(b.project), AuditKey(b.project), AgentsKey(b.project)}, args...).Text()
	switch {
	case err == redis.Nil:
		return false, nil
	case err != nil:
		return false, err
	case v == "not-holder":
		return false, ErrNotHolder
	}
	return v == "closed", nil
}

// requestOrphanedScript: KEYS lease, board, events, agents. ARGV token,
// task, state, owner, the owner read (5-8), reason, events maxlen, the
// link read (11-14: '1' when none, then pr, head, base).
var requestOrphanedScript = redis.NewScript(ownerLua + `
if redis.call('GET',KEYS[1])~=ARGV[1] then return 'not-holder' end
local raw=redis.call('HGET',KEYS[2],ARGV[2]);if not raw then return '' end
local e=cjson.decode(raw);local r=e.request
if type(r)~='table' or e.state~=ARGV[3] or r.target~=ARGV[4] then return '' end
if not same_owner(KEYS[4],ARGV[4],5) then return '' end
local d=r.delivered
if ARGV[11]=='1' then
 if type(d)=='table' then return '' end
elseif type(d)~='table' or tostring(tonumber(d.pr) or 0)~=ARGV[12] or d.head~=ARGV[13] or d.base~=ARGV[14] then return '' end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
e.state='blocked'
r.blocked_reason='owner lost: '..ARGV[9]
e.updated=math.floor(now/1000)
redis.call('HSET',KEYS[2],ARGV[2],cjson.encode(e))
redis.call('XADD',KEYS[3],'MAXLEN','~',ARGV[10],'*','kind','request-orphaned','agent',ARGV[4],'term','','by','dispatch','detail',ARGV[2]..' '..ARGV[9])
return 'blocked'`)

// FencedRequestOrphaned blocks task, owned by owner (lost, §8.4), with
// blocked_reason "owner lost: <reason>": never closed by guess. It writes
// no blocked cmd entry (master hears of it in the lost agent's notice) and
// one request-orphaned event; nothing, and false, when the request, the
// owner's registration or its delivery link (link, nil for none) changed
// since the read: a link agentbus deliver records meanwhile is judged at
// the next pass, never left in a block no pass reopens (reviewer-codex on
// 4b). The owner's request accept resumes it.
func (b *Bus) FencedRequestOrphaned(ctx context.Context, token, task, state, owner string, read OwnerRead, link *DeliveredLink, reason string) (bool, error) {
	if !ValidName(task) || !ValidName(owner) || reason == "" || (state != "accepted" && state != "review") {
		return false, fmt.Errorf("request orphaned: invalid task, owner, state or reason")
	}
	args := append([]any{token, task, state, owner}, read.args()...)
	args = append(args, reason, eventsMaxLen)
	if link == nil {
		args = append(args, "1", "0", "", "")
	} else {
		args = append(args, "0", strconv.Itoa(link.PR), link.Head, link.Base)
	}
	v, err := requestOrphanedScript.Run(ctx, b.r, []string{DispatchKey(b.project), BoardKey(b.project), EventsKey(b.project), AgentsKey(b.project)}, args...).Text()
	switch {
	case err == redis.Nil:
		return false, nil
	case err != nil:
		return false, err
	case v == "not-holder":
		return false, ErrNotHolder
	}
	return v == "blocked", nil
}
