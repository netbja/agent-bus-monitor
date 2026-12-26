package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

// The retros' scripts (family 7) and the Go around them as builds before the
// broker interface run them, word for word but for the functions' names: an older
// build keeps running them on the same broker, so the tests set them beside the Go
// rules (retros_broker_test.go).

var retroMoveRejected = redis.NewScript(`
if redis.call('HEXISTS',KEYS[2],'moved')==1 then return 0 end
local ok={}
for i=1,#ARGV,2 do ok[ARGV[i]]=ARGV[i+1] end
local all=redis.call('HGETALL',KEYS[1])
local n=0
for i=1,#all,2 do
 if string.sub(all[i],1,4)=='rej|' then
  if ok[all[i]]==all[i+1] then
   redis.call('HSETNX',KEYS[2],string.sub(all[i],5),all[i+1])
   n=n+1
  end
  redis.call('HDEL',KEYS[1],all[i])
 end
end
redis.call('HSET',KEYS[2],'moved',redis.call('TIME')[1])
return n`)

var retroStore = redis.NewScript(`
if redis.call('HEXISTS',KEYS[1],ARGV[1])==1 then return redis.error_reply('RETRO_EXISTS') end
local cap,since=tonumber(ARGV[3]),tonumber(ARGV[4])
if cap>0 then
 local n=0
 local all=redis.call('HGETALL',KEYS[1])
 for i=1,#all,2 do
  if string.sub(all[i],1,4)~='rej|' then
   local ok,o=pcall(cjson.decode,all[i+1])
   if ok and type(o)=='table' and tonumber(o.created_at) and tonumber(o.created_at)>=since then n=n+1 end
  end
 end
 if n>=cap then return redis.error_reply('RETRO_CAP '..n) end
end
for i=5,#ARGV do
 if redis.call('HEXISTS',KEYS[1],ARGV[i])==1 then return redis.error_reply('RETRO_REJECTED '..(i-4)) end
end
redis.call('HSET',KEYS[1],ARGV[1],ARGV[2])
return 1`)

var retroCAS = redis.NewScript(`
if redis.call('HGET',KEYS[1],ARGV[1])~=ARGV[2] then return redis.error_reply('RETRO_CHANGED') end
redis.call('HSET',KEYS[1],ARGV[1],ARGV[3])
return 1`)

var retroUnrejectScript = redis.NewScript(`
if redis.call('HGET',KEYS[1],ARGV[1])~=ARGV[2] then return redis.error_reply('RETRO_CHANGED') end
local v=redis.call('HGET',KEYS[2],ARGV[4])
if v~=ARGV[5] then return redis.error_reply('REJ_OTHER '..(v or 'no row')) end
redis.call('HDEL',KEYS[2],ARGV[4])
redis.call('HSET',KEYS[1],ARGV[1],ARGV[3])
return 1`)

func wasMoveRejected(b *Bus, ctx context.Context) error {
	done, err := b.r.HExists(ctx, RetroRejectedKey(b.project), retroRejectedMoved).Result()
	if err != nil || done {
		return err
	}
	all, err := b.r.HGetAll(ctx, RetrosKey(b.project)).Result()
	if err != nil {
		return err
	}
	var args []any
	for f, v := range all {
		if rest, ok := strings.CutPrefix(f, "rej|"); ok && wasLegacyVerified(b, ctx, rest, v) {
			args = append(args, f, v)
		}
	}
	err = retroMoveRejected.Run(ctx, b.r, []string{RetrosKey(b.project), RetroRejectedKey(b.project)}, args...).Err()
	if noPerm(err) {
		return nil
	}
	return err
}

