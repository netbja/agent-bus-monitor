package bus

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

// The delivery link (cleaning-up-agents §8.2, step 4a, spec
// docs/superpowers/specs/2026-11-26-cleaning-up-agents-design.md): agentbus
// deliver records on the board request it delivers what it delivered, so
// the merge queue's pass (step 4b) can close the request of an owner gone,
// by the pull request and never by a name it infers.

// DeliveredLink is request.delivered: the pull request (0 in local mode or
// with no forge), the delivered head, its branch and base, and when (Unix
// ms, Redis TIME; set by the script).
type DeliveredLink struct {
	PR     int    `json:"pr,omitempty"`
	Head   string `json:"head"`
	Branch string `json:"branch"`
	Base   string `json:"base"`
	At     int64  `json:"at,omitempty"`
}

// RecordDelivered records l on the request whose task is exactly subject,
// else, for "pr-<task>", on <task>; only when that request's target is
// author (the author of the approve that names the head) and its state is
// accepted or review. It returns the task and its state, or "" when no
// request matched: nothing is recorded then, and nothing is refused. A step
// subject (retro-build-1) is not its build's task, so a step never records
// onto the build's request. The entry is edited in its JSON, never from a
// Go struct.
func (b *Bus) RecordDelivered(ctx context.Context, subject, author string, l DeliveredLink) (task, state string, err error) {
	if !ValidName(author) || l.Head == "" {
		return "", "", fmt.Errorf("invalid author or head")
	}
	cands := []string{subject}
	if t, ok := strings.CutPrefix(subject, "pr-"); ok {
		cands = append(cands, t)
	}
	var argv []any
	argv = append(argv, author, strconv.Itoa(l.PR), l.Head, l.Branch, l.Base)
	for _, c := range cands {
		if ValidName(c) {
			argv = append(argv, c)
		}
	}
	if len(argv) == 5 {
		return "", "", nil
	}
	out, err := recordDelivered.Run(ctx, b.r, []string{BoardKey(b.project)}, argv...).Text()
	if err != nil {
		return "", "", err
	}
	task, state, _ = strings.Cut(out, " ")
	return task, state, nil
}

// recordDelivered: KEYS board; ARGV author, pr, head, branch, base, then the
// candidate tasks in order. The first candidate that is a request of author,
// accepted or in review, is written; its "task state" is returned, "" none.
var recordDelivered = redis.NewScript(`
for i=6,#ARGV do
 local raw=redis.call('HGET',KEYS[1],ARGV[i])
 if raw then
  local ok,e=pcall(cjson.decode,raw)
  if ok and type(e)=='table' and type(e.request)=='table' and e.request.target==ARGV[1] and (e.state=='accepted' or e.state=='review') then
   local t=redis.call('TIME')
   local d={head=ARGV[3],branch=ARGV[4],base=ARGV[5],at=t[1]*1000+math.floor(t[2]/1000)}
   if tonumber(ARGV[2])>0 then d.pr=tonumber(ARGV[2]) end
   e.request.delivered=d
   redis.call('HSET',KEYS[1],ARGV[i],cjson.encode(e))
   return ARGV[i]..' '..e.state
  end
 end
end
return ''`)
