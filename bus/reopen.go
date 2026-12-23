package bus

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"
)

// Reopen (cleaning-up-agents §8.5): request reopen, by master or the
// person, puts a request the merge queue closed back in the state it was
// closed from. Its closed_on_merge moves into reopened {closed_on_merge,
// by, person, at, reason}, with the link that closed it cleared so the
// next pass does not close it again on the same head: delivered, and a
// review's review_base (its branch kept, judged again at its next review).
// The WIP limit does not refuse it: a resume.

// reopenScript: KEYS board, cmd. ARGV task, by, reason, person ('1'),
// the id the history archive was asked for and its answer (empty: not asked).
var reopenScript = redis.NewScript(`
local raw=redis.call('HGET',KEYS[1],ARGV[1]);if not raw then return redis.error_reply('unknown request') end
local e=cjson.decode(raw);local r=e.request
if type(r)~='table' then return redis.error_reply('board task is not a tracked request') end
if ARGV[5]~='' and r.id~=ARGV[5] then return redis.error_reply('request replaced: '..ARGV[1]..' was sent again meanwhile; read it, then run it again') end
local c=r.closed_on_merge
if e.state~='done' or type(c)~='table' then return redis.error_reply('only a request closed on merge reopens: '..ARGV[1]..' is '..tostring(e.state)) end
if type(r.id)~='string' or (#redis.call('XRANGE',KEYS[2],r.id,r.id)==0 and ARGV[6]~='archived') then return redis.error_reply('request body missing (id '..tostring(r.id)..'); cannot reopen (cmd retention removed it: send the task again)') end
local from=c.from
if from==nil and (c.via==nil or c.via=='branch') then from='review' end
if from~='accepted' and from~='review' then return redis.error_reply('only a request closed on merge reopens: its closed-from state is not recorded') end
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
r.reopened={closed_on_merge=c,by=ARGV[2],at=now,reason=ARGV[3]}
if ARGV[4]=='1' then r.reopened.person=true end
r.closed_on_merge=nil;r.responded_at=nil;r.delivered=nil;r.review_base=nil
e.state=from
e.updated=math.floor(now/1000)
redis.call('HSET',KEYS[1],ARGV[1],cjson.encode(e))
return from`)

// ReopenRequest reopens task, closed on merge, by by (person: the person,
// --as); it returns the state restored. Refused on any other request: one
// not done, done by its owner or the body's loss, or reopened since (its
// close then moved into reopened); on one whose body neither the cmd stream
// nor the history archive holds (no accept could resume it, reviewer-codex); and without a
// reason.
func (b *Bus) ReopenRequest(ctx context.Context, task, by, reason string, person bool) (string, error) {
	if !ValidName(task) || !ValidName(by) {
		return "", fmt.Errorf("invalid task or name")
	}
	if err := stepReason(reason); err != nil {
		return "", err
	}
	p := ""
	if person {
		p = "1"
	}
	return b.withArchivedBody(ctx, task, "", func(id, archived string) (string, error) {
		v, err := reopenScript.Run(ctx, b.r, []string{BoardKey(b.project), StreamKey(b.project, "cmd")}, task, by, reason, p, id, archived).Text()
		return v, requestError(err)
	})
}