func wasLegacyVerified(b *Bus, ctx context.Context, field, from string) bool {
	task, num, ok := strings.Cut(from, "#")
	n, err := strconv.Atoi(num)
	if !ok || err != nil || !ValidName(task) {
		return false
	}
	rec, err := b.Retro(ctx, task)
	if err != nil || (rec.State != RetroRouted && rec.State != RetroClosed) || n < 1 || n > len(rec.Rows) || n > len(rec.Outcomes) {
		return false
	}
	row := rec.Rows[n-1]
	return rec.Outcomes[n-1].Outcome == OutcomeRejected && rejectedHashField(row.File, row.Lesson) == field
}

func noPerm(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "NOPERM") || strings.Contains(err.Error(), "No permissions"))
}

// errRetroRaced: the rejected list changed between the read and the store.
var errRetroRaced = errors.New("retro: the rejected list changed")

func wasRetroPropose(b *Bus, ctx context.Context, r RetroRecord, cap int, dayStart int64) (RetroRecord, error) {
	if err := ValidateRetro(r); err != nil {
		return RetroRecord{}, err
	}
	if err := ValidateAskDef(retroAskDef(r, 9)); err != nil {
		return RetroRecord{}, fmt.Errorf("retro: its ask: %w", err)
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return RetroRecord{}, err
	}
	r.State, r.AskID, r.Outcomes, r.Apply, r.PR, r.CreatedAt = RetroQueued, "", nil, "", 0, now.UnixMilli()
	raw, err := json.Marshal(r)
	if err != nil {
		return RetroRecord{}, err
	}
	// The rejected list is master's alone, so a script of the agent's cannot
	// declare it (its declared keys need write; ACL answer a). It is read in a
	// transaction that WATCHes it, and the store runs in that transaction: a
	// rejection master routes in between fails the store, and the next try
	// reads it and refuses (reviewer-codex on c32cc6d6). The legacy fields are
	// checked in the script.
	fields := make([]string, len(r.Rows))
	for i, row := range r.Rows {
		fields[i] = rejectedHashField(row.File, row.Lesson)
	}
	var store *redis.Cmd
	var refused error
	err = errRetroRaced
	for try := 0; try < 5 && errors.Is(err, errRetroRaced); try++ {
		err = b.r.Watch(ctx, func(tx *redis.Tx) error {
			// The move's marker is read in the same WATCH: a move master
			// runs in between fails the store too (security F1).
			got, err := tx.HMGet(ctx, RetroRejectedKey(b.project), append(fields, retroRejectedMoved)...).Result()
			if err != nil {
				return err
			}
			args := []any{r.Task, string(raw), cap, dayStart}
			if got[len(fields)] == nil { // the legacy fields, until master's move
				for _, row := range r.Rows {
					args = append(args, rejectedField(row.File, row.Lesson))
				}
			}
			for i, v := range got[:len(fields)] {
				if v != nil {
					refused = fmt.Errorf("retro: row %d repeats a rejected proposal (agentbus retro rejected --file %s)", i+1, r.Rows[i].File)
					return nil
				}
			}
			_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				store = retroStore.Eval(ctx, pipe, []string{RetrosKey(b.project)}, args...)
				return nil
			})
			if errors.Is(err, redis.TxFailedErr) {
				return errRetroRaced
			}
			if store != nil && store.Err() != nil {
				return nil // the script's own refusal, read below
			}
			return err
		}, RetroRejectedKey(b.project))
	}
	if refused != nil {
		return RetroRecord{}, refused
	}
	if errors.Is(err, errRetroRaced) {
		return RetroRecord{}, fmt.Errorf("retro: %s: the rejected list kept changing; try again", r.Task)
	}
	if err != nil {
		return RetroRecord{}, err
	}
	if err := store.Err(); err != nil {
		msg := err.Error()
		switch {
		case strings.HasPrefix(msg, "RETRO_EXISTS"):
			return RetroRecord{}, fmt.Errorf("retro: %s has a retro filed already (agentbus retro show %s)", r.Task, r.Task)
		case strings.HasPrefix(msg, "RETRO_CAP"):
			return RetroRecord{}, fmt.Errorf("retro: the project's retro.max_per_day (%d) is reached today: close it with agentbus retro none %s \"capped: <its signals>\"", cap, r.Task)
		case strings.HasPrefix(msg, "RETRO_REJECTED "):
			n, _ := strconv.Atoi(strings.TrimPrefix(msg, "RETRO_REJECTED "))
			file := ""
			if n >= 1 && n <= len(r.Rows) {
				file = r.Rows[n-1].File
			}
			return RetroRecord{}, fmt.Errorf("retro: row %d repeats a rejected proposal (agentbus retro rejected --file %s)", n, file)
		}
		return RetroRecord{}, err
	}
	if _, err := b.openRetroAsk(ctx, r.Task); err != nil {
		return RetroRecord{}, fmt.Errorf("retro: %s filed queued, but its ask: %w", r.Task, err)
	}
	return b.Retro(ctx, r.Task)
}

func wasRetroRaw(b *Bus, ctx context.Context, task string) (RetroRecord, string, error) {
	if !ValidName(task) {
		return RetroRecord{}, "", fmt.Errorf("retro: invalid task %q", task)
	}
	raw, err := b.r.HGet(ctx, RetrosKey(b.project), task).Result()
	if errors.Is(err, redis.Nil) {
		return RetroRecord{}, "", fmt.Errorf("retro: %s has no retro filed", task)
	}
	if err != nil {
		return RetroRecord{}, "", err
	}
	var r RetroRecord
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return RetroRecord{}, "", fmt.Errorf("retro: %s: %w", task, err)
	}
	return r, raw, nil
}

func wasRetroUpdate(b *Bus, ctx context.Context, task string, f func(*RetroRecord) error) (RetroRecord, error) {
	for range 5 {
		rec, old, err := wasRetroRaw(b, ctx, task)
		if err != nil {
			return RetroRecord{}, err
		}
		if err := f(&rec); err != nil {
			return RetroRecord{}, err
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			return RetroRecord{}, err
		}
		err = retroCAS.Run(ctx, b.r, []string{RetrosKey(b.project)}, task, old, string(raw)).Err()
		if err == nil {
			return rec, nil
		}
		if !strings.Contains(err.Error(), "RETRO_CHANGED") { // Redis prefixes ERR to a one-word error
			return RetroRecord{}, err
		}
	}
	return RetroRecord{}, fmt.Errorf("retro: %s kept changing", task)
}

func wasRetroRoute(b *Bus, ctx context.Context, task string) (string, error) {
	rec, err := b.Retro(ctx, task)
	if err != nil {
		return "", err
	}
	if rec.State != RetroOpen || rec.AskID == "" {
		return "", fmt.Errorf("retro: %s is %s: only an asked retro is routed", task, rec.State)
	}
	st, err := b.r.HGet(ctx, AsksKey(b.project), rec.AskID+"|s").Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return "", err
	}
	if st == "open" {
		return "", fmt.Errorf("retro: %s's ask %s is still open: wait for the answers, or agentbus retro withdraw %s", task, rec.AskID, task)
	}
	outs, err := b.RetroOutcomes(ctx, task)
	if err != nil {
		return "", err
	}
	if err := wasMoveRejected(b, ctx); err != nil {
		return "", err
	}
	for _, o := range outs {
		if o.Outcome == OutcomeRejected {
			row := rec.Rows[o.N-1]
			from := task + "#" + strconv.Itoa(o.N)
			err := b.r.HSet(ctx, RetroRejectedKey(b.project), rejectedHashField(row.File, row.Lesson), from).Err()
			if noPerm(err) { // an older users.acl: the legacy field, read and moved later
				err = b.r.HSet(ctx, RetrosKey(b.project), rejectedField(row.File, row.Lesson), from).Err()
			}
			if err != nil {
				return "", err
			}
		}
	}
	apply := RetroApplyName(task)
	body := fmt.Sprintf("Apply the retro of %s: read it with agentbus retro show %s and apply only its accepted rows, one commit each "+
		"on retro/%s from origin/dev (trailers Retro: %s #<n> and Approved-By: <entry id>), with its record "+
		"docs/memory/retros/<date>-%s.md written from retro show; deliver it, then agentbus retro close %s --pr <n>.",
		task, task, task, task, task, task)
	if _, err := b.requestBy(ctx, apply, SystemSender, RetroDocs, "", body, 0, false, "", false); err != nil {
		return "", fmt.Errorf("retro: sending %s to %s: %w", apply, RetroDocs, err)
	}
	if _, err := wasRetroUpdate(b, ctx, task, func(r *RetroRecord) error {
		r.State, r.Outcomes, r.Apply = RetroRouted, outs, apply
		return nil
	}); err != nil {
		return "", err
	}
	all, err := b.retros(ctx)
	if err != nil {
		return "", err
	}
	for _, r := range all {
		if r.State != RetroQueued {
			continue
		}
		opened, err := b.openRetroAsk(ctx, r.Task)
		if err != nil || !opened {
			return "", err
		}
		return r.Task, nil
	}
	return "", nil
}

func wasRetroUnreject(b *Bus, ctx context.Context, task string, n int) error {
	if err := wasMoveRejected(b, ctx); err != nil {
		return err
	}
	for range 5 {
		rec, old, err := wasRetroRaw(b, ctx, task)
		if err != nil {
			return err
		}
		if rec.State != RetroRouted && rec.State != RetroClosed {
			return fmt.Errorf("retro: %s is %s: only a routed or closed retro has rejections", task, rec.State)
		}
		if n < 1 || n > len(rec.Rows) || n > len(rec.Outcomes) {
			return fmt.Errorf("retro: %s has no row %d", task, n)
		}
		if rec.Outcomes[n-1].Outcome != OutcomeRejected {
			return fmt.Errorf("retro: %s #%d is %s, not recorded rejected", task, n, rec.Outcomes[n-1].Outcome)
		}
		now, err := b.RetroOutcomes(ctx, task)
		if err != nil {
			return err
		}
		if now[n-1].Outcome != OutcomeToConfirm {
			return fmt.Errorf("retro: %s #%d: the person's answer reads %s now: it rejects it, or it is not a yes with words", task, n, now[n-1].Outcome)
		}
		rec.Outcomes[n-1].Outcome = OutcomeToConfirm
		raw, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		row := rec.Rows[n-1]
		err = retroUnrejectScript.Run(ctx, b.r, []string{RetrosKey(b.project), RetroRejectedKey(b.project)}, task, old, string(raw),
			rejectedHashField(row.File, row.Lesson), task+"#"+strconv.Itoa(n)).Err()
		if err == nil {
			return nil
		}
		if _, rest, ok := strings.Cut(err.Error(), "REJ_OTHER "); ok {
			return fmt.Errorf("retro: %s #%d: the rejected list names %s for this lesson, not this row: left as is", task, n, rest)
		}
		if noPerm(err) {
			return fmt.Errorf("retro unreject: the broker refused the rejected list (%w); master's alone, or %s", err, errOlderACL)
		}
		if !strings.Contains(err.Error(), "RETRO_CHANGED") { // Redis prefixes ERR to a one-word error
			return err
		}
	}
	return fmt.Errorf("retro: %s kept changing", task)
}

func wasRetroClose(b *Bus, ctx context.Context, task string, pr int) error {
	if pr <= 0 {
		return fmt.Errorf("retro: --pr takes the pull request's number")
	}
	_, err := wasRetroUpdate(b, ctx, task, func(r *RetroRecord) error {
		if r.State != RetroRouted {
			return fmt.Errorf("retro: %s is %s: only a routed retro is closed", task, r.State)
		}
		r.State, r.PR = RetroClosed, pr
		return nil
	})
	return err
}
